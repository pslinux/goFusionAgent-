package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

func postConfig(t *testing.T, srv *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/config/full", strings.NewReader(body))
	srv.handleConfigFull(rec, req)
	return rec
}

func TestConfigFullPartialGatewayKeepsOtherSections(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Gateway.Providers[0].APIKey = "sk-secret"
		c.Tree = []config.TreeNode{{Path: t.TempDir(), AgentID: "codex"}}
	})
	before := st.Get()
	agentsBefore := len(before.Agents)
	treeBefore := len(before.Tree)
	providersBefore := len(before.Gateway.Providers)

	rec := postConfig(t, srv, `{"gateway":{"mode":"per-agent"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	after := st.Get()
	if after.Gateway.Mode != "per-agent" {
		t.Fatalf("mode not applied: %s", after.Gateway.Mode)
	}
	if len(after.Gateway.Providers) != providersBefore {
		t.Fatalf("providers lost: %d -> %d", providersBefore, len(after.Gateway.Providers))
	}
	if after.Gateway.Providers[0].APIKey != "sk-secret" {
		t.Fatalf("api key lost: %q", after.Gateway.Providers[0].APIKey)
	}
	if len(after.Agents) != agentsBefore || len(after.Tree) != treeBefore {
		t.Fatalf("agents/tree lost: agents %d->%d tree %d->%d", agentsBefore, len(after.Agents), treeBefore, len(after.Tree))
	}
	if after.Gateway.Token != before.Gateway.Token || after.Gateway.LocalURL != before.Gateway.LocalURL {
		t.Fatalf("token/localUrl lost: %+v", after.Gateway)
	}
}

// TestConfigFullGatewayOnlyKeepsAuthAndAgentDefaults 锁定一个真实的数据丢失缺陷：
//
// 只提交 gateway 段时，auth / defaultAgentId / repairAgentId / exportsDir / dataDir
// 曾被 json.Unmarshal 的零值覆盖。最严重的后果是 auth.enabled 被静默改成 false
// ——也就是「保存一次网关设置，面板就变成不需要密码」。
// 这类缺陷从现象上表现为「安全设置自己失效了」，很难反查到原因，必须有断言钉住。
func TestConfigFullGatewayOnlyKeepsAuthAndAgentDefaults(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Auth = config.Auth{
			Enabled:      true,
			LocalBypass:  false,
			SessionHours: 12,
			TOTPRequired: true,
			Issuer:       "goFusionAgent",
		}
		c.DefaultAgentID = "fusion"
		c.RepairAgentID = "codex"
		c.ExportsDir = "exports"
		c.DataDir = "data"
	})

	rec := postConfig(t, srv, `{"gateway":{"mode":"per-agent"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}

	after := st.Get()
	if !after.Auth.Enabled {
		t.Fatalf("auth.enabled 被清空：保存网关设置把登录关掉了")
	}
	if after.Auth.Issuer != "goFusionAgent" || after.Auth.SessionHours != 12 || !after.Auth.TOTPRequired {
		t.Fatalf("auth 其它字段丢失: %+v", after.Auth)
	}
	if after.DefaultAgentID != "fusion" {
		t.Fatalf("defaultAgentId 丢失: %q", after.DefaultAgentID)
	}
	if after.RepairAgentID != "codex" {
		t.Fatalf("repairAgentId 丢失: %q", after.RepairAgentID)
	}
	if after.ExportsDir != "exports" || after.DataDir != "data" {
		t.Fatalf("exportsDir/dataDir 丢失: %q / %q", after.ExportsDir, after.DataDir)
	}
	if after.Gateway.Mode != "per-agent" {
		t.Fatalf("gateway.mode 未生效: %q", after.Gateway.Mode)
	}
	if after.Version != 0 && after.Version < 1 {
		t.Fatalf("version 被清空: %d", after.Version)
	}
}

func TestConfigFullAgentsOnlyKeepsGateway(t *testing.T) {
	srv, st := newTestServer(t, nil)
	before := st.Get().Gateway.Providers[0].APIKey
	rec := postConfig(t, srv, `{"agents":[{"id":"x","name":"X","command":"echo"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	// 提交 1 个自定义 + 自动补齐内置清单，总数应以 Default() 为准（不写死数字）。
	// 写死 14（=1+13）时，每新增内置 Agent 都要改测试，属「假红制造机」（见 D-115）。
	wantTotal := 1 + len(config.Default().Agents)
	if len(st.Get().Agents) != wantTotal {
		t.Fatalf("agents not replaced (应为提交的 1 个 + 补齐 %d 个内置): got %d",
			len(config.Default().Agents), len(st.Get().Agents))
	}
	// 提交的 Agent 必须生效
	foundX := false
	for _, a := range st.Get().Agents {
		if a.ID == "x" && a.Command == "echo" {
			foundX = true
		}
	}
	if !foundX {
		t.Fatalf("提交的 Agent 未生效: %+v", st.Get().Agents)
	}
	// 内置 fusion 不能在批量替换时被丢掉，否则「默认 Agent」与「修复能力」会失效
	if !hasAgentID(st.Get().Agents, "fusion") {
		t.Fatalf("批量替换后丢失内置 fusion: %+v", st.Get().Agents)
	}
	if st.Get().Gateway.Providers[0].APIKey != before {
		t.Fatal("gateway providers should be preserved")
	}
}

func TestConfigFullPreservesAPIKeyWhenBlank(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Gateway.Providers[0].APIKey = "sk-original"
	})
	body := `{"gateway":{"providers":[{"id":"openai","name":"OpenAI","baseUrl":"https://api.openai.com/v1","apiKey":"","models":["gpt-4o"],"enabled":true,"protocol":"openai"}]}}`
	rec := postConfig(t, srv, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := st.Get().Gateway.Providers[0].APIKey; got != "sk-original" {
		t.Fatalf("key overwritten: %q", got)
	}

	// __CLEAR__ 显式清空
	body = `{"gateway":{"providers":[{"id":"openai","name":"OpenAI","baseUrl":"https://api.openai.com/v1","apiKey":"__CLEAR__","models":["gpt-4o"],"enabled":true,"protocol":"openai"}]}}`
	if rec := postConfig(t, srv, body); rec.Code != http.StatusOK {
		t.Fatalf("clear status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := st.Get().Gateway.Providers[0].APIKey; got != "" {
		t.Fatalf("key not cleared: %q", got)
	}
}

func TestConfigFullRejectsInvalidProviders(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	cases := []struct{ name, body, want string }{
		{"duplicate", `{"gateway":{"providers":[{"id":"a"},{"id":"a"}]}}`, "重复"},
		{"empty id", `{"gateway":{"providers":[{"id":"","enabled":true}]}}`, "不能为空"},
		{"bad protocol", `{"gateway":{"providers":[{"id":"a","protocol":"grpc"}]}}`, "未知协议"},
		{"bad mode", `{"gateway":{"mode":"whatever"}}`, "未知网关模式"},
	}
	for _, c := range cases {
		rec := postConfig(t, srv, c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d body=%s", c.name, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: body = %s, want contains %q", c.name, rec.Body.String(), c.want)
		}
	}
}

func TestConfigFullResponseHidesAPIKeys(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.Providers[0].APIKey = "sk-super-secret"
	})
	rec := httptest.NewRecorder()
	srv.handleConfig(rec, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sk-super-secret") {
		t.Fatalf("api key leaked: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.handleProviders(rec, httptest.NewRequest(http.MethodGet, "/api/providers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("providers status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sk-super-secret") {
		t.Fatalf("api key leaked via providers: %s", rec.Body.String())
	}
	var body struct {
		Providers []map[string]interface{} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Providers[0]["hasKey"] != true {
		t.Fatalf("expected hasKey=true: %+v", body.Providers[0])
	}
}

func TestGatewayServiceSeesConfigUpdates(t *testing.T) {
	srv, st := newTestServer(t, nil)
	if p, _, _ := srv.gateway.Resolve("gpt-4o", "claude-code", ""); p.ID != "openai" {
		t.Fatalf("expected unified openai first, got %s", p.ID)
	}

	rec := postConfig(t, srv, `{"gateway":{"mode":"per-agent"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if st.Get().Gateway.Mode != "per-agent" {
		t.Fatal("mode not persisted")
	}
	// gateway 持有的是同一配置指针，必须立即看到新配置
	p, _, err := srv.gateway.Resolve("gpt-4o", "claude-code", "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if p.ID != "anthropic" {
		t.Fatalf("gateway did not pick up new config: %s", p.ID)
	}
}

func TestConfigFullClearsDanglingProviderRef(t *testing.T) {
	srv, st := newTestServer(t, nil)
	body := `{"gateway":{"providers":[{"id":"openai","name":"OpenAI","baseUrl":"https://api.openai.com/v1","models":["gpt-4o"],"enabled":true}]}}`
	rec := postConfig(t, srv, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	for _, a := range st.Get().Agents {
		if a.ProviderID != "" && a.ProviderID != "openai" {
			t.Fatalf("dangling provider ref on %s: %s", a.ID, a.ProviderID)
		}
	}
	if st.Get().Gateway.Default != "openai" {
		t.Fatalf("default should fall back to openai, got %s", st.Get().Gateway.Default)
	}
}
