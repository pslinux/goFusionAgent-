package agentcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ---------- 消息与工具协议 ----------

// ToolCall 是一次模型发起的工具调用。
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args"` // JSON 字符串
}

// Message 是上下文中的一条消息（与三家协议都能无损互转）。
type Message struct {
	Role string `json:"role"` // system | user | assistant | tool
	// Content 是可见文本
	Content string `json:"content,omitempty"`
	// Thinking 是模型的思考内容（不回传给模型，仅存档/展示）
	Thinking  string     `json:"thinking,omitempty"`
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`
	// ToolCallID 与 Name 仅 role=tool 时有效
	ToolCallID string `json:"toolCallId,omitempty"`
	Name       string `json:"name,omitempty"`
	// Images 是用户粘贴的图片（base64 data URL 或 http URL）
	Images []string `json:"images,omitempty"`
	// At 生成时间（展示与压缩用）
	At string `json:"at,omitempty"`
	// Compressed 标记该条已被压缩摘要替代
	Compressed bool `json:"compressed,omitempty"`
}

// ToolDef 是暴露给模型的工具定义（OpenAI JSON Schema 形态）。
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ChatRequest 一次模型请求。
type ChatRequest struct {
	Model          string
	Messages       []Message
	System         string
	Tools          []ToolDef
	MaxTokens      int
	Temperature    float64
	ThinkingBudget int
	Stream         bool
}

// Event 是流式事件（面板网页与终端都消费它）。
type Event struct {
	Type string    `json:"type"` // text | thinking | tool | tool_result | steps | usage | done | error | retry
	Text string    `json:"text,omitempty"`
	Tool *ToolCall `json:"tool,omitempty"`
	// Steps 是步骤清单快照（Type=steps 时带；面板据此画 N/M 与清单）
	Steps *StepView `json:"steps,omitempty"`
	// Usage
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	// Done
	FinishReason string `json:"finishReason,omitempty"`
	// Error / Retry
	Message string `json:"message,omitempty"`
	Attempt int    `json:"attempt,omitempty"`
}

// Emitter 接收流式事件；实现必须并发安全（子代理会并行上报）。
type Emitter func(Event)

// Client 是三家协议的统一客户端。
type Client struct {
	http *http.Client
}

// NewClient 构造客户端。超时交给 context 控制（长回答不能被整体超时截断）。
func NewClient() *Client {
	return &Client{http: &http.Client{
		Timeout: 0,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   20 * time.Second,
			ResponseHeaderTimeout: 600 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
	}}
}

// maxModelSilence：模型连续无输出多久视为卡死（吸收 agy：10 分钟阈值）。
const maxModelSilence = 10 * time.Minute

// Complete 发一次请求，流式回调事件，返回聚合后的助手消息与用量。
//
// 重试策略（吸收 agy 的限流重试，v4.0.0 对齐 1.5.10 的 4 分钟上限）：
//
//	429 / 408 / 5xx / 网络错误最多重试 3 次；
//	退避 1s / 2s / 4s，但**尊重上游给的等待时间**（Retry-After 或
//	「请等待 N 秒」的文案），最多等到 4 分钟 —— agy 1.5.10 之前遇到
//	30 秒以上的限流会直接结束本轮，用户看到的是「聊到一半断了」；
//	现在等到对方要求的时间再重试，配额类错误（spend cap / 余额 / 周额度）
//	则立刻停止，因为等下去永远不会成功。
func (c *Client) Complete(ctx context.Context, s *Settings, req ChatRequest, emit Emitter) (Message, int, int, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	provider, model, ok := s.ResolveModel(req.Model)
	if !ok {
		return Message{}, 0, 0, fmt.Errorf("没有可用的模型提供方：请在「模型网关」或 ~/.fusion/settings.json 配置 providers")
	}
	req.Model = model
	if req.MaxTokens == 0 {
		req.MaxTokens = provider.MaxTokens
	}

	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		if attempt > 1 {
			wait := retryDelay(lastErr, attempt)
			emit(Event{Type: "retry", Attempt: attempt, Message: retryMessage(lastErr, wait)})
			select {
			case <-ctx.Done():
				return Message{}, 0, 0, ctx.Err()
			case <-time.After(wait):
			}
		}
		msg, pt, ct, err := c.once(ctx, provider, req, emit)
		if err == nil {
			return msg, pt, ct, nil
		}
		lastErr = err
		if !retryable(err) {
			return Message{}, 0, 0, err
		}
	}
	return Message{}, 0, 0, lastErr
}

const (
	// maxRetries 是单次模型请求的最大尝试次数（含首次）。
	maxRetries = 3
	// maxRetryWait 是单次退避的上限：agy 1.5.10 用的是 4 分钟，
	// 超过这个时长的限流再等下去，用户只会以为卡死了。
	maxRetryWait = 4 * time.Minute
)

// retryDelay 计算下一次重试前要等多久。
//
// 优先用上游明确给出的时间（Retry-After 头，或正文里的 "try again in 37s"），
// 因为那是服务端的真实配额窗口；拿不到才退回指数退避。
func retryDelay(err error, attempt int) time.Duration {
	if se, ok := err.(*httpStatusError); ok && se.RetryAfter > 0 {
		if se.RetryAfter > maxRetryWait {
			return maxRetryWait
		}
		return se.RetryAfter
	}
	backoff := time.Duration(1<<uint(attempt-2)) * time.Second
	if backoff > maxRetryWait {
		backoff = maxRetryWait
	}
	return backoff
}

// retryMessage 生成给人看的重试说明（带上「还要等多久」，否则界面像卡住）。
func retryMessage(err error, wait time.Duration) string {
	base := err.Error()
	if wait >= time.Second {
		return fmt.Sprintf("%s（等待 %s 后重试）", base, wait.Round(time.Second))
	}
	return base
}

// isQuotaExhausted 识别「等多久都没用」的配额类错误。
//
// 为什么要单独判：agy 1.5.10 把「每分钟限流」和「花超预算/余额不足/周额度用完」
// 分成两类 —— 前者等一等能过，后者必须立刻让用户去处理。把它们混在重试里，
// 用户会看着它在 3 次退避后报一个含糊的网络错误。
func isQuotaExhausted(err error) bool {
	se, ok := err.(*httpStatusError)
	if !ok {
		return false
	}
	body := strings.ToLower(se.Body)
	for _, k := range []string{
		"spend cap", "spending cap", "prepaid", "insufficient", "balance",
		"quota exceeded", "quota_exceeded", "billing", "exceeded your current quota",
	} {
		if strings.Contains(body, k) {
			return true
		}
	}
	return se.Status == 402
}

type httpStatusError struct {
	Status int
	Body   string
	// RetryAfter 是上游明确要求的等待时长（Retry-After 头或正文里的秒数）。
	// 0 表示没有给出，调用方退回指数退避。
	RetryAfter time.Duration
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("上游 %d：%s", e.Status, oneLine(e.Body, 400))
}

// newHTTPStatusError 从响应里构造错误，并尽量解析出「等多久再试」。
//
// 两种来源都认：
//   - 标准 Retry-After 头（秒数，或 HTTP 日期）
//   - 正文里的 "try again in 37s" / "retry after 12 seconds"（各家文案不一）
func newHTTPStatusError(resp *http.Response, body string) *httpStatusError {
	se := &httpStatusError{Status: resp.StatusCode, Body: body}
	if resp != nil {
		if v := strings.TrimSpace(resp.Header.Get("Retry-After")); v != "" {
			if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
				se.RetryAfter = time.Duration(secs) * time.Second
			} else if t, err := http.ParseTime(v); err == nil {
				if d := time.Until(t); d > 0 {
					se.RetryAfter = d
				}
			}
		}
	}
	if se.RetryAfter == 0 {
		if d := parseRetryHint(body); d > 0 {
			se.RetryAfter = d
		}
	}
	return se
}

// parseRetryHint 从错误正文里捞出「还要等几秒」。
func parseRetryHint(body string) time.Duration {
	re := regexp.MustCompile(`(?i)(?:try again|retry|wait)\D{0,24}?(\d{1,4}(?:\.\d+)?)\s*(ms|s|sec|secs|second|seconds|m|min|mins|minute|minutes)\b`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "ms":
		return time.Duration(v) * time.Millisecond
	case "m", "min", "mins", "minute", "minutes":
		return time.Duration(v * float64(time.Minute))
	default:
		return time.Duration(v * float64(time.Second))
	}
}

func retryable(err error) bool {
	if isQuotaExhausted(err) {
		return false
	}
	if se, ok := err.(*httpStatusError); ok {
		if se.Status == 429 || se.Status == 408 || se.Status >= 500 {
			return true
		}
		return false
	}
	// 网络类错误（连接重置/超时）可重试
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection") || strings.Contains(s, "timeout") ||
		strings.Contains(s, "eof") || strings.Contains(s, "reset")
}

func (c *Client) once(ctx context.Context, p Provider, req ChatRequest, emit Emitter) (Message, int, int, error) {
	switch p.Protocol {
	case "anthropic":
		return c.anthropic(ctx, p, req, emit)
	case "gemini":
		return c.gemini(ctx, p, req, emit)
	default:
		return c.openai(ctx, p, req, emit)
	}
}

// ---------- OpenAI chat/completions ----------

type oaToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (c *Client) openai(ctx context.Context, p Provider, req ChatRequest, emit Emitter) (Message, int, int, error) {
	msgs := make([]map[string]any, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		if m.Role == "system" {
			continue
		}
		mm := map[string]any{"role": m.Role}
		switch m.Role {
		case "assistant":
			if m.Content != "" {
				mm["content"] = m.Content
			} else {
				mm["content"] = ""
			}
			if len(m.ToolCalls) > 0 {
				tcs := make([]map[string]any, 0, len(m.ToolCalls))
				for _, tc := range m.ToolCalls {
					tcs = append(tcs, map[string]any{
						"id": tc.ID, "type": "function",
						"function": map[string]any{"name": tc.Name, "arguments": tc.Args},
					})
				}
				mm["tool_calls"] = tcs
			}
		case "tool":
			mm["content"] = m.Content
			mm["tool_call_id"] = m.ToolCallID
			if m.Name != "" {
				mm["name"] = m.Name
			}
		default:
			if len(m.Images) > 0 {
				parts := []map[string]any{}
				if m.Content != "" {
					parts = append(parts, map[string]any{"type": "text", "text": m.Content})
				}
				for _, img := range m.Images {
					parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}})
				}
				mm["content"] = parts
			} else {
				mm["content"] = m.Content
			}
		}
		msgs = append(msgs, mm)
	}

	// 显式请求 usage：OpenAI 兼容的流式响应默认不带 token 用量，
	// 不写这个字段，界面上永远是「0 in / 0 out」（实测 vLLM / DeepSeek 都是这样）。
	// 不支持的实现通常会忽略未知字段；若上游严格校验，第一次请求就会 400，
	// 错误会原样冒到界面上，便于快速定位。
	body := map[string]any{
		"model":          req.Model,
		"messages":       msgs,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	if len(req.Tools) > 0 {
		defs := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			defs = append(defs, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name": t.Name, "description": t.Description, "parameters": params,
				},
			})
		}
		body["tools"] = defs
	}
	raw, _ := json.Marshal(body)

	url := joinPath(p.BaseURL, "/v1/chat/completions")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Message{}, 0, 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	applyAuth(httpReq, p)
	for k, v := range p.Headers {
		httpReq.Header.Set(k, v)
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return Message{}, 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<18))
		return Message{}, 0, 0, newHTTPStatusError(resp, string(b))
	}

	// 上游可能无视 stream 直接给整包 JSON
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "text/event-stream") && !strings.Contains(ct, "stream") {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		return parseOpenAINonStream(b, emit)
	}

	var out Message
	var pt, ctok int
	var finish string
	index := map[int]*ToolCall{}
	order := []int{}

	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string       `json:"content"`
					ReasoningContent string       `json:"reasoning_content"`
					Reasoning        string       `json:"reasoning"`
					ToolCalls        []oaToolCall `json:"tool_calls"`
				} `json:"delta"`
				Message struct {
					Content   string       `json:"content"`
					ToolCalls []oaToolCall `json:"tool_calls"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return Message{}, 0, 0, fmt.Errorf("模型报错：%s", chunk.Error.Message)
		}
		if chunk.Usage.PromptTokens > 0 {
			pt = chunk.Usage.PromptTokens
		}
		if chunk.Usage.CompletionTokens > 0 {
			ctok = chunk.Usage.CompletionTokens
		}
		for _, ch := range chunk.Choices {
			if t := ch.Delta.ReasoningContent; t != "" {
				out.Thinking += t
				emit(Event{Type: "thinking", Text: t})
			} else if t := ch.Delta.Reasoning; t != "" {
				out.Thinking += t
				emit(Event{Type: "thinking", Text: t})
			}
			if t := ch.Delta.Content; t != "" {
				out.Content += t
				emit(Event{Type: "text", Text: t})
			}
			if t := ch.Message.Content; t != "" {
				out.Content += t
				emit(Event{Type: "text", Text: t})
			}
			for _, tc := range append(ch.Delta.ToolCalls, ch.Message.ToolCalls...) {
				cur, ok := index[tc.Index]
				if !ok {
					cur = &ToolCall{}
					index[tc.Index] = cur
					order = append(order, tc.Index)
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				if tc.Function.Name != "" {
					cur.Name += tc.Function.Name
				}
				cur.Args += tc.Function.Arguments
			}
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
		}
	}
	if err := scan.Err(); err != nil {
		return Message{}, 0, 0, err
	}

	out.Role = "assistant"
	out.At = Now()
	for _, i := range order {
		tc := index[i]
		if tc == nil || tc.Name == "" {
			continue
		}
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call_%d_%d", time.Now().UnixNano(), i)
		}
		if strings.TrimSpace(tc.Args) == "" {
			tc.Args = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, *tc)
		emit(Event{Type: "tool", Tool: tc})
	}
	if strings.TrimSpace(out.Content) == "" && len(out.ToolCalls) == 0 {
		return Message{}, 0, 0, fmt.Errorf("模型没有返回任何内容（finish=%s）", finish)
	}
	emit(Event{Type: "usage", PromptTokens: pt, CompletionTokens: ctok})
	emit(Event{Type: "done", FinishReason: finish})
	return out, pt, ctok, nil
}

