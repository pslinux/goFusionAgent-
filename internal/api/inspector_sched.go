package api

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/config"
)

// 巡检调度：默认 Agent 兼任「监察史」，按周期做确定性体检。
//
// 关键取舍：
//   - **不做「常驻 goroutine 按秒轮询」**：那样即使关掉开关也在耗电，
//     且改周期必须重启。这里用「一个调度 goroutine + 可重置的 timer」，
//     周期改动立即生效，关闭后立即停。
//   - **同一时刻只允许一次巡检**：巡检要读库、读终端状态，并发跑没有收益，
//     反而会让「上次结果」被覆盖得难以解释。
//   - **结果留在内存里最近一次**：巡检结果不是业务数据，没必要每次落库；
//     需要留痕时通过审计（Notify）。

// inspectorState 是巡检的运行时状态。
type inspectorState struct {
	mu       sync.Mutex
	last     *Report
	lastErr  string
	running  bool
	runs     int
	nextRun  time.Time
	timer    *time.Timer
	stopped  bool
	started  bool
	lastAuto []string
}

// InspectorStatus 是给面板看的状态。
type InspectorStatus struct {
	Enabled   bool     `json:"enabled"`
	AgentID   string   `json:"agentId"`
	AgentName string   `json:"agentName"`
	Interval  int      `json:"intervalMinutes"`
	Lookback  int      `json:"lookbackMinutes"`
	AutoFix   bool     `json:"autoFix"`
	Running   bool     `json:"running"`
	Runs      int      `json:"runs"`
	NextRun   string   `json:"nextRun,omitempty"`
	LastError string   `json:"lastError,omitempty"`
	Last      *Report  `json:"last,omitempty"`
	AutoFixed []string `json:"autoFixed,omitempty"`
	// History 是最近几条摘要（不含完整 findings，避免响应过大）
	History []InspectorHistoryItem `json:"history,omitempty"`
}

// InspectorHistoryItem 是历史摘要。
type InspectorHistoryItem struct {
	At      string `json:"at"`
	Summary string `json:"summary"`
	High    int    `json:"high"`
	Mid     int    `json:"mid"`
}

var inspectorHits = struct {
	mu  sync.Mutex
	all []InspectorHistoryItem
}{}

func (s *Server) insp() *inspectorState {
	if s.inspector == nil {
		s.inspector = &inspectorState{}
	}
	return s.inspector
}

// ApplyInspector 按当前配置（重新）启动或停止巡检调度。
//
// 每次配置保存后都会调用：这是让「改周期立刻生效」的实现方式，
// 比在调度循环里反复读配置更可预测（也避免读到半个配置）。
func (s *Server) ApplyInspector() {
	cfg := s.store.Get()
	cfg.Inspector.Normalize()
	st := s.insp()

	st.mu.Lock()
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	enabled := cfg.Inspector.Enabled
	interval := time.Duration(cfg.Inspector.IntervalMinutes) * time.Minute
	if !enabled {
		st.nextRun = time.Time{}
		st.mu.Unlock()
		return
	}
	if st.started {
		st.mu.Unlock()
		s.scheduleInspector(interval, true)
		return
	}
	st.started = true
	st.mu.Unlock()
	s.scheduleInspector(interval, false)
}

// scheduleInspector 安排下一次巡检；delayFirst=true 表示「等一个周期再跑」。
//
// 为什么首次也要等一个周期：进程刚启动就巡检，往往什么数据都没有
// （终端刚开、轮次还没落库），报出来的「一切正常」是假阳性。
// 用户想立刻看结果可以点「立即巡检」。
func (s *Server) scheduleInspector(interval time.Duration, delayFirst bool) {
	st := s.insp()
	st.mu.Lock()
	if st.stopped {
		st.mu.Unlock()
		return
	}
	if st.timer != nil {
		st.timer.Stop()
	}
	st.nextRun = time.Now().Add(interval)
	st.timer = time.AfterFunc(interval, func() {
		s.inspectOnce(true)
		// 重新排下一次（配置可能已变，读最新周期）
		cfg := s.store.Get()
		cfg.Inspector.Normalize()
		s.scheduleInspector(time.Duration(cfg.Inspector.IntervalMinutes)*time.Minute, false)
	})
	st.mu.Unlock()
}

