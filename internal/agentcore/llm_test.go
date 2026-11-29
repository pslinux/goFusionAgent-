package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSSE 起一个假的 OpenAI 兼容上游，按脚本回放。
func fakeOpenAI(t *testing.T, script func(w http.ResponseWriter, body map[string]any, n int)) (*httptest.Server, *int) {
	t.Helper()
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		script(w, body, count)
	}))
	t.Cleanup(srv.Close)
	return srv, &count
}

func sseText(w http.ResponseWriter, text string) {
	chunk := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text}}}}
	b, _ := json.Marshal(chunk)
	fmt.Fprintf(w, "data: %s\n\n", b)
}

func sseToolCall(w http.ResponseWriter, id, name, args string) {
	chunk := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
		"tool_calls": []any{map[string]any{
			"index": 0, "id": id, "type": "function",
			"function": map[string]any{"name": name, "arguments": args},
		}},
	}}}}
	b, _ := json.Marshal(chunk)
	fmt.Fprintf(w, "data: %s\n\n", b)
}

func settingsFor(t *testing.T, baseURL string) *Settings {
	t.Helper()
	s := DefaultSettings()
	s.Providers = []Provider{{ID: "fake", Name: "Fake", Protocol: "openai", BaseURL: baseURL, APIKey: "sk-test", Models: []string{"test-model"}}}
	s.Model = "test-model"
	s.MaxTurns = 6
	return s
}