func parseOpenAINonStream(b []byte, emit Emitter) (Message, int, int, error) {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content          string       `json:"content"`
				ReasoningContent string       `json:"reasoning_content"`
				ToolCalls        []oaToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		return Message{}, 0, 0, fmt.Errorf("上游响应无法解析：%s", oneLine(string(b), 300))
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return Message{}, 0, 0, fmt.Errorf("模型报错：%s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return Message{}, 0, 0, fmt.Errorf("上游没有返回 choices：%s", oneLine(string(b), 300))
	}
	ch := parsed.Choices[0]
	out := Message{Role: "assistant", Content: ch.Message.Content, Thinking: ch.Message.ReasoningContent, At: Now()}
	if out.Thinking != "" {
		emit(Event{Type: "thinking", Text: out.Thinking})
	}
	if out.Content != "" {
		emit(Event{Type: "text", Text: out.Content})
	}
	for i, tc := range ch.Message.ToolCalls {
		call := ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: tc.Function.Arguments}
		if call.ID == "" {
			call.ID = fmt.Sprintf("call_%d_%d", time.Now().UnixNano(), i)
		}
		if strings.TrimSpace(call.Args) == "" {
			call.Args = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, call)
		emit(Event{Type: "tool", Tool: &call})
	}
	emit(Event{Type: "usage", PromptTokens: parsed.Usage.PromptTokens, CompletionTokens: parsed.Usage.CompletionTokens})
	emit(Event{Type: "done", FinishReason: ch.FinishReason})
	return out, parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, nil
}

