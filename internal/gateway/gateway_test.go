package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

func newTestGateway(mutate func(*config.Config)) *Gateway {
	cfg := config.Default()
	// 测试默认关闭本地令牌校验，令牌相关用例显式开启
	cfg.Gateway.Token = ""
	if mutate != nil {
		mutate(cfg)
	}
	return New(cfg)
}

func TestResolveByModel(t *testing.T) {
	g := newTestGateway(nil)
	p, model, err := g.Resolve("claude-sonnet-4-20250514", "", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if p.ID != "anthropic" {
		t.Fatalf("expected anthropic, got %s", p.ID)
	}
	if model != "claude-sonnet-4-20250514" {
		t.Fatalf("model should stay unchanged, got %s", model)
	}
}

func TestResolveFallbackDefault(t *testing.T) {
	g := newTestGateway(nil)
	p, _, err := g.Resolve("unknown-model-xyz", "", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if p.ID != "openai" {
		t.Fatalf("expected default openai, got %s", p.ID)
	}
}

func TestResolveProviderPrefix(t *testing.T) {
	g := newTestGateway(nil)
	p, model, err := g.Resolve("google/gemini-2.5-flash", "", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if p.ID != "google" || model != "gemini-2.5-flash" {
		t.Fatalf("prefix routing failed: provider=%s model=%s", p.ID, model)
	}
}

func TestResolveProtocolFilter(t *testing.T) {
	g := newTestGateway(nil)
	// anthropic 协议请求优先命中 anthropic 提供方
	p, _, err := g.Resolve("claude-sonnet-4-20250514", "", "anthropic")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if p.Protocol != "anthropic" {
		t.Fatalf("expected anthropic protocol, got %s", p.Protocol)
	}
}

func TestResolvePerAgentMode(t *testing.T) {
	g := newTestGateway(func(c *config.Config) { c.Gateway.Mode = "per-agent" })
	p, _, err := g.Resolve("gpt-4o", "claude-code", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if p.ID != "anthropic" {
		t.Fatalf("per-agent 模式应按 Agent 绑定的 provider 路由，got %s", p.ID)
	}
}

func TestResolveUnifiedPrefersModelOwner(t *testing.T) {
	// 统一模式下，即使指定了 Agent，只要模型不在该 Agent 的提供方也应回落到模型归属提供方
	g := newTestGateway(nil)
	p, _, err := g.Resolve("gemini-2.5-pro", "claude-code", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if p.ID != "google" {
		t.Fatalf("expected google, got %s", p.ID)
	}
}

func TestProvidersSortedByPriority(t *testing.T) {
	g := newTestGateway(nil)
	ps := g.Providers()
	if len(ps) != 3 {
		t.Fatalf("expected 3 enabled providers, got %d", len(ps))
	}
	if ps[0].ID != "openai" || ps[2].ID != "google" {
		t.Fatalf("priority sort failed: %v", []string{ps[0].ID, ps[1].ID, ps[2].ID})
	}
}

func TestProvidersSkipDisabledAndEmptyBaseURL(t *testing.T) {
	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{
			{ID: "a", Enabled: true, BaseURL: "https://a"},
			{ID: "b", Enabled: false, BaseURL: "https://b"},
			{ID: "c", Enabled: true, BaseURL: ""},
		}
	})
	ps := g.Providers()
	if len(ps) != 1 || ps[0].ID != "a" {
		t.Fatalf("expected only provider a, got %+v", ps)
	}
}

func TestNoProviders(t *testing.T) {
	g := newTestGateway(func(c *config.Config) { c.Gateway.Providers = nil })
	if _, _, err := g.Resolve("any", "", ""); err == nil {
		t.Fatalf("expected error when no providers")
	}
	if _, err := g.DefaultProvider(); err == nil {
		t.Fatalf("expected DefaultProvider error when no providers")
	}
}

func TestJoinURL(t *testing.T) {
	cases := []struct{ base, path, want string }{
		{"https://api.openai.com/v1", "/v1/chat/completions", "https://api.openai.com/v1/chat/completions"},
		{"https://api.openai.com/v1/", "/v1/models", "https://api.openai.com/v1/models"},
		{"https://api.anthropic.com", "/v1/messages", "https://api.anthropic.com/v1/messages"},
		{"https://example.com/v1", "/v1", "https://example.com/v1"},
		{"https://example.com", "chat", "https://example.com/chat"},
	}
	for _, c := range cases {
		if got := joinURL(c.base, c.path); got != c.want {
			t.Errorf("joinURL(%q,%q)=%q want %q", c.base, c.path, got, c.want)
		}
	}
}

func TestAuthorized(t *testing.T) {
	g := newTestGateway(func(c *config.Config) { c.Gateway.Token = "abc" })

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	if g.authorized(req) {
		t.Fatal("expected unauthorized without token")
	}
	req.Header.Set("Authorization", "Bearer abc")
	if !g.authorized(req) {
		t.Fatal("expected authorized with bearer token")
	}
	req2 := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req2.Header.Set("x-api-key", "abc")
	if !g.authorized(req2) {
		t.Fatal("expected authorized with x-api-key")
	}

	open := newTestGateway(func(c *config.Config) { c.Gateway.Token = "" })
	if !open.authorized(httptest.NewRequest(http.MethodGet, "/v1/models", nil)) {
		t.Fatal("empty token should allow all")
	}
}

func TestHandleModelsAggregates(t *testing.T) {
	g := newTestGateway(nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	g.HandleProxy(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"gpt-4o", "claude-sonnet-4-20250514", "gemini-2.5-pro", "\"owned_by\""} {
		if !strings.Contains(body, want) {
			t.Errorf("models response missing %q: %s", want, body)
		}
	}
	// 未启用的 deepseek 不应出现
	if strings.Contains(body, "deepseek-chat") {
		t.Errorf("disabled provider model should not be listed: %s", body)
	}
}

func TestHandleProxyUnauthorized(t *testing.T) {
	g := newTestGateway(func(c *config.Config) { c.Gateway.Token = "secret" })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	g.HandleProxy(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestHandleAnthropicRejectsOpenAIProvider(t *testing.T) {
	g := newTestGateway(nil)
	rec := httptest.NewRecorder()
	body := `{"model":"gpt-4o","messages":[]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	g.HandleProxy(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for protocol mismatch, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "anthropic") {
		t.Errorf("error message should mention protocol: %s", rec.Body.String())
	}
}

func TestForwardStreamsUpstream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Path; got != "/v1/chat/completions" {
			t.Errorf("upstream path = %s", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test" {
			t.Errorf("auth header = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{
			{ID: "openai", Name: "fake", BaseURL: upstream.URL + "/v1", APIKey: "sk-test", Models: []string{"gpt-4o"}, Enabled: true, Protocol: "openai"},
		}
		c.Gateway.Default = "openai"
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[]}`))
	g.HandleProxy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
	if rec.Header().Get("X-Fusion-Provider") != "openai" {
		t.Fatalf("missing provider header")
	}
}

func TestAnthropicForwardUsesAPIKeyHeader(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-ant" {
			t.Errorf("x-api-key = %q", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("anthropic-version") == "" {
			t.Errorf("missing anthropic-version")
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{
			{ID: "anthropic", Name: "fake", BaseURL: upstream.URL, APIKey: "sk-ant", Models: []string{"claude-sonnet-4-20250514"}, Enabled: true, Protocol: "anthropic"},
		}
		c.Gateway.Default = "anthropic"
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-20250514","messages":[]}`))
	g.HandleProxy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
}
