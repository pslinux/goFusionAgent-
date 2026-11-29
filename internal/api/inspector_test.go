package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 无任何会话、提供方齐全时，巡检应判「健康」，且不产生 high/mid。
func TestInspectionHealthyWhenClean(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10, Notify: false}
		c.Gateway.Providers = []config.Provider{{
			ID: "p1", Name: "P1", BaseURL: "https://x/v1", APIKey: "k",
			Models: []string{"m1"}, Enabled: true, Protocol: "openai",
		}}
	})
	rep := srv.runInspection()
	if !rep.Healthy {
		t.Fatalf("应为健康，实际 high=%d mid=%d findings=%+v",
			rep.Counts["high"], rep.Counts["mid"], rep.Findings)
	}
	if rep.Inspector == "" || rep.InspectorName == "" {
		t.Fatalf("应记录巡检者身份: %+v", rep)
	}
	if rep.Summary == "" {
		t.Fatal("应有一句总结")
	}
}

// 没有启用的提供方 = 所有模型请求都会失败 → 必须报 high。
func TestInspectionDetectsNoProvider(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10}
		c.Gateway.Providers = []config.Provider{{ID: "p1", Enabled: false, BaseURL: "https://x/v1"}}
	})
	rep := srv.runInspection()
	if rep.Counts["high"] == 0 {
		t.Fatalf("应报 high: %+v", rep.Findings)
	}
	if !hasFinding(rep, "gateway.no_provider") {
		t.Fatalf("应包含 gateway.no_provider: %+v", rep.Findings)
	}
	f := findFinding(rep, "gateway.no_provider")
	if f.Action == "" {
		t.Error("问题必须带「建议动作」，否则用户不知道该点什么")
	}
}

// 未安装的 Agent 属于「还没装」，不是故障 → 只记 info，不能污染健康度。
func TestInspectionUninstalledAgentIsInfo(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10}
		c.Agents = []config.Agent{
			{ID: "ghost", Name: "不存在的工具", Command: "definitely-not-a-real-cmd-xyz"},
			{ID: "fusion", Name: "Fusion", Command: config.SelfCommand},
		}
	})
	rep := srv.runInspection()
	for _, f := range rep.Findings {
		if f.Kind == "agent.unavailable" && f.Severity != SevInfo {
			t.Fatalf("未安装应为 info，实际 %s: %+v", f.Severity, f)
		}
	}
	if !hasFinding(rep, "agent.unavailable") {
		t.Fatalf("应报告未安装: %+v", rep.Findings)
	}
}

// 终端异常退出（退出码非 0）必须报 high，且带可定位的 Ref。
func TestInspectionDetectsTerminalNonZeroExit(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10}
		c.Gateway.Providers = []config.Provider{{
			ID: "p1", Enabled: true, BaseURL: "https://x/v1", Models: []string{"m1"},
		}}
	})
	// 造一个已退出且退出码非 0 的会话
	sess := srv.terms
	_ = sess
	srv.injectTerminalForTest(t, "t-bad", "AgentX", 3)
	rep := srv.runInspection()
	f := findFinding(rep, "terminal.exit_nonzero")
	if f.Severity != SevHigh {
		t.Fatalf("应为 high: %+v", rep.Findings)
	}
	if f.Ref != "t-bad" {
		t.Fatalf("Ref 应指向终端 id: %+v", f)
	}
	if !strings.Contains(f.Evidence, "3") {
		t.Errorf("证据应含退出码: %q", f.Evidence)
	}
}

// 结论必须按严重度排序（high 在最前），否则用户第一眼看到的是噪音。
func TestInspectionFindingsSorted(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10}
	})
	srv.injectTerminalForTest(t, "t-ok", "OK", 0)
	srv.injectTerminalForTest(t, "t-bad", "Bad", 7)
	rep := srv.runInspection()
	if len(rep.Findings) < 2 {
		t.Fatalf("应有多条发现: %+v", rep.Findings)
	}
	if rep.Findings[0].Severity != SevHigh {
		t.Fatalf("第一条应为 high，实际 %s: %+v", rep.Findings[0].Severity, rep.Findings)
	}
	if sevRank(rep.Findings[0].Severity) < sevRank(rep.Findings[len(rep.Findings)-1].Severity) {
		t.Fatal("排序应降序")
	}
}

