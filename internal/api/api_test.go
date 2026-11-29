package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fusionagent/internal/agents"
	"fusionagent/internal/config"
	"fusionagent/internal/db"
	"fusionagent/internal/gateway"
	"fusionagent/internal/store"
	"fusionagent/internal/terminal"
)

func newTestServer(t *testing.T, mutate func(*config.Config)) (*Server, *store.Store) {
	t.Helper()
	st, err := store.New(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if mutate != nil {
		cfg := st.Get()
		mutate(cfg)
		if err := st.Save(); err != nil {
			t.Fatalf("save: %v", err)
		}
	}
	cfg := st.Get()
	// 关键：绝不能用 db.Open("")。
	// 那是一个 **进程级共享** 的内存库（file::memory:?cache=shared），
	// 于是本包所有测试共用同一份审计表：某个测试写入一条 fail 审计，
	// 另一个测试的「干净环境应为健康」巡检就会读到它并判 mid。
	// 表现是单跑绿、全量随机红（真实踩过：TestInspectionHealthyWhenClean 偶发失败，
	// 且失败信息里出现别的测试留下的 agent.chat 失败记录）。
	dbh, _ := db.Open(filepath.Join(t.TempDir(), "api-test.db"))
	// Windows 上打开中的 sqlite 文件无法删除：TempDir 的清理会在测试结束后
	// RemoveAll 失败，把「测试全过」变成 FAIL。必须先关库（t.Cleanup 逆序执行，
	// 这里注册的清理会早于 TempDir 的 RemoveAll 执行）。
	if dbh != nil {
		t.Cleanup(func() { _ = dbh.Close() })
	}
	return New(st, agents.New(cfg), gateway.New(cfg), terminal.NewManager(cfg.Shell), dbh), st
}

func TestPathWithin(t *testing.T) {
	base := filepath.Join("tmp", "proj")
	if !pathWithin(base, base) {
		t.Fatal("same path should be within")
	}
	if !pathWithin(filepath.Join(base, "sub", "x"), base) {
		t.Fatal("child should be within")
	}
	if pathWithin(filepath.Join("tmp", "proj2"), base) {
		t.Fatal("sibling with shared prefix must not match")
	}
	if pathWithin(filepath.Dir(base), base) {
		t.Fatal("parent should not be within")
	}
}

func TestMatchTreeLongestPrefix(t *testing.T) {
	root := t.TempDir()
	outer := root
	inner := filepath.Join(root, "web")
	tree := []config.TreeNode{
		{Path: outer, AgentID: "pi", Agent: "Pi"},
		{Path: inner, AgentID: "claude-code", Agent: "Claude Code"},
	}
	got, ok := matchTree(tree, filepath.Join(inner, "src"))
	if !ok || got.AgentID != "claude-code" {
		t.Fatalf("expected deepest match, got %+v ok=%v", got, ok)
	}
	if _, ok := matchTree(tree, filepath.Join(root, "..", "outside")); ok {
		t.Fatal("outside path should not match")
	}
}

func TestAtoiDefault(t *testing.T) {
	if atoiDefault("", 120) != 120 {
		t.Fatal("empty should return default")
	}
	if atoiDefault("80", 120) != 80 {
		t.Fatal("valid number should parse")
	}
	if atoiDefault("abc", 120) != 120 {
		t.Fatal("invalid should return default")
	}
	if atoiDefault("-5", 120) != 120 {
		t.Fatal("negative should return default")
	}
	if atoiDefault("999999999", 120) != 120 {
		t.Fatal("overflow guard should return default")
	}
}

func TestGatewayEnvInjection(t *testing.T) {
	cfg := config.Default()
	agent, _ := agents.New(cfg).Get("claude-code")
	env := strings.Join(gatewayEnv(cfg, agent, agent.Model), "\n")
	for _, want := range []string{
		"OPENAI_BASE_URL=http://127.0.0.1:8890/v1",
		"ANTHROPIC_BASE_URL=http://127.0.0.1:8890",
		"ANTHROPIC_API_KEY=fusion-local",
		"ANTHROPIC_MODEL=" + agent.Model,
		"FUSION_AGENT_ID=claude-code",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("env missing %q:\n%s", want, env)
		}
	}

	cfg.Gateway.InjectEnv = false
	env = strings.Join(gatewayEnv(cfg, agent, agent.Model), "\n")
	if strings.Contains(env, "OPENAI_BASE_URL") {
		t.Errorf("injection disabled but env present:\n%s", env)
	}

	agent.Env = map[string]string{"MY_FLAG": "1"}
	cfg.Gateway.InjectEnv = true
	env = strings.Join(gatewayEnv(cfg, agent, agent.Model), "\n")
	if !strings.Contains(env, "MY_FLAG=1") {
		t.Errorf("custom agent env missing:\n%s", env)
	}
}