// ---------- Anthropic messages ----------

func (c *Client) anthropic(ctx context.Context, p Provider, req ChatRequest, emit Emitter) (Message, int, int, error) {
	type aContent struct {
		Type string `json:"type"`
		Text string `json:"text,omitempty"`
		// tool_use
		ID    string          `json:"id,omitempty"`
		Name  string          `json:"name,omitempty"`
		Input json.RawMessage `json:"input,omitempty"`
		// tool_result
		ToolUseID string `json:"tool_use_id,omitempty"`
		Content   string `json:"content,omitempty"`
	}
	msgs := []map[string]any{}
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			continue
		case "tool":
			msgs = append(msgs, map[string]any{
				"role": "user",
				"content": []aContent{{
					Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Content,
				}},
			})
		case "assistant":
			parts := []aContent{}
			if m.Content != "" {
				parts = append(parts, aContent{Type: "text", Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := json.RawMessage(tc.Args)
				if len(input) == 0 || !json.Valid(input) {
					input = json.RawMessage("{}")
				}
				parts = append(parts, aContent{Type: "tool_use", ID: tc.ID, Name: tc.Name, Input: input})
			}
			if len(parts) == 0 {
				continue
			}
			msgs = append(msgs, map[string]any{"role": "assistant", "content": parts})
		default:
			if len(m.Images) > 0 {
				parts := []map[string]any{}
				if m.Content != "" {
					parts = append(parts, map[string]any{"type": "text", "text": m.Content})
				}
				for _, img := range m.Images {
					if mediaType, data, ok := parseDataURL(img); ok {
						parts = append(parts, map[string]any{
							"type":   "image",
							"source": map[string]any{"type": "base64", "media_type": mediaType, "data": data},
						})
					} else {
						parts = append(parts, map[string]any{"type": "image", "source": map[string]any{"type": "url", "url": img}})
					}
				}
				msgs = append(msgs, map[string]any{"role": "user", "content": parts})
			} else {
				msgs = append(msgs, map[string]any{"role": "user", "content": m.Content})
			}
		}
	}

	// Anthropic 的 messages 流式响应本身就带 usage（message_start / message_delta），
	// 没有 OpenAI 的 stream_options 概念，因此这里只发基础字段。
	body := map[string]any{"model": req.Model, "messages": msgs, "stream": true}
	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = 8192
	}
	body["max_tokens"] = maxTok
	if req.System != "" {
		body["system"] = req.System
	}
	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	if len(req.Tools) > 0 {
		defs := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			defs = append(defs, map[string]any{"name": t.Name, "description": t.Description, "input_schema": params})
		}
		body["tools"] = defs
	}
	if req.ThinkingBudget > 0 {
		body["thinking"] = map[string]any{"type": "enabled", "budget_tokens": req.ThinkingBudget}
		// Anthropic 要求 thinking 时 temperature 必须为 1
		body["temperature"] = 1
	}
	raw, _ := json.Marshal(body)

	url := joinPath(p.BaseURL, "/v1/messages")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Message{}, 0, 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	applyAuth(httpReq, p)
	for k, v := range p.Headers {
		httpReq.Header.Set(k, v)
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return Message{}, 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<18))
		return Message{}, 0, 0, newHTTPStatusError(resp, string(b))
	}

	var out Message
	var pt, ct int
	blocks := map[int]*struct {
		kind string
		id   string
		name string
		args strings.Builder
		text strings.Builder
		hink strings.Builder
	}{}
	order := []int{}

	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		var ev struct {
			Type  string `json:"type"`
			Index int    `json:"index"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
			ContentBlock struct {
				Type     string          `json:"type"`
				ID       string          `json:"id"`
				Name     string          `json:"name"`
				Text     string          `json:"text"`
				Thinking string          `json:"thinking"`
				Input    json.RawMessage `json:"input"`
			} `json:"content_block"`
			Usage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Message struct {
				Usage struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			DeltaStop string `json:"stop_reason"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "error":
			return Message{}, 0, 0, fmt.Errorf("模型报错：%s", ev.Error.Message)
		case "message_start":
			pt = ev.Message.Usage.InputTokens
		case "content_block_start":
			b := &struct {
				kind string
				id   string
				name string
				args strings.Builder
				text strings.Builder
				hink strings.Builder
			}{kind: ev.ContentBlock.Type, id: ev.ContentBlock.ID, name: ev.ContentBlock.Name}
			blocks[ev.Index] = b
			order = append(order, ev.Index)
			if ev.ContentBlock.Text != "" {
				b.text.WriteString(ev.ContentBlock.Text)
				out.Content += ev.ContentBlock.Text
				emit(Event{Type: "text", Text: ev.ContentBlock.Text})
			}
			if ev.ContentBlock.Thinking != "" {
				b.hink.WriteString(ev.ContentBlock.Thinking)
				out.Thinking += ev.ContentBlock.Thinking
				emit(Event{Type: "thinking", Text: ev.ContentBlock.Thinking})
			}
		case "content_block_delta":
			b := blocks[ev.Index]
			if b == nil {
				continue
			}
			switch ev.Delta.Type {
			case "text_delta":
				out.Content += ev.Delta.Text
				emit(Event{Type: "text", Text: ev.Delta.Text})
			case "thinking_delta":
				out.Thinking += ev.Delta.Thinking
				emit(Event{Type: "thinking", Text: ev.Delta.Thinking})
			case "input_json_delta":
				b.args.WriteString(ev.Delta.PartialJSON)
			}
		case "message_delta":
			if ev.Usage.OutputTokens > 0 {
				ct = ev.Usage.OutputTokens
			}
		}
	}
	if err := scan.Err(); err != nil {
		return Message{}, 0, 0, err
	}

	out.Role = "assistant"
	out.At = Now()
	for _, i := range order {
		b := blocks[i]
		if b == nil || b.kind != "tool_use" {
			continue
		}
		args := b.args.String()
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		tc := ToolCall{ID: b.id, Name: b.name, Args: args}
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("toolu_%d_%d", time.Now().UnixNano(), i)
		}
		out.ToolCalls = append(out.ToolCalls, tc)
		emit(Event{Type: "tool", Tool: &tc})
	}
	if strings.TrimSpace(out.Content) == "" && len(out.ToolCalls) == 0 {
		return Message{}, 0, 0, fmt.Errorf("模型没有返回任何内容")
	}
	emit(Event{Type: "usage", PromptTokens: pt, CompletionTokens: ct})
	emit(Event{Type: "done"})
	return out, pt, ct, nil
}