// StopInspector 停止调度（进程退出时调用）。
func (s *Server) StopInspector() {
	st := s.insp()
	st.mu.Lock()
	st.stopped = true
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	st.mu.Unlock()
}

// inspectOnce 跑一次巡检；triggeredByTimer 表示由定时器触发（决定是否自动修复）。
func (s *Server) inspectOnce(triggeredByTimer bool) *Report {
	st := s.insp()
	st.mu.Lock()
	if st.running {
		st.mu.Unlock()
		return nil // 上一轮还没结束：跳过，不排队（巡检不该堆积）
	}
	st.running = true
	st.mu.Unlock()

	rep := s.runInspection()

	st.mu.Lock()
	st.running = false
	st.last = &rep
	st.lastErr = ""
	st.runs++
	st.mu.Unlock()

	inspectorHits.mu.Lock()
	inspectorHits.all = append(inspectorHits.all, InspectorHistoryItem{
		At: rep.At, Summary: rep.Summary,
		High: rep.Counts["high"], Mid: rep.Counts["mid"],
	})
	if len(inspectorHits.all) > 20 {
		inspectorHits.all = inspectorHits.all[len(inspectorHits.all)-20:]
	}
	inspectorHits.mu.Unlock()

	// 审计留痕：巡检结论属于「运维事实」，必须能事后追溯
	cfg := s.store.Get()
	if cfg.Inspector.Notify {
		s.audit("inspector.run", map[string]interface{}{
			"healthy": rep.Healthy, "high": rep.Counts["high"], "mid": rep.Counts["mid"],
			"summary": rep.Summary, "trigger": trigWord(triggeredByTimer),
		})
	}

	// 自动修复：只在定时巡检、且用户显式开启时执行
	if triggeredByTimer && cfg.Inspector.AutoFix {
		s.applyInspectorFixes(rep)
	}
	return &rep
}

func trigWord(timer bool) string {
	if timer {
		return "timer"
	}
	return "manual"
}

// applyInspectorFixes 按巡检结论做「最小、可审计」的自动动作。
//
// 范围刻意很小：只做**模型/提供方重新校准**（等价于「修复」的第一步）。
// 不自动安装、不自动升级、不自动杀进程、不自动重启终端——
// 那些会让用户失去控制感，也可能在用户不知情时改变环境。
func (s *Server) applyInspectorFixes(rep Report) {
	fixed := []string{}
	for _, f := range rep.Findings {
		if f.Kind != "agent.unavailable" || f.Ref == "" {
			continue
		}
		if s.recalibrateAgentModel(f.Ref) {
			fixed = append(fixed, f.Ref)
		}
	}
	if len(fixed) == 0 {
		return
	}
	st := s.insp()
	st.mu.Lock()
	st.lastAuto = fixed
	st.mu.Unlock()
	s.audit("inspector.autofix", map[string]interface{}{"agents": strings.Join(fixed, ",")})
}

// recalibrateAgentModel 把某个 Agent 的模型/提供方校准到「当前实际启用的提供方」。
//
// 只改这两个字段：它们是「Agent 用不了模型」最常见的原因，且改动可逆、可解释。
// 返回是否真的改动了配置。
func (s *Server) recalibrateAgentModel(id string) bool {
	cfg := s.store.Get()
	a, ok := s.agents.Get(id)
	if !ok {
		return false
	}
	prov, model, ok := resolveProviderForAgent(cfg, a)
	if !ok {
		return false
	}
	changed := false
	for i := range cfg.Agents {
		if cfg.Agents[i].ID != id {
			continue
		}
		if cfg.Agents[i].ProviderID != prov.ID {
			cfg.Agents[i].ProviderID = prov.ID
			changed = true
		}
		if model != "" && cfg.Agents[i].Model != model {
			cfg.Agents[i].Model = model
			changed = true
		}
	}
	if !changed {
		return false
	}
	if err := s.store.Set(cfg); err != nil {
		return false
	}
	return true
}