func TestBuildTerminalSpecResolvesDirBinding(t *testing.T) {
	root := t.TempDir()
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Tree = []config.TreeNode{{Path: root, AgentID: "codex", Agent: "Codex", Model: "gpt-4o-mini", Provider: "openai"}}
	})
	_ = st

	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "", "model", ""))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.AgentID != "codex" || spec.Model != "gpt-4o-mini" || spec.Provider != "openai" {
		t.Fatalf("binding not applied: %+v", spec)
	}
	if spec.Dir != filepath.Clean(root) {
		t.Fatalf("dir = %s", spec.Dir)
	}

	if _, err := srv.buildTerminalSpec("t2", urlValues("dir", filepath.Join(root, "missing"))); err == nil {
		t.Fatal("expected error for missing dir")
	}
}

func TestHandleTree(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, _ := newTestServer(t, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/tree?dir="+root, nil)
	srv.handleTree(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Current string    `json:"current"`
		Items   []DirItem `json:"items"`
		Agent   map[string]string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Current != filepath.Clean(root) {
		t.Fatalf("current = %s", body.Current)
	}
	if len(body.Items) != 2 {
		t.Fatalf("expected 2 items, got %+v", body.Items)
	}
	if !body.Items[0].IsDir {
		t.Fatalf("directories should sort first: %+v", body.Items)
	}
	if body.Agent["agentId"] == "" {
		t.Fatalf("expected default agent context: %+v", body.Agent)
	}

	rec = httptest.NewRecorder()
	srv.handleTree(rec, httptest.NewRequest(http.MethodGet, "/api/tree?dir="+filepath.Join(root, "nope"), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing dir, got %d", rec.Code)
	}
}

// TestHandleTreeFileFields 钉住 v3.6.0 的树形改造对 /api/tree 的新要求：
// 树里文件与目录同层，所以**文件项必须带 size / mtime / ext / kind**。
//
// 为什么单独测：这三个字段原先只有 /api/file/list 返回，/api/tree 只给目录。
// 树合并后前端直接拿树里的文件项去渲染大小、并按 ext 记住打开方式；
// 少 ext 的症状是「换过程序又回到默认」——看代码完全不像缺字段，只能靠测试钉住。
func TestHandleTreeFileFields(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("# hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, _ := newTestServer(t, nil)

	rec := httptest.NewRecorder()
	srv.handleTree(rec, httptest.NewRequest(http.MethodGet, "/api/tree?dir="+root, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []DirItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var file *DirItem
	for i := range body.Items {
		if body.Items[i].Name == "note.md" {
			file = &body.Items[i]
		}
	}
	if file == nil {
		t.Fatalf("note.md 不在树里：%+v", body.Items)
	}
	if file.IsDir {
		t.Fatal("note.md 不应被标为目录")
	}
	if file.Size != 4 {
		t.Errorf("size = %d，期望 4（树里要显示文件大小）", file.Size)
	}
	if file.Ext != ".md" {
		t.Errorf("ext = %q，期望 .md（右侧按扩展名记住打开方式，缺它就记错键）", file.Ext)
	}
	if file.Kind != "markdown" {
		t.Errorf("kind = %q，期望 markdown", file.Kind)
	}
	if file.MTime == "" {
		t.Error("mtime 为空：文件行排序/提示要用它")
	}
	// 目录不该带文件字段（否则前端会把目录当成 0 字节文件显示大小）
	for _, it := range body.Items {
		if it.IsDir && (it.Size != 0 || it.Ext != "") {
			t.Errorf("目录 %s 不该带 size/ext：%+v", it.Name, it)
		}
	}
}

func TestHandleRoots(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleRoots(rec, httptest.NewRequest(http.MethodGet, "/api/fs/roots", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct {
		Roots []map[string]string `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Roots) == 0 {
		t.Fatal("expected at least one root")
	}
}

func TestHandleConfigRoundTrip(t *testing.T) {
	srv, st := newTestServer(t, nil)
	dir := t.TempDir()
	payload := `{"tree":[{"path":"` + escapeJSON(dir) + `","agentId":"codex","agent":"Codex","model":"gpt-4o"}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/config", strings.NewReader(payload))
	srv.handleConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(st.Get().Tree) != 1 || st.Get().Tree[0].AgentID != "codex" {
		t.Fatalf("tree not persisted: %+v", st.Get().Tree)
	}

	rec = httptest.NewRecorder()
	srv.handleConfig(rec, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
}

func TestAgentCheck(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Agents = append(c.Agents, config.Agent{
			ID: "self",
			// 用一个必定存在的可执行文件：Windows 用 cmd，Unix 用 sh
			Command: pickExistingCommand(),
		})
	})
	rec := httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest(http.MethodGet, "/api/agents/self/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["available"] != true {
		t.Fatalf("expected available, got %+v", body)
	}

	rec = httptest.NewRecorder()
	srv.handleAgentItem(rec, httptest.NewRequest(http.MethodGet, "/api/agents/nope/check", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func pickExistingCommand() string {
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "sh"
}

func urlValues(kv ...string) url.Values {
	out := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		out.Set(kv[i], kv[i+1])
	}
	return out
}

func escapeJSON(s string) string {
	return strings.ReplaceAll(s, `\`, `\\`)
}