// ---------- Gemini 原生 ----------

func (c *Client) gemini(ctx context.Context, p Provider, req ChatRequest, emit Emitter) (Message, int, int, error) {
	type gPart struct {
		Text string `json:"text,omitempty"`
		// functionCall
		FunctionCall *struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"functionCall,omitempty"`
		// functionResponse
		FunctionResponse *struct {
			Name     string `json:"name"`
			Response any    `json:"response"`
		} `json:"functionResponse,omitempty"`
		InlineData *struct {
			MimeType string `json:"mimeType"`
			Data     string `json:"data"`
		} `json:"inlineData,omitempty"`
	}
	type gContent struct {
		Role  string  `json:"role,omitempty"`
		Parts []gPart `json:"parts"`
	}

	contents := []gContent{}
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			continue
		case "tool":
			contents = append(contents, gContent{Role: "user", Parts: []gPart{{
				FunctionResponse: &struct {
					Name     string `json:"name"`
					Response any    `json:"response"`
				}{Name: m.Name, Response: map[string]any{"result": m.Content}},
			}}})
		case "assistant":
			parts := []gPart{}
			if m.Content != "" {
				parts = append(parts, gPart{Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				var args json.RawMessage = json.RawMessage(tc.Args)
				if !json.Valid(args) {
					args = json.RawMessage("{}")
				}
				parts = append(parts, gPart{FunctionCall: &struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				}{Name: tc.Name, Args: args}})
			}
			if len(parts) > 0 {
				contents = append(contents, gContent{Role: "model", Parts: parts})
			}
		default:
			parts := []gPart{}
			if m.Content != "" {
				parts = append(parts, gPart{Text: m.Content})
			}
			for _, img := range m.Images {
				if mt, data, ok := parseDataURL(img); ok {
					parts = append(parts, gPart{InlineData: &struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					}{MimeType: mt, Data: data}})
				}
			}
			if len(parts) == 0 {
				parts = append(parts, gPart{Text: ""})
			}
			contents = append(contents, gContent{Role: "user", Parts: parts})
		}
	}

	gen := map[string]any{}
	if req.MaxTokens > 0 {
		gen["maxOutputTokens"] = req.MaxTokens
	}
	if req.Temperature > 0 {
		gen["temperature"] = req.Temperature
	}
	if req.ThinkingBudget > 0 {
		gen["thinkingConfig"] = map[string]any{"includeThoughts": true, "thinkingBudget": req.ThinkingBudget}
	}
	body := map[string]any{"contents": contents}
	if len(gen) > 0 {
		body["generationConfig"] = gen
	}
	if req.System != "" {
		body["systemInstruction"] = map[string]any{"parts": []map[string]string{{"text": req.System}}}
	}
	if len(req.Tools) > 0 {
		decls := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			decls = append(decls, map[string]any{"name": t.Name, "description": t.Description, "parameters": toGeminiSchema(params)})
		}
		body["tools"] = []map[string]any{{"functionDeclarations": decls}}
	}
	raw, _ := json.Marshal(body)

	model := req.Model
	url := joinPath(p.BaseURL, "/v1beta/models/"+model+":streamGenerateContent?alt=sse")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Message{}, 0, 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyAuth(httpReq, p)
	for k, v := range p.Headers {
		httpReq.Header.Set(k, v)
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return Message{}, 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<18))
		return Message{}, 0, 0, newHTTPStatusError(resp, string(b))
	}

	var out Message
	var pt, ct int
	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text         string `json:"text"`
						Thought      bool   `json:"thought"`
						FunctionCall *struct {
							Name string          `json:"name"`
							Args json.RawMessage `json:"args"`
						} `json:"functionCall"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
			UsageMetadata struct {
				PromptTokenCount     int `json:"promptTokenCount"`
				CandidatesTokenCount int `json:"candidatesTokenCount"`
			} `json:"usageMetadata"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return Message{}, 0, 0, fmt.Errorf("模型报错：%s", chunk.Error.Message)
		}
		if chunk.UsageMetadata.PromptTokenCount > 0 {
			pt = chunk.UsageMetadata.PromptTokenCount
		}
		if chunk.UsageMetadata.CandidatesTokenCount > 0 {
			ct = chunk.UsageMetadata.CandidatesTokenCount
		}
		for _, cand := range chunk.Candidates {
			for _, p := range cand.Content.Parts {
				if p.Text != "" {
					if p.Thought {
						out.Thinking += p.Text
						emit(Event{Type: "thinking", Text: p.Text})
					} else {
						out.Content += p.Text
						emit(Event{Type: "text", Text: p.Text})
					}
				}
				if p.FunctionCall != nil {
					args := string(p.FunctionCall.Args)
					if strings.TrimSpace(args) == "" {
						args = "{}"
					}
					tc := ToolCall{
						ID:   fmt.Sprintf("gem_%d_%d", time.Now().UnixNano(), len(out.ToolCalls)),
						Name: p.FunctionCall.Name, Args: args,
					}
					out.ToolCalls = append(out.ToolCalls, tc)
					emit(Event{Type: "tool", Tool: &tc})
				}
			}
		}
	}
	if err := scan.Err(); err != nil {
		return Message{}, 0, 0, err
	}
	out.Role = "assistant"
	out.At = Now()
	if strings.TrimSpace(out.Content) == "" && len(out.ToolCalls) == 0 {
		return Message{}, 0, 0, fmt.Errorf("模型没有返回任何内容")
	}
	emit(Event{Type: "usage", PromptTokens: pt, CompletionTokens: ct})
	emit(Event{Type: "done"})
	return out, pt, ct, nil
}

// toGeminiSchema 把 JSON Schema 里 Gemini 不接受的键裁掉。
// Gemini 的 functionDeclarations 不接受 additionalProperties / $schema / default 等。
func toGeminiSchema(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		switch k {
		case "additionalProperties", "$schema", "$id", "default", "examples", "title", "strict":
			continue
		}
		switch vv := v.(type) {
		case map[string]any:
			out[k] = toGeminiSchema(vv)
		case []any:
			list := make([]any, 0, len(vv))
			for _, x := range vv {
				if m, ok := x.(map[string]any); ok {
					list = append(list, toGeminiSchema(m))
				} else {
					list = append(list, x)
				}
			}
			out[k] = list
		default:
			out[k] = v
		}
	}
	return out
}

// ---------- 公共小工具 ----------

func applyAuth(req *http.Request, p Provider) {
	style := strings.ToLower(strings.TrimSpace(p.AuthStyle))
	if style == "" || style == "auto" {
		if p.Protocol == "anthropic" {
			style = "x-api-key"
		} else if p.Protocol == "gemini" {
			style = "x-goog"
		} else {
			style = "bearer"
		}
	}
	if p.APIKey == "" {
		return
	}
	switch style {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	case "x-api-key":
		req.Header.Set("x-api-key", p.APIKey)
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	case "both":
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
		req.Header.Set("x-api-key", p.APIKey)
	case "x-goog":
		req.Header.Set("x-goog-api-key", p.APIKey)
	default:
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
}

func joinPath(base, suffix string) string {
	b := strings.TrimRight(base, "/")
	s := suffix
	if strings.HasSuffix(b, "/v1") && strings.HasPrefix(s, "/v1/") {
		s = strings.TrimPrefix(s, "/v1")
	}
	if strings.HasSuffix(b, "/v1beta") && strings.HasPrefix(s, "/v1beta/") {
		s = strings.TrimPrefix(s, "/v1beta")
	}
	// 以 /v1 结尾的上游（OpenAI 风格）也应能承接 /v1beta/... 之外的请求；
	// 反向同理：上游写 .../v1beta/openai 时保留原样。
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return b + s
}

func parseDataURL(s string) (mediaType, data string, ok bool) {
	if !strings.HasPrefix(s, "data:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(s, "data:")
	i := strings.Index(rest, ";base64,")
	if i < 0 {
		return "", "", false
	}
	return rest[:i], rest[i+len(";base64,"):], true
}

func oneLine(s string, n int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " ")
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
