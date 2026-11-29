package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 单模型上游（如自建 vLLM）只提供 deepseek-v4-flash，
// Claude Code 会请求 claude-sonnet-*；网关必须把模型名改写上游实际提供的那个，
// 否则上游直接 404 model not found。
func TestForwardMapsSingleModelUpstream(t *testing.T) {
	var gotModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		gotModel = payload.Model
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "qhbig", Name: "qhbig", BaseURL: upstream.URL + "/v1",
			APIKey: "sk-test", Models: []string{"deepseek-v4-flash"},
			Enabled: true, Protocol: "both",
		}}
		c.Gateway.Default = "qhbig"
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o","messages":[]}`))
	g.HandleProxy(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if gotModel != "deepseek-v4-flash" {
		t.Fatalf("upstream model not mapped: %q", gotModel)
	}
}

// 多模型上游不能用「只有一个模型就改写」的规则，必须原样透传
func TestForwardKeepsModelForMultiModelUpstream(t *testing.T) {
	var gotModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		gotModel = payload.Model
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "p", BaseURL: upstream.URL + "/v1", APIKey: "k",
			Models: []string{"gpt-4o", "gpt-4o-mini"}, Enabled: true, Protocol: "openai",
		}}
		c.Gateway.Default = "p"
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o-mini","messages":[]}`))
	g.HandleProxy(rec, req)
	if gotModel != "gpt-4o-mini" {
		t.Fatalf("model should pass through, got %q", gotModel)
	}
}

// authStyle=bearer 时必须只发 Authorization（自建 Anthropic 兼容端点不认 x-api-key）
func TestForwardAuthStyleBearer(t *testing.T) {
	var auth, apiKey string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		apiKey = r.Header.Get("x-api-key")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "p", BaseURL: upstream.URL, APIKey: "sk-x",
			Models: []string{"deepseek-v4-flash"}, Enabled: true,
			Protocol: "anthropic", AuthStyle: "bearer",
		}}
		c.Gateway.Default = "p"
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages",
		strings.NewReader(`{"model":"deepseek-v4-flash","messages":[]}`))
	g.HandleProxy(rec, req)
	if auth != "Bearer sk-x" {
		t.Fatalf("Authorization = %q", auth)
	}
	if apiKey != "" {
		t.Fatalf("x-api-key should not be sent, got %q", apiKey)
	}
}

// authStyle=both 时两种头都发，兼容只认其中一种的上游
func TestForwardAuthStyleBoth(t *testing.T) {
	var auth, apiKey string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		apiKey = r.Header.Get("x-api-key")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "p", BaseURL: upstream.URL, APIKey: "sk-x",
			Models: []string{"m"}, Enabled: true, Protocol: "openai", AuthStyle: "both",
		}}
		c.Gateway.Default = "p"
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"m","messages":[]}`))
	g.HandleProxy(rec, req)
	if auth != "Bearer sk-x" || apiKey != "sk-x" {
		t.Fatalf("auth=%q apiKey=%q", auth, apiKey)
	}
}

// protocol=both 的提供方必须能同时承接 /v1/messages 与 /v1/chat/completions
func TestBothProtocolServesMessagesAndChat(t *testing.T) {
	var paths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "both", BaseURL: upstream.URL + "/v1", APIKey: "k",
			Models: []string{"deepseek-v4-flash"}, Enabled: true, Protocol: "both", AuthStyle: "bearer",
		}}
		c.Gateway.Default = "both"
	})

	for _, path := range []string{"/v1/messages", "/v1/chat/completions"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path,
			strings.NewReader(`{"model":"deepseek-v4-flash","messages":[]}`))
		g.HandleProxy(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[0], "/messages") || !strings.HasSuffix(paths[1], "/chat/completions") {
		t.Fatalf("upstream paths = %v", paths)
	}
}

func TestResolveBothProtocolMatchesBothKinds(t *testing.T) {
	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "both", BaseURL: "https://x", Models: []string{"deepseek-v4-flash"},
			Enabled: true, Protocol: "both",
		}}
		c.Gateway.Default = "both"
	})
	for _, kind := range []string{"openai", "anthropic"} {
		p, _, err := g.Resolve("deepseek-v4-flash", "", kind)
		if err != nil || p.ID != "both" {
			t.Fatalf("kind=%s resolved %s err=%v", kind, p.ID, err)
		}
	}
}

func TestMapModel(t *testing.T) {
	single := config.Provider{Models: []string{"deepseek-v4-flash"}}
	multi := config.Provider{Models: []string{"a", "b"}}
	empty := config.Provider{}
	cases := []struct {
		p     config.Provider
		model string
		want  string
	}{
		{single, "gpt-4o", "deepseek-v4-flash"},
		{single, "deepseek-v4-flash", "deepseek-v4-flash"},
		{single, "", ""},
		{multi, "a", "a"},
		{multi, "zzz", "zzz"},
		{empty, "x", "x"},
	}
	for _, c := range cases {
		if got := mapModel(c.p, c.model); got != c.want {
			t.Errorf("mapModel(%v,%q)=%q want %q", c.p.Models, c.model, got, c.want)
		}
	}
}
