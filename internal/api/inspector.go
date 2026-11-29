package api

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"fusionagent/internal/config"
	"fusionagent/internal/db"
)

// 巡检（「监察史」/总管）的确定性检查。
//
// 设计原则（这一条决定它有没有用）：
//
//	巡检只做**可复现的判定**：进程状态、退出码、失败轮次、审计里的 fail 记录、
//	Agent 命令是否还在 PATH 上。绝不调用模型去「感觉」哪里有问题——
//	那样每次结果不同，用户无法信任，也会产生额外费用。
//
// 输出结构：
//
//	Findings 按严重度排序（high → low），每条带「证据」与「建议动作」。
//	用户看一眼就知道「哪里坏了、该点什么」。

// Severity 是问题严重度。
type Severity string

const (
	SevHigh Severity = "high"
	SevMid  Severity = "mid"
	SevLow  Severity = "low"
	SevInfo Severity = "info"
)

// Finding 是一条巡检发现。
type Finding struct {
	Severity Severity `json:"severity"`
	// Kind 是问题类别（便于筛选与统计）
	Kind string `json:"kind"`
	// Title 一句话结论
	Title string `json:"title"`
	// Evidence 证据（具体到 id / 退出码 / 计数）
	Evidence string `json:"evidence,omitempty"`
	// Action 建议动作（可执行的一句话）
	Action string `json:"action,omitempty"`
	// Ref 关联对象（terminal id / session id / agent id）
	Ref string `json:"ref,omitempty"`
}

// Report 是一次巡检结果。
type Report struct {
	At            string    `json:"at"`
	Duration      int64     `json:"durationMs"`
	Inspector     string    `json:"inspector"`
	InspectorName string    `json:"inspectorName"`
	Interval      int       `json:"intervalMinutes"`
	Lookback      int       `json:"lookbackMinutes"`
	Findings      []Finding `json:"findings"`
	// Counts 按严重度统计
	Counts map[string]int `json:"counts"`
	// Checked 本次检查了多少对象
	Checked map[string]int `json:"checked"`
	// Healthy 无 high/mid 问题即为健康
	Healthy bool `json:"healthy"`
	// Summary 一句话总结（给横幅/侧栏用）
	Summary string `json:"summary"`
}

