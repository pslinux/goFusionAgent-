package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestOpenAIStreamRequestsUsage 锁定一个真实踩到的坑：
// OpenAI 兼容的流式响应**默认不带** token 用量，必须显式发送
// stream_options.include_usage，否则面板上永远是「0 in / 0 out」。
//
// 这既验证「请求体包含该字段」，也验证「返回的 usage 被解析进统计」。
func TestOpenAIStreamRequestsUsage(t *testing.T) {
	var sawStreamOptions bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if so, ok := body["stream_options"].(map[string]any); ok {
			if inc, ok := so["include_usage"].(bool); ok && inc {
				sawStreamOptions = true
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		// 文本
		b1, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "hi"}}}})
		fmt.Fprintf(w, "data: %s\n\n", b1)
		// 用量（真实上游在 include_usage 时才会给这样的末帧）
		b2, _ := json.Marshal(map[string]any{
			"choices": []any{},
			"usage":   map[string]any{"prompt_tokens": 17, "completion_tokens": 5, "total_tokens": 22},
		})
		fmt.Fprintf(w, "data: %s\n\n", b2)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	s := DefaultSettings()
	s.Providers = []Provider{{ID: "p", Protocol: "openai", BaseURL: srv.URL, APIKey: "k", Models: []string{"m"}}}
	s.Model = "m"

	msg, pt, ct, err := NewClient().Complete(context.Background(), s,
		ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if !sawStreamOptions {
		t.Fatalf("请求体缺少 stream_options.include_usage（会导致用量恒为 0）")
	}
	if msg.Content != "hi" {
		t.Fatalf("文本解析错误: %q", msg.Content)
	}
	if pt != 17 || ct != 5 {
		t.Fatalf("用量解析错误: %d/%d（期望 17/5）", pt, ct)
	}
}

// TestAnthropicDoesNotSendStreamOptions 锁定「不能给 Anthropic 发 OpenAI 的字段」。
// 早期一次批量替换把 stream_options 同时塞进了 Anthropic 分支，严格上游会直接 400。
func TestAnthropicDoesNotSendStreamOptions(t *testing.T) {
	var leaked bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, ok := body["stream_options"]; ok {
			leaked = true
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"unexpected field stream_options"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		write := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: x\ndata: %s\n\n", b)
		}
		write(map[string]any{"type": "message_start", "message": map[string]any{"usage": map[string]any{"input_tokens": 3}}})
		write(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": "ok"}})
		write(map[string]any{"type": "message_delta", "usage": map[string]any{"output_tokens": 2}})
	}))
	defer srv.Close()

	s := DefaultSettings()
	s.Providers = []Provider{{ID: "a", Protocol: "anthropic", BaseURL: srv.URL, APIKey: "k", Models: []string{"m"}}}
	s.Model = "m"

	msg, pt, ct, err := NewClient().Complete(context.Background(), s,
		ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if leaked {
		t.Fatalf("Anthropic 请求体不应包含 stream_options（严格上游会 400）")
	}
	if msg.Content != "ok" || pt != 3 || ct != 2 {
		t.Fatalf("解析错误: content=%q pt=%d ct=%d", msg.Content, pt, ct)
	}
}