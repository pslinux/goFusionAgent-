package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"fusionagent/internal/config"
)

// Gemini 原生协议桥接：
// Gemini CLI（0.6x+）默认只走 /v1beta/models/{model}:generateContent，
// 而多数自建/中转上游只提供 OpenAI chat 接口。这里把 Gemini 请求翻译成
// chat/completions 转发，再把结果翻译回 Gemini 响应，使 Gemini CLI 也能
// 复用统一网关（无需改上游）。

type geminiRequest struct {
	Contents []struct {
		Role  string `json:"role"`
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	} `json:"contents"`
	SystemInstruction *struct {
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	} `json:"systemInstruction"`
	GenerationConfig struct {
		Temperature     *float64 `json:"temperature"`
		MaxOutputTokens *int     `json:"maxOutputTokens"`
		TopP            *float64 `json:"topP"`
	} `json:"generationConfig"`
}

// HandleGemini 处理 /v1beta/models/... 与 /v1/models/...:generateContent
func (g *Gateway) HandleGemini(w http.ResponseWriter, r *http.Request) {
	if !g.authorized(r) {
		writeGeminiError(w, http.StatusUnauthorized, "invalid gateway token")
		return
	}

	if strings.HasSuffix(r.URL.Path, "/models") || strings.Contains(r.URL.Path, "/models/") && r.Method == http.MethodGet && !strings.Contains(r.URL.Path, ":") {
		g.geminiModels(w, r)
		return
	}

	model := geminiModelOf(r.URL.Path)
	if model == "" {
		writeGeminiError(w, http.StatusBadRequest, "无法从路径解析模型: "+r.URL.Path)
		return
	}

	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var in geminiRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			writeGeminiError(w, http.StatusBadRequest, "解析 Gemini 请求失败: "+err.Error())
			return
		}
	}

	// 转成 OpenAI chat
	msgs := make([]map[string]string, 0, len(in.Contents)+1)
	if in.SystemInstruction != nil {
		var sb strings.Builder
		for _, p := range in.SystemInstruction.Parts {
			sb.WriteString(p.Text)
		}
		if sb.Len() > 0 {
			msgs = append(msgs, map[string]string{"role": "system", "content": sb.String()})
		}
	}
	for _, c := range in.Contents {
		role := c.Role
		if role == "model" {
			role = "assistant"
		}
		if role == "" {
			role = "user"
		}
		var sb strings.Builder
		for _, p := range c.Parts {
			sb.WriteString(p.Text)
		}
		msgs = append(msgs, map[string]string{"role": role, "content": sb.String()})
	}

	payload := map[string]interface{}{"model": model, "messages": msgs}
	if in.GenerationConfig.MaxOutputTokens != nil {
		payload["max_tokens"] = *in.GenerationConfig.MaxOutputTokens
	}
	if in.GenerationConfig.Temperature != nil {
		payload["temperature"] = *in.GenerationConfig.Temperature
	}
	if in.GenerationConfig.TopP != nil {
		payload["top_p"] = *in.GenerationConfig.TopP
	}
	body, _ := json.Marshal(payload)

	// stream 表示 Gemini CLI 请求的是 :streamGenerateContent（SSE）
	stream := strings.Contains(r.URL.Path, ":streamGenerateContent")

	provider, resolved, err := g.Resolve(model, agentIDOf(r), "openai")
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, err.Error())
		return
	}
	if t := mapModel(provider, resolved); t != model {
		model = t
		payload["model"] = t
		body, _ = json.Marshal(payload)
	}
	if provider.Protocol != "openai" && provider.Protocol != "both" {
		writeGeminiError(w, http.StatusBadGateway,
			"提供方 "+provider.ID+" 不支持 openai 协议，无法服务 Gemini 请求")
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		joinURL(provider.BaseURL, "/v1/chat/completions"), bytes.NewReader(body))
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	applyAuth(req, provider, "")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}

	resp, err := g.client.Do(req)
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, "upstream error: "+err.Error())
		return
	}
	defer resp.Body.Close()
	upstream, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	g.record("/v1beta/generateContent", model, agentIDOf(r), http.StatusText(resp.StatusCode))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(upstream)
		return
	}

	// 上游可能返回 SSE（当请求 stream 时）或整包 JSON；这里统一成 Gemini 结构
	var text string
	var promptTokens, completionTokens int
	var finish string
	if ct := resp.Header.Get("Content-Type"); strings.Contains(ct, "text/event-stream") || bytes.Contains(upstream, []byte("data: ")) {
		text, finish, promptTokens, completionTokens = parseOpenAIStream(upstream)
	} else {
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(upstream, &parsed); err != nil || len(parsed.Choices) == 0 {
			writeGeminiError(w, http.StatusBadGateway, "上游响应无法解析为文本")
			return
		}
		text = parsed.Choices[0].Message.Content
		finish = parsed.Choices[0].FinishReason
		promptTokens = parsed.Usage.PromptTokens
		completionTokens = parsed.Usage.CompletionTokens
	}

	if stream {
		// 按 Gemini SSE 格式回写（Gemini CLI 逐行解析 data: 片段）
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		chunk := map[string]interface{}{
			"candidates": []map[string]interface{}{{
				"content": map[string]interface{}{
					"parts": []map[string]string{{"text": text}},
					"role":  "model",
				},
				"finishReason": geminiFinish(finish),
				"index":        0,
			}},
			"usageMetadata": map[string]int{
				"promptTokenCount":     promptTokens,
				"candidatesTokenCount": completionTokens,
				"totalTokenCount":      promptTokens + completionTokens,
			},
			"modelVersion": model,
		}
		payload, _ := json.Marshal(chunk)
		_, _ = io.WriteString(w, "data: "+string(payload)+"\r\n\r\n")
		return
	}

	out := map[string]interface{}{
		"candidates": []map[string]interface{}{{
			"content": map[string]interface{}{
				"parts": []map[string]string{{"text": text}},
				"role":  "model",
			},
			"finishReason": geminiFinish(finish),
			"index":        0,
		}},
		"usageMetadata": map[string]int{
			"promptTokenCount":     promptTokens,
			"candidatesTokenCount": completionTokens,
			"totalTokenCount":      promptTokens + completionTokens,
		},
		"modelVersion": model,
	}
	writeJSON(w, http.StatusOK, out)
}