// TestOpenAIStreamTextAndTools 验证流式文本 + 工具调用聚合 + 多轮工具循环。
func TestOpenAIStreamTextAndTools(t *testing.T) {
	srv, count := fakeOpenAI(t, func(w http.ResponseWriter, body map[string]any, n int) {
		if n == 1 {
			sseText(w, "我先看看目录。")
			sseToolCall(w, "call_1", "list_dir", `{"path":"."}`)
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		// 第二轮：带 tool 结果，应能看到工具结果后再回答
		sseText(w, "看完了，共 2 项。")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644)

	settings := settingsFor(t, srv.URL)
	rt := NewRuntime(settings, dir, AutoApprover{AllowAll: false})
	defer rt.Close()
	sess := NewSession(dir, "test-model", ModeDefault)
	ag := NewAgent(sess, rt)

	var text strings.Builder
	ag.Emit = func(e Event) {
		if e.Type == "text" {
			text.WriteString(e.Text)
		}
	}
	if err := ag.RunTurn(context.Background(), "看看这个目录", nil); err != nil {
		t.Fatalf("RunTurn 失败: %v", err)
	}
	if *count != 2 {
		t.Fatalf("期望 2 次上游请求，实际 %d", *count)
	}
	if !strings.Contains(text.String(), "共 2 项") {
		t.Fatalf("最终回答缺失: %q", text.String())
	}
	// 上下文里应有 user / assistant / tool / assistant
	msgs := sess.Snapshot()
	if len(msgs) != 4 {
		t.Fatalf("期望 4 条消息，实际 %d：%+v", len(msgs), msgs)
	}
	if msgs[2].Role != "tool" || !strings.Contains(msgs[2].Content, "a.txt") {
		t.Fatalf("工具结果不对: %+v", msgs[2])
	}
}

// TestAnthropicStream 验证 Anthropic 协议解析（tool_use + text）。
func TestAnthropicStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-ant" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		write := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", "", b)
		}
		write(map[string]any{"type": "message_start", "message": map[string]any{"usage": map[string]any{"input_tokens": 12}}})
		write(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": "hi"}})
		write(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": " there"}})
		write(map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "tool_use", "id": "tu_1", "name": "read_file"}})
		write(map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{"path":"x.txt"}`}})
		write(map[string]any{"type": "message_delta", "usage": map[string]any{"output_tokens": 7}})
	}))
	defer srv.Close()

	s := DefaultSettings()
	s.Providers = []Provider{{ID: "a", Protocol: "anthropic", BaseURL: srv.URL, APIKey: "sk-ant", Models: []string{"claude-x"}}}
	s.Model = "claude-x"

	c := NewClient()
	msg, pt, ct, err := c.Complete(context.Background(), s, ChatRequest{Model: "claude-x", Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if msg.Content != "hi there" {
		t.Fatalf("文本聚合错误: %q", msg.Content)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "read_file" || !strings.Contains(msg.ToolCalls[0].Args, "x.txt") {
		t.Fatalf("工具调用解析错误: %+v", msg.ToolCalls)
	}
	if pt != 12 || ct != 7 {
		t.Fatalf("用量解析错误: %d/%d", pt, ct)
	}
}

// TestGeminiStream 验证 Gemini 原生协议（含 thought 与 functionCall）。
func TestGeminiStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "gk" {
			w.WriteHeader(401)
			return
		}
		if !strings.Contains(r.URL.Path, ":streamGenerateContent") {
			t.Errorf("路径不对: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := map[string]any{
			"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{
				map[string]any{"text": "思考中", "thought": true},
				map[string]any{"text": "结果"},
				map[string]any{"functionCall": map[string]any{"name": "grep", "args": map[string]any{"pattern": "x"}}},
			}}}},
			"usageMetadata": map[string]any{"promptTokenCount": 5, "candidatesTokenCount": 3},
		}
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", b)
	}))
	defer srv.Close()

	s := DefaultSettings()
	s.Providers = []Provider{{ID: "g", Protocol: "gemini", BaseURL: srv.URL, APIKey: "gk", Models: []string{"gemini-x"}}}
	s.Model = "gemini-x"

	msg, pt, ct, err := NewClient().Complete(context.Background(), s, ChatRequest{Model: "gemini-x", Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if msg.Content != "结果" || msg.Thinking != "思考中" {
		t.Fatalf("文本/思考解析错误: content=%q thinking=%q", msg.Content, msg.Thinking)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "grep" {
		t.Fatalf("工具调用解析错误: %+v", msg.ToolCalls)
	}
	if pt != 5 || ct != 3 {
		t.Fatalf("用量错误: %d/%d", pt, ct)
	}
}

// TestRetryOn429 验证限流重试（agy 也做这件事）。
func TestRetryOn429(t *testing.T) {
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if count < 3 {
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sseText(w, "ok")
	}))
	defer srv.Close()

	s := DefaultSettings()
	s.Providers = []Provider{{ID: "f", Protocol: "openai", BaseURL: srv.URL, APIKey: "sk-test", Models: []string{"m"}}}
	s.Model = "m"
	var retries int
	msg, _, _, err := NewClient().Complete(context.Background(), s,
		ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "hi"}}},
		func(e Event) {
			if e.Type == "retry" {
				retries++
			}
		})
	if err != nil {
		t.Fatalf("应该重试成功，实际报错: %v", err)
	}
	if msg.Content != "ok" || retries != 2 {
		t.Fatalf("重试行为不对：content=%q retries=%d", msg.Content, retries)
	}
}

// TestModelMappingAndSingleModelUpstream 验证单模型上游自动改写模型名。
func TestModelMappingAndSingleModelUpstream(t *testing.T) {
	var seen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen, _ = body["model"].(string)
		w.Header().Set("Content-Type", "text/event-stream")
		sseText(w, "ok")
	}))
	defer srv.Close()

	s := DefaultSettings()
	s.Providers = []Provider{{ID: "up", Protocol: "openai", BaseURL: srv.URL, APIKey: "k",
		Models: []string{"only-model"}, ModelMap: map[string]string{"alias": "mapped-model"}}}
	s.Model = "up/alias"

	if _, _, _, err := NewClient().Complete(context.Background(), s, ChatRequest{Model: "up/alias", Messages: []Message{{Role: "user", Content: "x"}}}, nil); err != nil {
		t.Fatalf("失败: %v", err)
	}
	if seen != "mapped-model" {
		t.Fatalf("modelMap 未生效，上游收到 %q", seen)
	}

	// 换一个未映射的名字，应回落到唯一模型
	if _, _, _, err := NewClient().Complete(context.Background(), s, ChatRequest{Model: "up/other", Messages: []Message{{Role: "user", Content: "x"}}}, nil); err != nil {
		t.Fatalf("失败: %v", err)
	}
	if seen != "only-model" {
		t.Fatalf("单模型上游未改写，上游收到 %q", seen)
	}
}

// TestResolveModelProviderPrefix 验证 provider/model 前缀解析。
func TestResolveModelProviderPrefix(t *testing.T) {
	s := DefaultSettings()
	s.Providers = []Provider{
		{ID: "p1", Models: []string{"m1"}},
		{ID: "p2", Models: []string{"m2"}},
	}
	p, m, ok := s.ResolveModel("p2/m2")
	if !ok || p.ID != "p2" || m != "m2" {
		t.Fatalf("前缀解析错误: %s %s %v", p.ID, m, ok)
	}
	names := s.ModelList()
	if len(names) != 2 || names[0] != "p1/m1" {
		t.Fatalf("模型列表错误: %v", names)
	}
}

var _ = time.Second
