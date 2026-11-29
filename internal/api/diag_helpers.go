package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"fusionagent/internal/config"
)

// jsonValid 判断字节是否为合法 JSON。
func jsonValid(b []byte) bool {
	var v interface{}
	return json.Unmarshal(b, &v) == nil
}

// newRequestWithContext 构造 HTTP 请求（包装，便于测试替换）。
func newRequestWithContext(ctx context.Context, method, url string, body io.Reader) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, method, url, body)
}

// httpDo 执行 HTTP 请求（包装）。
func httpDo(req *http.Request) (*http.Response, error) {
	return http.DefaultClient.Do(req)
}

// gatewayEnvFor 生成用于实测的网关环境变量。
// 传 nil 配置时返回空（调用方总是给配置）。
func gatewayEnvFor(cfg *config.Config, a *config.Agent) []string {
	if cfg == nil {
		return nil
	}
	agent := config.Agent{ID: "smoke"}
	if a != nil {
		agent = *a
	}
	model := ""
	if p, err := defaultEnabledProvider(cfg); err == nil && len(p.Models) > 0 {
		model = p.Models[0]
	}
	return gatewayEnv(cfg, agent, model)
}

// gatewaySelfTest 直接请求本地面板的 /v1/chat/completions，验证网关链路。
func (s *Server) gatewaySelfTest(model string) (bool, string) {
	cfg := s.store.Get()
	if model == "" {
		return false, "没有可用模型"
	}
	base := strings.TrimRight(cfg.Gateway.LocalURL, "/")
	body := map[string]interface{}{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": "reply with the single word OK"}},
		"stream":   false,
	}
	raw, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req, err := newRequestWithContext(ctx, "POST", base+"/v1/chat/completions", strings.NewReader(string(raw)))
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Gateway.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Gateway.Token)
	}
	resp, err := httpDo(req)
	if err != nil {
		return false, "请求网关失败：" + err.Error()
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != 200 {
		return false, "网关返回 " + itoa(resp.StatusCode) + "：" + trimForDisplay(string(out), 200)
	}
	return true, "网关返回正常：" + trimForDisplay(string(out), 160)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