// parseOpenAIStream 汇总 OpenAI SSE 片段为完整文本
func parseOpenAIStream(raw []byte) (text, finish string, promptTokens, completionTokens int) {
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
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
					Content string `json:"content"`
				} `json:"delta"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		for _, c := range chunk.Choices {
			text += c.Delta.Content
			if c.Message.Content != "" {
				text += c.Message.Content
			}
			if c.FinishReason != "" {
				finish = c.FinishReason
			}
		}
		if chunk.Usage.PromptTokens > 0 {
			promptTokens = chunk.Usage.PromptTokens
		}
		if chunk.Usage.CompletionTokens > 0 {
			completionTokens = chunk.Usage.CompletionTokens
		}
	}
	return text, finish, promptTokens, completionTokens
}

// geminiModels 用网关已配置的模型列表响应 Gemini CLI 的模型探测
func (g *Gateway) geminiModels(w http.ResponseWriter, r *http.Request) {
	items := []map[string]interface{}{}
	for _, p := range g.Providers() {
		for _, m := range p.Models {
			items = append(items, map[string]interface{}{
				"name":                       "models/" + m,
				"displayName":                m,
				"description":                p.Name,
				"supportedGenerationMethods": []string{"generateContent", "countTokens"},
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"models": items})
}

// geminiModelOf 从 /v1beta/models/gemini-2.5-pro:generateContent 解析模型名
func geminiModelOf(path string) string {
	i := strings.Index(path, "/models/")
	if i < 0 {
		return ""
	}
	rest := path[i+len("/models/"):]
	if j := strings.Index(rest, ":"); j >= 0 {
		rest = rest[:j]
	}
	return strings.TrimSpace(rest)
}

func geminiFinish(openaiReason string) string {
	switch openaiReason {
	case "length":
		return "MAX_TOKENS"
	case "stop", "":
		return "STOP"
	default:
		return strings.ToUpper(openaiReason)
	}
}

func writeGeminiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]interface{}{
		"error": map[string]interface{}{"code": status, "message": msg, "status": "INVALID_ARGUMENT"},
	})
}

var _ = config.Provider{}
