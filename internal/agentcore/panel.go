package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// PanelClient 访问本面板的 REST 接口（修复 Agent、拉取提供方等）。
//
// 之所以单独实现而不复用网关客户端：面板接口走 cookie/令牌两种鉴权，
// 且返回结构是面板特有的（repair 有 steps / fixed / summary）。
type PanelClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewPanelClient 用环境变量构造（面板启动终端时会注入 FUSION_PANEL / FUSION_GATEWAY）。
func NewPanelClient() *PanelClient {
	base := strings.TrimSpace(getenv("FUSION_PANEL"))
	if base == "" {
		base = strings.TrimSpace(getenv("FUSION_GATEWAY"))
		base = strings.TrimSuffix(base, "/v1")
	}
	if base == "" {
		base = "http://127.0.0.1:8890"
	}
	token := strings.TrimSpace(getenv("FUSION_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(getenv("OPENAI_API_KEY"))
	}
	return &PanelClient{
		BaseURL: strings.TrimRight(base, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 0, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}},
	}
}

// Do 发起一次请求并解析 JSON。
func (p *PanelClient) Do(ctx context.Context, method, path string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, p.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.Token != "" {
		req.Header.Set("Authorization", "Bearer "+p.Token)
	}
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("面板未响应（%s）：%w", p.BaseURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("面板返回 %d：%s", resp.StatusCode, oneLine(string(raw), 300))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("解析面板响应失败：%w", err)
		}
	}
	return nil
}

// callRepair 调用面板的修复接口。
func (a *Agent) callRepair(agentID string) (string, error) {
	id := strings.TrimSpace(agentID)
	if id == "" {
		return "", fmt.Errorf("agentId 不能为空")
	}
	pc := NewPanelClient()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var out struct {
		OK      bool     `json:"ok"`
		Fixed   bool     `json:"fixed"`
		Summary string   `json:"summary"`
		Steps   []string `json:"steps"`
	}
	if err := pc.Do(ctx, http.MethodPost, "/api/agents/"+url.PathEscape(id)+"/repair", nil, &out); err != nil {
		return "", err
	}
	mark := "ℹ️"
	if out.Fixed {
		mark = "✅"
	} else if !out.OK {
		mark = "❌"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s %s\n", mark, out.Summary)
	for _, s := range out.Steps {
		sb.WriteString("· " + s + "\n")
	}
	return strings.TrimSpace(sb.String()), nil
}

// FetchPanelProviders 从面板拉取已启用的提供方（面板作为模型来源）。
//
// 走 /api/agent/bootstrap 而不是 /api/config/full：
//   - config/full 需要浏览器登录态（CLI 没有 cookie）
//   - bootstrap 用「回环地址 + 面板网关令牌」鉴权，只回传模型路由字段，
//     且 apiKey 统一为网关令牌（上游真 Key 不出面板）
func FetchPanelProviders() ([]Provider, string, error) {
	pc := NewPanelClient()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var payload struct {
		Providers []struct {
			ID        string            `json:"id"`
			Name      string            `json:"name"`
			Protocol  string            `json:"protocol"`
			BaseURL   string            `json:"baseUrl"`
			APIKey    string            `json:"apiKey"`
			Models    []string          `json:"models"`
			AuthStyle string            `json:"authStyle"`
			Headers   map[string]string `json:"headers"`
		} `json:"providers"`
		Default string `json:"default"`
		Token   string `json:"token"`
	}
	path := "/api/agent/bootstrap"
	if pc.Token != "" {
		path += "?token=" + url.QueryEscape(pc.Token)
	}
	if err := pc.Do(ctx, http.MethodGet, path, nil, &payload); err != nil {
		return nil, "", err
	}
	out := []Provider{}
	for _, p := range payload.Providers {
		out = append(out, Provider{
			ID: p.ID, Name: p.Name, Protocol: p.Protocol, BaseURL: p.BaseURL,
			APIKey: p.APIKey, Models: p.Models, Headers: p.Headers, AuthStyle: p.AuthStyle,
		})
	}
	return out, payload.Default, nil
}
