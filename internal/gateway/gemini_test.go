package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// Gemini CLI 只走 /v1beta/models/{model}:generateContent，
// 网关必须把它翻译成 OpenAI chat 并把结果翻译回 Gemini 结构。
func TestGeminiBridgeGenerateContent(t *testing.T) {
	var gotPath, gotModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		var payload struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		gotModel = payload.Model
		if len(payload.Messages) != 2 || payload.Messages[0].Role != "system" {
			t.Errorf("system prompt not translated: %+v", payload.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"1341"},"finish_reason":"stop"}],"usage":{"prompt_tokens":18,"completion_tokens":3}}`))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "qhbig", BaseURL: upstream.URL + "/v1", APIKey: "k",
			Models: []string{"deepseek-v4-flash"}, Enabled: true, Protocol: "both", AuthStyle: "bearer",
		}}
		c.Gateway.Default = "qhbig"
	})

	body := `{"systemInstruction":{"parts":[{"text":"be terse"}]},"contents":[{"role":"user","parts":[{"text":"913+428?"}]}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:generateContent", strings.NewReader(body))
	req.Header.Set("x-goog-api-key", "") // 空令牌时网关不校验
	g.HandleGemini(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("upstream path = %s", gotPath)
	}
	if gotModel != "deepseek-v4-flash" {
		t.Fatalf("model not mapped: %s", gotModel)
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Candidates) != 1 || out.Candidates[0].Content.Parts[0].Text != "1341" {
		t.Fatalf("unexpected gemini response: %s", rec.Body.String())
	}
	if out.Candidates[0].FinishReason != "STOP" {
		t.Fatalf("finishReason = %s", out.Candidates[0].FinishReason)
	}
}

// Gemini CLI 用 :streamGenerateContent，网关必须回 SSE
func TestGeminiBridgeStream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1341\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "p", BaseURL: upstream.URL + "/v1", APIKey: "k",
			Models: []string{"m"}, Enabled: true, Protocol: "openai",
		}}
		c.Gateway.Default = "p"
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/m:streamGenerateContent",
		strings.NewReader(`{"contents":[{"parts":[{"text":"hi"}]}]}`))
	g.HandleGemini(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type = %s", ct)
	}
	if !strings.Contains(rec.Body.String(), "data: ") || !strings.Contains(rec.Body.String(), "1341") {
		t.Fatalf("unexpected SSE body: %s", rec.Body.String())
	}
}

func TestGeminiModelOf(t *testing.T) {
	cases := map[string]string{
		"/v1beta/models/gemini-2.5-pro:generateContent":      "gemini-2.5-pro",
		"/v1/models/deepseek-v4-flash:streamGenerateContent": "deepseek-v4-flash",
		"/v1beta/models": "",
		"/v1beta/other":  "",
	}
	for path, want := range cases {
		if got := geminiModelOf(path); got != want {
			t.Errorf("geminiModelOf(%q)=%q want %q", path, got, want)
		}
	}
}

func TestGeminiModelsListsProviderModels(t *testing.T) {
	g := newTestGateway(func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "p", BaseURL: "https://x", Models: []string{"m1", "m2"}, Enabled: true, Protocol: "openai",
		}}
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1beta/models", nil)
	g.HandleGemini(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "models/m1") || !strings.Contains(rec.Body.String(), "models/m2") {
		t.Fatalf("body=%s", rec.Body.String())
	}
}

func TestAuthorizedAcceptsGoogleAPIKey(t *testing.T) {
	g := newTestGateway(func(c *config.Config) { c.Gateway.Token = "tok" })
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/x:generateContent", nil)
	req.Header.Set("x-goog-api-key", "tok")
	if !g.authorized(req) {
		t.Fatal("x-goog-api-key should be accepted")
	}
	req2 := httptest.NewRequest(http.MethodPost, "/v1beta/models/x:generateContent?key=tok", nil)
	if !g.authorized(req2) {
		t.Fatal("?key= should be accepted")
	}
}

func TestPrefixedProxyPath(t *testing.T) {
	// /anthropic/v1/messages 与 /openai/v1/chat/completions 由 api 层去前缀后交给网关；
	// 这里只验证网关对标准路径的解析未受影响
	g := newTestGateway(nil)
	if _, _, err := g.Resolve("gpt-4o", "", "openai"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
}
