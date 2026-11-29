package api

import (
	"net/http"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 安全响应头与「不泄露密钥」的契约（对应需求 49~50）。
//
// 这两条原本只在文档里写着「有测试覆盖」，但 `verify-matrix` 反向核对时发现
// 引用的函数名不存在——文档说了、代码没写。这里把它补成真测试：
// 安全头一旦丢失，页面就可能被 iframe 嵌套或被嗅探成 HTML（同源 XSS 面）。
func TestSecurityHeaders(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok"))
	})
	h := SecurityHeaders(next)

	req, _ := http.NewRequest("GET", "/", nil)
	rec := &headerRecorder{header: http.Header{}}
	h.ServeHTTP(rec, req)

	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "SAMEORIGIN",
		"Referrer-Policy":        "no-referrer",
	}
	for k, v := range want {
		if got := rec.header.Get(k); got != v {
			t.Errorf("%s=%q，期望 %q", k, got, v)
		}
	}
	// 页面（非 API）必须有 CSP；API 不加 CSP（否则 JSON 响应也带一堆无用头）
	csp := rec.header.Get("Content-Security-Policy")
	if csp == "" {
		t.Error("页面响应缺少 CSP")
	}
	for _, need := range []string{"default-src 'self'", "frame-ancestors 'self'"} {
		if !strings.Contains(csp, need) {
			t.Errorf("CSP 缺少 %q：%s", need, csp)
		}
	}

	// API 路径不应该带 CSP
	req2, _ := http.NewRequest("GET", "/api/health", nil)
	rec2 := &headerRecorder{header: http.Header{}}
	h.ServeHTTP(rec2, req2)
	if rec2.header.Get("Content-Security-Policy") != "" {
		t.Error("API 响应不应加 CSP（会干扰脚本客户端）")
	}
}

// 提供方 / 配置接口不得回传明文 API Key（只给 hasKey 或脱敏值）。
func TestAgentSettingsNoKeyLeak(t *testing.T) {
	const secret = "sk-SECRET-MUST-NOT-LEAK-9f2c"
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.Providers = append(c.Gateway.Providers, config.Provider{
			ID: "leak-test", Name: "Leak Test", BaseURL: "https://example.invalid/v1",
			APIKey: secret, Models: []string{"m1"}, Enabled: true, Protocol: "openai",
		})
	})
	mux := newMux(srv)

	rec := doReq(mux, "GET", "/api/providers", nil)
	if rec.Code != 200 {
		t.Fatalf("providers status=%d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Error("/api/providers 回传了明文 API Key")
	}
	rec = doReq(mux, "GET", "/api/config", nil)
	if rec.Code == 200 && strings.Contains(rec.Body.String(), secret) {
		t.Error("/api/config 回传了明文 API Key")
	}
	rec = doReq(mux, "GET", "/api/agent/settings", nil)
	if rec.Code == 200 && strings.Contains(rec.Body.String(), secret) {
		t.Error("/api/agent/settings 回传了明文 API Key")
	}
}

// headerRecorder 是最小 ResponseWriter：只需要收集头与状态码。
type headerRecorder struct {
	header http.Header
	code   int
	body   []byte
}

func (r *headerRecorder) Header() http.Header { return r.header }
func (r *headerRecorder) Write(b []byte) (int, error) {
	r.body = append(r.body, b...)
	return len(b), nil
}
func (r *headerRecorder) WriteHeader(code int) { r.code = code }