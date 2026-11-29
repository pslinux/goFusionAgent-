package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fusionagent/internal/config"
)

// ---- 版本探测 ----

func TestDetectManager(t *testing.T) {
	cases := map[string]string{
		`C:\Users\u\AppData\Roaming\CherryStudio\Toolchain\mise\installs\codex\0.163.0\bin\codex.exe`: "mise",
		`C:\Users\u\AppData\Roaming\npm\gemini.ps1`:                                                   "npm",
		`/usr/local/lib/node_modules/@openai/codex/bin/codex`:                                         "npm",
		`C:\Program Files\WinGet\claude.exe`:                                                          "winget",
		`C:\Users\u\scoop\shims\pi.exe`:                                                               "scoop",
		`/opt/homebrew/Cellar/opencode/1.0/bin/opencode`:                                              "brew",
		`D:\tools\custom.exe`:                                                                         "unknown",
	}
	for path, want := range cases {
		if got := detectManager(path); got != want {
			t.Errorf("detectManager(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestUpgradePlanByManager(t *testing.T) {
	cmd, _, can, _ := upgradePlan(agentRef{ID: "codex", Name: "Codex", Command: "codex"}, "mise",
		`C:\mise\installs\codex\0.1\bin\codex.exe`, "")
	if !can || !strings.Contains(cmd, "mise upgrade codex") {
		t.Errorf("mise 升级命令不对: %q can=%v", cmd, can)
	}
	cmd, _, can, _ = upgradePlan(agentRef{ID: "gemini-cli", Command: "gemini"}, "npm",
		`C:\npm\node_modules\@google\gemini-cli\bin\gemini`, "")
	if !can || !strings.Contains(cmd, "npm install -g @google/gemini-cli@latest") {
		t.Errorf("npm 升级命令不对: %q", cmd)
	}
	cmd, _, can, _ = upgradePlan(agentRef{ID: "claude-code", Command: "claude"}, "unknown", `D:\x\claude.exe`, "")
	if !can || cmd != "claude update" {
		t.Errorf("claude 自带更新命令不对: %q", cmd)
	}
	_, hint, can, _ := upgradePlan(agentRef{ID: "mystery", Command: "mystery"}, "unknown", `D:\x\mystery.exe`, "")
	if can {
		t.Errorf("未知来源不应可升级")
	}
	if !strings.Contains(hint, "手动") {
		t.Errorf("未知来源应给出人工指引: %q", hint)
	}
}

func TestGuessNpmPackage(t *testing.T) {
	cases := []struct{ path, want string }{
		{`C:\Users\u\AppData\Roaming\npm\node_modules\@openai\codex\bin\codex.js`, "@openai/codex"},
		{`/usr/lib/node_modules/opencode-ai/bin/opencode`, "opencode-ai"},
		{`D:\nothing\here`, ""},
	}
	for _, c := range cases {
		if got := guessNpmPackage(c.path); got != c.want {
			t.Errorf("guessNpmPackage(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

func TestSemverRe(t *testing.T) {
	cases := map[string]string{
		"codex-cli 0.163.0":     "0.163.0",
		"2.1.282 (Claude Code)": "2.1.282",
		"v1.2.3-beta.4":         "1.2.3-beta.4",
		"gemini 0.68.0\n":       "0.68.0",
		"no version here":       "",
	}
	for in, want := range cases {
		m := semverRe.FindStringSubmatch(in)
		got := ""
		if len(m) > 1 {
			got = m[1]
		}
		if got != want {
			t.Errorf("semverRe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatUpgradeLogTruncates(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 600; i++ {
		b.WriteString("line\r\n")
	}
	out := formatUpgradeLog(b.String())
	if strings.Contains(out, "\r") {
		t.Errorf("应统一换行符")
	}
	if !strings.Contains(out, "已截断") {
		t.Errorf("超长日志应提示已截断")
	}
	if len(strings.Split(out, "\n")) > 420 {
		t.Errorf("截断后行数过多: %d", len(strings.Split(out, "\n")))
	}
}

// ---- 诊断 ----

func TestDiagBuiltinAgent(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rep := srv.diagAgent(config.Agent{ID: "fusion", Name: "Fusion", Command: "__self__"}, false)
	if rep.Verdict != "ok" {
		t.Fatalf("内置 Agent 应健康，得到 %s (%s)", rep.Verdict, rep.Summary)
	}
	if len(rep.Items) < 2 {
		t.Errorf("诊断项过少: %d", len(rep.Items))
	}
}

func TestDiagMissingCommand(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rep := srv.diagAgent(config.Agent{
		ID: "ghost", Name: "Ghost", Command: "definitely-not-a-real-cmd-xyz",
	}, false)
	if rep.Verdict != "broken" {
		t.Fatalf("命令缺失应为 broken，得到 %s", rep.Verdict)
	}
	found := false
	for _, it := range rep.Items {
		if it.Key == "command" && it.Status == "fail" && it.Fixable {
			found = true
		}
	}
	if !found {
		t.Errorf("应有可修复的 command 失败项: %+v", rep.Items)
	}
	hasInstall := false
	for _, p := range rep.RepairPlan {
		if p == "install" {
			hasInstall = true
		}
	}
	if !hasInstall {
		t.Errorf("修复计划应含 install: %v", rep.RepairPlan)
	}
}

func TestDiagProviderMissing(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		for i := range c.Gateway.Providers {
			c.Gateway.Providers[i].Enabled = false
		}
	})
	rep := srv.diagAgent(config.Agent{ID: "x", Name: "X", Command: "echo"}, false)
	bad := false
	for _, it := range rep.Items {
		if it.Key == "provider" && it.Status == "fail" {
			bad = true
		}
	}
	if !bad {
		t.Errorf("无启用提供方时应报 provider 失败: %+v", rep.Items)
	}
}

func TestValidateConfigFile(t *testing.T) {
	dir := t.TempDir()

	good := filepath.Join(dir, "good.json")
	_ = os.WriteFile(good, []byte(`{"a":1}`), 0o600)
	if p := validateConfigFile(AgentConfigPlan{Path: good, Kind: "json"}); p != "" {
		t.Errorf("合法 JSON 不应报错: %s", p)
	}

	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"a":`), 0o600)
	if p := validateConfigFile(AgentConfigPlan{Path: bad, Kind: "json"}); p == "" {
		t.Errorf("非法 JSON 应报错")
	}

	empty := filepath.Join(dir, "empty.json")
	_ = os.WriteFile(empty, []byte("  "), 0o600)
	if p := validateConfigFile(AgentConfigPlan{Path: empty, Kind: "json"}); p != "文件为空" {
		t.Errorf("空文件应报错，得到 %q", p)
	}

	toml := filepath.Join(dir, "bad.toml")
	_ = os.WriteFile(toml, []byte("[model_providers.fusion\nbase_url = \"x\"\n"), 0o600)
	if p := validateConfigFile(AgentConfigPlan{Path: toml, Kind: "toml"}); p == "" {
		t.Errorf("括号不平衡的 TOML 应报错")
	}

	env := filepath.Join(dir, "bad.env")
	_ = os.WriteFile(env, []byte("GOOD=1\nBADLINE\n"), 0o600)
	if p := validateConfigFile(AgentConfigPlan{Path: env, Kind: "env"}); p == "" {
		t.Errorf("缺 = 的 env 应报错")
	}
}

// ---- 诊断/修复接口 ----

func TestHandleDiagnoseHTTP(t *testing.T) {
	srv, _ := newTestServer(t, nil)

	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest("GET", "/api/agents/fusion/diagnose", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var rep DiagReport
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if rep.AgentID != "fusion" {
		t.Errorf("agentId 不对: %s", rep.AgentID)
	}

	rec2 := httptest.NewRecorder()
	srv.handleAgentItem(rec2, httptest.NewRequest("GET", "/api/agents/nope/diagnose", nil))
	if rec2.Code != 404 {
		t.Errorf("未知 Agent 应 404，得到 %d", rec2.Code)
	}

	rec3 := httptest.NewRecorder()
	srv.handleAgentItem(rec3, httptest.NewRequest("POST", "/api/agents/fusion/diagnose", nil))
	if rec3.Code != 405 {
		t.Errorf("POST diagnose 应 405，得到 %d", rec3.Code)
	}
}

func TestHandleRepairFixesModelBinding(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		for i := range c.Agents {
			if c.Agents[i].ID == "fusion" {
				c.Agents[i].ProviderID = "not-exist"
				c.Agents[i].Model = ""
			}
		}
	})

	before := srv.diagAgent(mustAgent(t, st.Get(), "fusion"), false)
	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest("POST", "/api/agents/fusion/repair", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var res RepairResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(res.Steps) == 0 {
		t.Errorf("应有修复步骤")
	}
	after := mustAgent(t, st.Get(), "fusion")
	prov := ""
	for _, p := range st.Get().Gateway.Providers {
		if p.Enabled && p.ID == after.ProviderID {
			prov = p.ID
		}
	}
	if prov == "" {
		t.Errorf("修复后 providerId 仍无效: %q", after.ProviderID)
	}
	if after.Model == "" {
		t.Errorf("修复后模型不应为空")
	}
	if before.Verdict == res.After.Verdict && before.Verdict == "broken" {
		t.Logf("提示：修复前后都是 broken（可能环境缺少依赖），steps=%d", len(res.Steps))
	}
}

func TestRepairUnknownAgent(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest("POST", "/api/agents/nope/repair", nil))
	if rec.Code != 404 {
		t.Errorf("未知 Agent 应 404，得到 %d", rec.Code)
	}
}

func TestInstallPlanKnown(t *testing.T) {
	for _, id := range []string{"claude-code", "codex", "gemini-cli", "kimi-code", "opencode", "pi"} {
		p := installPlan(config.Agent{ID: id})
		if p.Command == "" {
			t.Errorf("%s 应有安装命令", id)
		}
		if !strings.Contains(p.Command, "npm install -g") {
			t.Errorf("%s 安装命令应走 npm: %q", id, p.Command)
		}
	}
	if p := installPlan(config.Agent{ID: "mystery"}); p.Command != "" || p.Hint == "" {
		t.Errorf("未知工具应只给指引: %+v", p)
	}
}

// ---- 默认 Agent ----

func TestSetDefaultAgentHTTP(t *testing.T) {
	srv, st := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest("POST", "/api/agents/codex/default", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := st.Get().DefaultAgentID; got != "codex" {
		t.Errorf("默认 Agent 未更新: %q", got)
	}
	rec2 := httptest.NewRecorder()
	srv.handleAgentItem(rec2, httptest.NewRequest("POST", "/api/agents/nope/default", nil))
	if rec2.Code != 404 {
		t.Errorf("未知 Agent 应 404，得到 %d", rec2.Code)
	}
	rec3 := httptest.NewRecorder()
	srv.handleAgentItem(rec3, httptest.NewRequest("GET", "/api/agents/codex/default", nil))
	if rec3.Code != 405 {
		t.Errorf("GET 应 405，得到 %d", rec3.Code)
	}
}

// ---- 版本 HTTP ----

func TestAgentVersionsHTTP(t *testing.T) {
	srv, _ := newTestServer(t, nil)

	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest("GET", "/api/agents/versions", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct {
		Items []AgentVersionInfo `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(body.Items) < 12 {
		t.Errorf("应返回 >= 12 条，得到 %d", len(body.Items))
	}
	for _, it := range body.Items {
		if it.AgentID == "fusion" {
			if it.Manager != "builtin" || it.CanUpgrade {
				t.Errorf("fusion 版本信息不对: %+v", it)
			}
		}
	}
}

func TestAgentVersionSingleHTTP(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest("GET", "/api/agents/fusion/version", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	var info AgentVersionInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.AgentID != "fusion" || !info.Installed {
		t.Errorf("fusion 应标记已安装: %+v", info)
	}
}

func TestUpgradeBuiltinRejectedHTTP(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest("POST", "/api/agents/fusion/upgrade", nil))
	if rec.Code != 400 {
		t.Errorf("内置 Agent 升级应 400，得到 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "面板") {
		t.Errorf("应提示随面板升级: %s", rec.Body.String())
	}
}

// ---- 导出 ----

func TestExportRendering(t *testing.T) {
	tabs := []ExportTab{
		{Title: "终端A", Agent: "Fusion", Model: "m1", Dir: "D:/a", Content: "line1\nline2"},
		{Title: "终端B", Agent: "Codex", Model: "m2", Dir: "D:/b", Status: "exited", ExitCode: 2, Content: "err"},
	}
	now := time.Now()

	txt := renderTxt(tabs, now)
	for _, want := range []string{"goFusionAgent 终端输出导出", "终端A", "终端B", "line1", "已退出 (code 2)"} {
		if !strings.Contains(txt, want) {
			t.Errorf("txt 缺少 %q", want)
		}
	}

	md := renderMD(tabs, now)
	for _, want := range []string{"---", "content_fingerprint: FP-", "# 终端输出导出", "```text"} {
		if !strings.Contains(md, want) {
			t.Errorf("md 缺少 %q", want)
		}
	}
	if !strings.HasPrefix(md, "---\n") {
		t.Errorf("md 应以 front-matter 开头")
	}
}

func TestExportFingerprintStable(t *testing.T) {
	tabs := []ExportTab{{Title: "t", Content: "abc"}}
	line := func(s string) string {
		for _, ln := range strings.Split(s, "\n") {
			if strings.HasPrefix(ln, "content_fingerprint:") {
				return ln
			}
		}
		return ""
	}
	a := line(renderMD(tabs, time.Now()))
	b := line(renderMD(tabs, time.Now()))
	if a == "" || a != b {
		t.Errorf("同内容指纹应一致: %q vs %q", a, b)
	}
	c := line(renderMD([]ExportTab{{Title: "t", Content: "xyz"}}, time.Now()))
	if a == c {
		t.Errorf("不同内容指纹应不同")
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"normal-name": "normal-name",
		"有 空格 的":      "有-空格-的",
		"../../etc":   "etc",
		"a/b\\c":      "a-b-c",
		"":            "",
		"   ":         "",
	}
	for in, want := range cases {
		if got := sanitizeName(in); got != want {
			t.Errorf("sanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("字", 100)
	if n := len([]rune(sanitizeName(long))); n > 40 {
		t.Errorf("超长名称未截断: %d", n)
	}
}

// mustAgent 按 ID 取 Agent，不存在则失败。
func mustAgent(t *testing.T, cfg *config.Config, id string) config.Agent {
	t.Helper()
	for _, a := range cfg.Agents {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("agent %s 不存在", id)
	return config.Agent{}
}
