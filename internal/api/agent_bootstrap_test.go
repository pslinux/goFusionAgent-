package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"fusionagent/internal/config"
)

// TestBootstrapHandsOutGatewayNotUpstream 锁定 /api/agent/bootstrap 的契约：
//
// CLI（fusionagent agent）拿到的 baseUrl 必须是**本面板网关**，绝不能是上游地址。
//
// 真实故障：bootstrap 早期回填 p.BaseURL（上游）却把 apiKey 换成网关令牌，
// 于是 CLI 拿网关令牌直连上游 → 上游 401 {"error":"Unauthorized"}，
// 同时面板内对话（走本地网关 + 上游真 Key）完全正常。
// 现象上极像「Key 失效」，实则是把两种鉴权域混在了一起。
func TestBootstrapHandsOutGatewayNotUpstream(t *testing.T) {
	const upstream = "https://upstream.example.com/some/deep/path/v1"
	const local = "http://127.0.0.1:8890"
	const token = "fusion-local-test"

	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.LocalURL = local
		c.Gateway.Token = token
		c.Gateway.Providers = []config.Provider{{
			ID: "only", Name: "Only", Protocol: "openai",
			BaseURL: upstream, APIKey: "sk-upstream-secret",
			Models: []string{"m-one"}, Enabled: true,
		}}
	})

	rec := httptest.NewRecorder()
	srv.handleAgentBootstrap(rec, httptest.NewRequest(http.MethodGet, "/api/agent/bootstrap?token="+token, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}

	var out struct {
		Default   string `json:"default"`
		BaseURL   string `json:"baseUrl"`
		Providers []struct {
			ID       string `json:"id"`
			BaseURL  string `json:"baseUrl"`
			APIKey   string `json:"apiKey"`
			Upstream string `json:"upstream"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v body=%s", err, rec.Body.String())
	}
	if len(out.Providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(out.Providers))
	}
	p := out.Providers[0]

	if p.BaseURL != local {
		t.Fatalf("baseUrl = %q, 必须是面板网关 %q 而不是上游 %q", p.BaseURL, local, upstream)
	}
	if p.BaseURL == upstream {
		t.Fatalf("baseUrl 指向了上游：CLI 会拿网关令牌直连上游并得到 401")
	}
	// 不带 /v1 后缀：客户端（agentcore.joinPath）自己补，
	// 写成 .../v1 会让 gemini 拼出 /v1/v1beta/models/...
	if len(p.BaseURL) >= 3 && p.BaseURL[len(p.BaseURL)-3:] == "/v1" {
		t.Fatalf("baseUrl 不应以 /v1 结尾（会与 /v1beta 拼重）: %q", p.BaseURL)
	}
	if p.APIKey != token {
		t.Fatalf("apiKey = %q, 应为网关令牌（上游真 Key 不能出面板）", p.APIKey)
	}
	if p.APIKey == "sk-upstream-secret" {
		t.Fatal("上游真 Key 泄露到了 CLI 配置")
	}
	// 上游地址仍应可见，便于排查「到底连的谁」
	if p.Upstream != upstream {
		t.Fatalf("upstream = %q, want %q", p.Upstream, upstream)
	}
	if out.BaseURL != local {
		t.Fatalf("顶层 baseUrl = %q, want %q", out.BaseURL, local)
	}
	if out.Default != "m-one" {
		t.Fatalf("default = %q, want 模型名 m-one", out.Default)
	}
}

// TestBootstrapRejectsWrongToken 令牌不对时必须 401，否则等于把模型路由公开。
func TestBootstrapRejectsWrongToken(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.Token = "right-token"
		c.Gateway.Providers[0].Enabled = true
	})
	rec := httptest.NewRecorder()
	srv.handleAgentBootstrap(rec, httptest.NewRequest(http.MethodGet, "/api/agent/bootstrap?token=wrong", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