// handleInspector 提供巡检状态的读取 / 手动触发 / 保存周期。
//
//	GET  /api/inspector           → 状态 + 最近一次报告 + 历史摘要
//	POST /api/inspector/run       → 立即巡检一次
//	POST /api/inspector/settings  → {enabled, intervalMinutes, lookbackMinutes, agentId, autoFix, notify}
func (s *Server) handleInspector(w http.ResponseWriter, r *http.Request) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/inspector"), "/")
	switch {
	case r.Method == http.MethodGet && (path == "" || path == "status"):
		writeJSON(w, 200, s.inspectorStatus())

	case r.Method == http.MethodPost && path == "run":
		rep := s.inspectOnce(false)
		if rep == nil {
			writeJSON(w, 409, map[string]any{"error": "上一轮巡检还在进行中"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "report": rep})

	case r.Method == http.MethodPost && path == "settings":
		var body config.Inspector
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		// 记录原值，用于「被收敛」时如实告知。
		// 静默把 -5 改成 10 是不诚实的：用户以为设置生效了，
		// 下次看到「每 10 分钟」会以为面板没保存。
		rawInterval := body.IntervalMinutes
		rawLookback := body.LookbackMinutes
		body.Normalize()
		warnings := []string{}
		if rawInterval != body.IntervalMinutes {
			warnings = append(warnings, fmt.Sprintf("巡检周期 %d 超出范围，已调整为 %d 分钟（允许 1~1440）",
				rawInterval, body.IntervalMinutes))
		}
		if rawLookback != body.LookbackMinutes {
			warnings = append(warnings, fmt.Sprintf("回看窗口 %d 超出范围，已调整为 %d 分钟",
				rawLookback, body.LookbackMinutes))
		}
		cfg := s.store.Get()
		cfg.Inspector = body
		if err := s.store.Set(cfg); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		s.ApplyInspector()
		s.auditReq(r, "inspector.settings", "", map[string]any{
			"enabled": body.Enabled, "interval": body.IntervalMinutes,
			"autoFix": body.AutoFix, "agentId": body.AgentID,
		}, "ok", 0)
		writeJSON(w, 200, map[string]any{
			"ok": true, "status": s.inspectorStatus(),
			// warnings 非空时前端要显示「已调整」而不是闷着改
			"warnings": warnings,
		})

	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

// inspectorStatus 汇总状态（供面板）。
func (s *Server) inspectorStatus() InspectorStatus {
	cfg := s.store.Get()
	cfg.Inspector.Normalize()
	agentID := strings.TrimSpace(cfg.Inspector.AgentID)
	if agentID == "" {
		agentID = cfg.DefaultAgentID
	}
	name := agentID
	if a, ok := s.agents.Get(agentID); ok {
		name = a.Name
	}
	st := s.insp()
	st.mu.Lock()
	out := InspectorStatus{
		Enabled: cfg.Inspector.Enabled, AgentID: agentID, AgentName: name,
		Interval: cfg.Inspector.IntervalMinutes, Lookback: cfg.Inspector.LookbackMinutes,
		AutoFix: cfg.Inspector.AutoFix, Running: st.running, Runs: st.runs,
		LastError: st.lastErr, Last: st.last, AutoFixed: st.lastAuto,
	}
	if !st.nextRun.IsZero() && cfg.Inspector.Enabled {
		out.NextRun = st.nextRun.Format(time.RFC3339)
	}
	st.mu.Unlock()

	inspectorHits.mu.Lock()
	out.History = append([]InspectorHistoryItem{}, inspectorHits.all...)
	inspectorHits.mu.Unlock()
	return out
}
