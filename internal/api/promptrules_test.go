package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fusionagent/internal/config"
	"fusionagent/internal/keepalive"
)

// 提示词规则：保存后必须真的进系统提示与约定文件（含「只改网关不关规则」的继承）。
func TestPromptRulesConfigInheritance(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.PromptRules = config.PromptRules{Enabled: true, Text: "- 用中文", Scope: "all"}
	})
	// 只改网关：规则必须保留
	if rec := postConfig(t, srv, `{"gateway":{"mode":"per-agent"}}`); rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	pr := st.Get().PromptRules
	if !pr.Enabled || pr.Text != "- 用中文" || pr.Scope != "all" {
		t.Fatalf("只改网关时规则被破坏: %+v", pr)
	}

	// 只改 enabled：text/scope 保留
	if rec := postConfig(t, srv, `{"promptRules":{"enabled":false}}`); rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	pr = st.Get().PromptRules
	if pr.Enabled {
		t.Fatal("显式关闭未生效")
	}
	if pr.Text != "- 用中文" || pr.Scope != "all" {
		t.Fatalf("未给出的字段应保留: %+v", pr)
	}

	// 显式清空 text 应生效（用户真的想删掉规则）
	if rec := postConfig(t, srv, `{"promptRules":{"text":""}}`); rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if st.Get().PromptRules.Text != "" {
		t.Fatal("显式清空 text 未生效")
	}
}

// scope=builtin 时不应写外部 CLI 的约定文件（用户明确只要内置生效）。
func TestPromptRulesScopeBuiltinSkipsFiles(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.PromptRules = config.PromptRules{Enabled: true, Text: "- 内部规则", Scope: "builtin"}
		c.KeepAlive = config.KeepAlive{Enabled: false}
		c.Tree = []config.TreeNode{{Path: root, AgentID: "codex", Agent: "Codex", Model: "m"}}
	})
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "codex"))
	if err != nil {
		t.Fatal(err)
	}
	if keepalive.HasRulesBlock(filepath.Join(root, "AGENTS.md")) {
		t.Fatal("scope=builtin 不应写约定文件")
	}
	for _, kv := range spec.Env {
		if strings.HasPrefix(kv, "FUSION_RULES=") {
			t.Fatalf("scope=builtin 不应注入 FUSION_RULES: %v", spec.Env)
		}
	}
}

// scope=all：写约定文件 + 注入环境变量 + 横幅可见。
func TestPromptRulesScopeAllInjects(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.PromptRules = config.PromptRules{Enabled: true, Text: "- 先给结论", Scope: "all"}
		c.KeepAlive = config.KeepAlive{Enabled: false}
		c.Tree = []config.TreeNode{{Path: root, AgentID: "fusion", Agent: "Fusion", Model: "m"}}
	})
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "fusion"))
	if err != nil {
		t.Fatal(err)
	}
	if !keepalive.HasRulesBlock(filepath.Join(root, "AGENTS.md")) {
		t.Fatal("应写入 AGENTS.md")
	}
	env := strings.Join(spec.Env, "\n")
	if !strings.Contains(env, "FUSION_RULES=1") || !strings.Contains(env, "FUSION_RULES_FILE=") {
		t.Fatalf("缺少规则环境变量:\n%s", env)
	}
	if !strings.Contains(spec.KeepAlive, "提示词规则") {
		t.Fatalf("横幅应显示规则注入情况: %q", spec.KeepAlive)
	}
	// 规则文件必须真的落盘（CLI/内置 Agent 都靠它读正文）
	if txt := readText(filepath.Join(root, filepath.FromSlash(keepalive.SubDir), keepalive.RulesName)); !strings.Contains(txt, "先给结论") {
		t.Fatalf("规则文件内容缺失:\n%s", txt)
	}
}

// GET /api/prompt-rules 要能如实报告「注入了没有」。
func TestPromptRulesEndpoint(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.PromptRules = config.PromptRules{Enabled: true, Text: "- 规则A", Scope: "all"}
		c.DefaultAgentID = "fusion"
		c.KeepAlive = config.KeepAlive{Enabled: false}
	})
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	rec := doReq(mux, http.MethodGet, "/api/prompt-rules?dir="+urlQueryEscape(root), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	if body["enabled"] != true || body["text"] != "- 规则A" {
		t.Fatalf("返回值不对: %+v", body)
	}
	if got := body["injected"].([]any); len(got) != 0 {
		t.Fatalf("注入前不应有已注入项: %v", got)
	}

	rec = doReq(mux, http.MethodPost, "/api/prompt-rules", map[string]any{"dir": root})
	if rec.Code != 200 {
		t.Fatalf("inject status=%d body=%s", rec.Code, rec.Body.String())
	}
	after := decodeMap(rec.Body.Bytes())
	if after["ok"] != true || after["enabled"] != true {
		t.Fatalf("注入失败: %+v", after)
	}
	if !keepalive.HasRulesBlock(filepath.Join(root, "AGENTS.md")) {
		t.Fatal("POST 后应写入规则区块")
	}

	// 再查应报告已注入
	rec = doReq(mux, http.MethodGet, "/api/prompt-rules?dir="+urlQueryEscape(root), nil)
	body = decodeMap(rec.Body.Bytes())
	if got := body["injected"].([]any); len(got) == 0 {
		t.Fatalf("注入后应报告已注入: %+v", body)
	}
}

// 技能导入：列出来源、列出技能、按名字导入（不存在的名字要给明确错误）。
func TestSkillImportEndpoints(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	rec := doReq(mux, http.MethodGet, "/api/skills/import-sources", nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d", rec.Code)
	}
	body := decodeMap(rec.Body.Bytes())
	if _, ok := body["sources"].([]any); !ok {
		t.Fatalf("应返回 sources 数组: %+v", body)
	}

	// 自定义目录：列出 → 导入指定名字
	lib := t.TempDir()
	skillDir := filepath.Join(lib, "demo-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: demo-skill\ndescription: 演示\n---\n\n# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec = doReq(mux, http.MethodPost, "/api/skills/import", map[string]any{
		"source": "dir:" + lib, "list": true,
	})
	if rec.Code != 200 {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	body = decodeMap(rec.Body.Bytes())
	items, _ := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("应列出 1 个技能: %+v", body)
	}

	// 指定不存在的名字必须 400（而不是静默成功）
	rec = doReq(mux, http.MethodPost, "/api/skills/import", map[string]any{
		"source": "dir:" + lib, "names": []string{"no-such-skill"},
	})
	if rec.Code != 400 {
		t.Fatalf("未知技能名应 400，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

// 技能列表接口要能返回当前目录可见的技能（含新建的）。
func TestSkillsListEndpoint(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".fusion", "skills", "tz")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: tz\ndescription: 时区\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	rec := doReq(mux, http.MethodGet, "/api/skills?dir="+urlQueryEscape(root), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	items, _ := body["items"].([]any)
	found := false
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m["name"] == "tz" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应列出项目技能 tz: %+v", body)
	}
}