// 周期与回看窗口的非法值必须被收敛（手改配置也安全）。
func TestInspectorNormalize(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 10}, {-5, 10}, {1, 1}, {1440, 1440}, {9999, 1440},
	}
	for _, c := range cases {
		i := config.Inspector{IntervalMinutes: c.in}
		i.Normalize()
		if i.IntervalMinutes != c.want {
			t.Errorf("interval %d → %d，期望 %d", c.in, i.IntervalMinutes, c.want)
		}
	}
	// 回看窗口默认对齐周期
	i := config.Inspector{IntervalMinutes: 30}
	i.Normalize()
	if i.LookbackMinutes != 30 {
		t.Errorf("lookback 应默认等于 interval，实际 %d", i.LookbackMinutes)
	}
}

// 接口：GET 状态 / POST 立即巡检 / POST 改周期。
func TestInspectorEndpoints(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10, Notify: false}
		c.Gateway.Providers = []config.Provider{{
			ID: "p1", Enabled: true, BaseURL: "https://x/v1", Models: []string{"m1"},
		}}
	})
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	rec := doReq(mux, http.MethodGet, "/api/inspector", nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	if body["enabled"] != true || body["intervalMinutes"] != float64(10) {
		t.Fatalf("默认应为开启 10 分钟: %+v", body)
	}
	if body["agentId"] == "" {
		t.Fatal("应给出承担巡检的 Agent")
	}

	// 立即巡检
	rec = doReq(mux, http.MethodPost, "/api/inspector/run", nil)
	if rec.Code != 200 {
		t.Fatalf("run status=%d body=%s", rec.Code, rec.Body.String())
	}
	run := decodeMap(rec.Body.Bytes())
	if run["ok"] != true {
		t.Fatalf("应返回 ok: %+v", run)
	}
	rep, _ := run["report"].(map[string]any)
	if rep == nil || rep["summary"] == nil {
		t.Fatalf("应返回报告: %+v", run)
	}

	// 改周期 + 关闭
	rec = doReq(mux, http.MethodPost, "/api/inspector/settings", map[string]any{
		"enabled": false, "intervalMinutes": 25, "lookbackMinutes": 25,
		"agentId": "", "autoFix": false, "notify": false,
	})
	if rec.Code != 200 {
		t.Fatalf("settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	cfg := st.Get().Inspector
	if cfg.Enabled {
		t.Fatal("应已关闭")
	}
	if cfg.IntervalMinutes != 25 {
		t.Fatalf("周期应为 25，实际 %d", cfg.IntervalMinutes)
	}

	// 状态应反映最新值
	rec = doReq(mux, http.MethodGet, "/api/inspector", nil)
	body = decodeMap(rec.Body.Bytes())
	if body["enabled"] != false || body["intervalMinutes"] != float64(25) {
		t.Fatalf("状态未更新: %+v", body)
	}
	if body["nextRun"] != nil && body["nextRun"] != "" {
		t.Fatalf("关闭后不应有 nextRun: %v", body["nextRun"])
	}
}

// 只改网关的保存不能把巡检静默关掉（与 auth/keepAlive 同一类数据丢失）。
func TestConfigFullKeepsInspector(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 15, AutoFix: true, Notify: true}
	})
	if rec := postConfig(t, srv, `{"gateway":{"mode":"per-agent"}}`); rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	ins := st.Get().Inspector
	if !ins.Enabled || ins.IntervalMinutes != 15 || !ins.AutoFix {
		t.Fatalf("只改网关时巡检配置被破坏: %+v", ins)
	}
}

// ---------- 测试辅助 ----------

func hasFinding(r Report, kind string) bool { return findFinding(r, kind).Kind != "" }

func findFinding(r Report, kind string) Finding {
	for _, f := range r.Findings {
		if f.Kind == kind {
			return f
		}
	}
	return Finding{}
}

// injectTerminalForTest 造一个「已退出」的终端条目，用于验证退出码判定。
//
// 直接操作 Manager 的内部表会破坏封装；这里走公开的 Create + 关闭路径太慢，
// 因此用一个测试专用的最小会话（不启动真实 PTY）。
func (s *Server) injectTerminalForTest(t *testing.T, id, agentName string, exitCode int) {
	t.Helper()
	s.terms.InjectExitedForTest(id, agentName, exitCode)
}

// 编译期保护：确保 httptest 被使用（doReq 在别的文件里用它）。
var _ = httptest.NewRecorder