// runInspection 执行一次巡检。
//
// 纯只读：不改任何配置、不杀进程、不写库（除审计）。自动修复由调用方
// 按 Inspector.AutoFix 决定，绝不在这里偷偷做。
func (s *Server) runInspection() Report {
	start := time.Now()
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

	rep := Report{
		At:            time.Now().Format(time.RFC3339),
		Inspector:     agentID,
		InspectorName: name,
		Interval:      cfg.Inspector.IntervalMinutes,
		Lookback:      cfg.Inspector.LookbackMinutes,
		Findings:      []Finding{},
		Counts:        map[string]int{"high": 0, "mid": 0, "low": 0, "info": 0},
		Checked:       map[string]int{},
	}

	// ---------- 1. 终端会话：异常退出 / 长时间无输出 ----------
	sessions := s.terms.List()
	rep.Checked["terminals"] = len(sessions)
	for _, it := range sessions {
		if it.Status != "exited" {
			continue
		}
		if it.ExitCode != 0 {
			rep.add(Finding{
				Severity: SevHigh, Kind: "terminal.exit_nonzero",
				Title:    "终端异常退出",
				Evidence: fmt.Sprintf("%s（%s）退出码 %d", it.AgentName, it.ID, it.ExitCode),
				Action:   "查看该终端输出定位报错；修好后点「重新启动」",
				Ref:      it.ID,
			})
			continue
		}
		rep.add(Finding{
			Severity: SevLow, Kind: "terminal.exited",
			Title:    "终端已正常退出",
			Evidence: fmt.Sprintf("%s（%s）", it.AgentName, it.ID),
			Action:   "可清理该 Tab",
			Ref:      it.ID,
		})
	}

	// ---------- 2. 内置 Agent 会话：正在回复但超时未结束 ----------
	// 阈值取「周期 × 3」：偶发的长回答不该被误报，但明显卡住要报。
	stuckAfter := time.Duration(cfg.Inspector.IntervalMinutes*3) * time.Minute
	s.chats.mu.Lock()
	chatIDs := make([]string, 0, len(s.chats.items))
	for id := range s.chats.items {
		chatIDs = append(chatIDs, id)
	}
	s.chats.mu.Unlock()
	sort.Strings(chatIDs)
	rep.Checked["sessions"] = len(chatIDs)
	for _, id := range chatIDs {
		c, ok := s.chats.get(id)
		if !ok || !c.isBusy() {
			continue
		}
		c.mu.Lock()
		last := c.lastActive
		c.mu.Unlock()
		if last.IsZero() || time.Since(last) < stuckAfter {
			continue
		}
		rep.add(Finding{
			Severity: SevMid, Kind: "session.stuck",
			Title:    "会话长时间无进展",
			Evidence: fmt.Sprintf("%s 已忙碌 %s", id, time.Since(last).Round(time.Second)),
			Action:   "打开该会话点「停止」，或检查模型提供方是否可用",
			Ref:      id,
		})
	}

	// ---------- 3. 最近失败轮次（终端里「问题 → 无有效回答」） ----------
	if s.db != nil {
		rep.Checked["turns"] = 0
		for _, it := range sessions {
			turns, _, err := s.db.ListTurns(it.ID, 50, 0)
			if err != nil {
				continue
			}
			rep.Checked["turns"] += len(turns)
			for _, t := range turns {
				if !isRecent(t.StartedAt, cfg.Inspector.LookbackMinutes) {
					continue
				}
				switch t.Status {
				case "interrupted":
					rep.add(Finding{
						Severity: SevMid, Kind: "turn.interrupted",
						Title:    "有轮次被中断",
						Evidence: clipText(fmt.Sprintf("#%d %s", t.Seq, t.Question), 90),
						Action:   "确认该任务是否需要重跑",
						Ref:      it.ID,
					})
				case "done":
					if strings.TrimSpace(t.Answer) == "" {
						rep.add(Finding{
							Severity: SevMid, Kind: "turn.empty_answer",
							Title:    "问题没有产生输出",
							Evidence: clipText(fmt.Sprintf("#%d %s", t.Seq, t.Question), 90),
							Action:   "可能是模型报错或 CLI 崩溃；在终端里重试并看报错",
							Ref:      it.ID,
						})
					}
				}
			}
		}
	}

	// ---------- 4. 审计里的失败动作 ----------
	if s.db != nil {
		items, _, err := s.db.ListAudit(db.AuditFilter{Result: "fail", Limit: 200})
		if err == nil {
			rep.Checked["auditFail"] = len(items)
			recent := 0
			byAction := map[string]int{}
			for _, e := range items {
				if !isRecent(e.TS, cfg.Inspector.LookbackMinutes) {
					continue
				}
				recent++
				byAction[e.Action]++
			}
			if recent > 0 {
				names := make([]string, 0, len(byAction))
				for k := range byAction {
					names = append(names, fmt.Sprintf("%s×%d", k, byAction[k]))
				}
				sort.Strings(names)
				rep.add(Finding{
					Severity: SevMid, Kind: "audit.fail",
					Title:    "近期有失败操作",
					Evidence: fmt.Sprintf("%d 条：%s", recent, clipText(strings.Join(names, "、"), 160)),
					Action:   "到「审计 / 会话」按结果=失败筛选查看细节",
				})
			}
		}
	}

	// ---------- 5. Agent 命令可用性（只在「曾经可用却消失了」时报警） ----------
	rep.Checked["agents"] = 0
	for _, a := range s.agents.List() {
		if a.Command == "" || a.Command == config.SelfCommand {
			continue
		}
		rep.Checked["agents"]++
		if _, err := lookPath(a.Command); err == nil {
			continue
		}
		// 未安装的 Agent 属于「用户还没装」，不是故障 → 只记 info
		rep.add(Finding{
			Severity: SevInfo, Kind: "agent.unavailable",
			Title:    "Agent 未安装",
			Evidence: a.Name + "：命令不在 PATH 中（" + a.Command + "）",
			Action:   "如需使用请先安装；也可改用内置 Fusion Agent",
			Ref:      a.ID,
		})
	}

	// ---------- 6. 网关与提供方 ----------
	if enabled := enabledProviderCount(cfg); enabled == 0 {
		rep.add(Finding{
			Severity: SevHigh, Kind: "gateway.no_provider",
			Title:    "没有启用的模型提供方",
			Evidence: "所有 Agent 的模型请求都会失败",
			Action:   "到「模型网关 → 提供方」启用至少一个并填写 API Key",
		})
	}
	if !cfg.KeepAlive.Enabled && !cfg.PromptRules.Enabled {
		rep.add(Finding{
			Severity: SevInfo, Kind: "context.no_injection",
			Title:    "会话保持与提示词规则都未启用",
			Evidence: "长任务中断后无法按状态文件续接",
			Action:   "如需长会话能力，到「模型网关 → 概览」打开会话保持",
		})
	}

	// ---------- 汇总 ----------
	sort.SliceStable(rep.Findings, func(i, j int) bool {
		return sevRank(rep.Findings[i].Severity) > sevRank(rep.Findings[j].Severity)
	})
	for _, f := range rep.Findings {
		rep.Counts[string(f.Severity)]++
	}
	rep.Healthy = rep.Counts["high"] == 0 && rep.Counts["mid"] == 0
	rep.Duration = time.Since(start).Milliseconds()
	rep.Summary = summarizeReport(rep)
	return rep
}

// add 是 rep.Findings 的简写（保持上面各段代码可读）。
func (r *Report) add(f Finding) { r.Findings = append(r.Findings, f) }

func sevRank(s Severity) int {
	switch s {
	case SevHigh:
		return 4
	case SevMid:
		return 3
	case SevLow:
		return 2
	}
	return 1
}

// summarizeReport 生成一句话总结（侧栏/横幅直接显示）。
func summarizeReport(r Report) string {
	if r.Healthy {
		if r.Counts["low"]+r.Counts["info"] == 0 {
			return "巡检正常：未发现问题"
		}
		return fmt.Sprintf("巡检正常（%d 条提示）", r.Counts["low"]+r.Counts["info"])
	}
	return fmt.Sprintf("发现 %d 个高优先级、%d 个中优先级问题",
		r.Counts["high"], r.Counts["mid"])
}

// isRecent 判断时间戳（RFC3339 或秒级）是否落在回看窗口内。
//
// 时间戳格式在不同来源不一致（审计存 RFC3339，轮次存 RFC3339），
// 解析失败时**按「新」处理**——宁可多报一条，也不要漏掉真正的问题。
func isRecent(ts string, minutes int) bool {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return true
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, ts); err == nil {
			return time.Since(t) <= time.Duration(minutes)*time.Minute
		}
	}
	return true
}

func clipText(s string, n int) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// SelfCommandTag 已迁移到 config.SelfCommand；
// 这里删除该常量以免两处定义漂移。

func enabledProviderCount(cfg *config.Config) int {
	n := 0
	for _, p := range cfg.Gateway.Providers {
		if p.Enabled && p.BaseURL != "" {
			n++
		}
	}
	return n
}
