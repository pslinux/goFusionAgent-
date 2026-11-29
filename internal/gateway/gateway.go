package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/config"
)

// Gateway 统一模型网关：把请求按模型/Agent 路由到对应 Provider
type Gateway struct {
	cfg    *config.Config
	client *http.Client

	statMu sync.Mutex
	stats  Stats
}

// Stats 网关累计调用统计，用于「是否真的走了本网关」的排错与自检
type Stats struct {
	Total     int64            `json:"total"`
	ByPath    map[string]int64 `json:"byPath"`
	ByModel   map[string]int64 `json:"byModel"`
	ByAgent   map[string]int64 `json:"byAgent"`
	ByStatus  map[string]int64 `json:"byStatus"`
	LastModel string           `json:"lastModel"`
	LastPath  string           `json:"lastPath"`
	LastAt    string           `json:"lastAt"`
}

func (g *Gateway) record(path, model, agent, status string) {
	g.statMu.Lock()
	defer g.statMu.Unlock()
	if g.stats.ByPath == nil {
		g.stats.ByPath = map[string]int64{}
		g.stats.ByModel = map[string]int64{}
		g.stats.ByAgent = map[string]int64{}
		g.stats.ByStatus = map[string]int64{}
	}
	g.stats.Total++
	g.stats.ByPath[path]++
	g.stats.ByModel[model]++
	if agent != "" {
		g.stats.ByAgent[agent]++
	}
	g.stats.ByStatus[status]++
	g.stats.LastModel = model
	g.stats.LastPath = path
	g.stats.LastAt = time.Now().Format(time.RFC3339)
}

// Stats 返回统计快照
func (g *Gateway) Stats() Stats {
	g.statMu.Lock()
	defer g.statMu.Unlock()
	cp := Stats{
		Total:     g.stats.Total,
		ByPath:    map[string]int64{},
		ByModel:   map[string]int64{},
		ByAgent:   map[string]int64{},
		ByStatus:  map[string]int64{},
		LastModel: g.stats.LastModel,
		LastPath:  g.stats.LastPath,
		LastAt:    g.stats.LastAt,
	}
	for k, v := range g.stats.ByPath {
		cp.ByPath[k] = v
	}
	for k, v := range g.stats.ByModel {
		cp.ByModel[k] = v
	}
	for k, v := range g.stats.ByAgent {
		cp.ByAgent[k] = v
	}
	for k, v := range g.stats.ByStatus {
		cp.ByStatus[k] = v
	}
	return cp
}

func New(cfg *config.Config) *Gateway {
	return &Gateway{
		cfg: cfg,
		// 关闭 Transport 超时，长回答/流式响应不受整体超时限制；仅限制建连时间
		client: &http.Client{
			Timeout: 0,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConnsPerHost:   16,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 300 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
		},
	}
}

// Providers 返回启用的提供方（按优先级排序）
func (g *Gateway) Providers() []config.Provider {
	ps := make([]config.Provider, 0, len(g.cfg.Gateway.Providers))
	for _, p := range g.cfg.Gateway.Providers {
		if p.Enabled && p.BaseURL != "" {
			ps = append(ps, p)
		}
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Priority < ps[j].Priority })
	return ps
}

// DefaultProvider 返回默认提供方
func (g *Gateway) DefaultProvider() (config.Provider, error) {
	for _, p := range g.Providers() {
		if p.ID == g.cfg.Gateway.Default {
			return p, nil
		}
	}
	if len(g.Providers()) == 0 {
		return config.Provider{}, errors.New("没有启用的模型提供方，请先在「模型网关」页配置")
	}
	return g.Providers()[0], nil
}

// FindAgent 按 ID 查找 Agent
func (g *Gateway) FindAgent(id string) (config.Agent, bool) {
	for _, a := range g.cfg.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return config.Agent{}, false
}

// Resolve 解析请求应路由到的提供方与模型
//   - agentID 非空且为 per-agent 模式或该 Agent 有独立提供方时优先按 Agent 绑定
//   - 模型名支持 "providerId/model" 前缀强制指定提供方
//   - kind = "anthropic" 时优先选择 anthropic 协议提供方
func (g *Gateway) Resolve(model, agentID, kind string) (config.Provider, string, error) {
	providers := g.Providers()
	if len(providers) == 0 {
		return config.Provider{}, model, errors.New("没有启用的模型提供方")
	}

	// 1) 显式 provider/model 前缀
	if i := strings.Index(model, "/"); i > 0 {
		prefix := model[:i]
		for _, p := range providers {
			if strings.EqualFold(p.ID, prefix) {
				return p, model[i+1:], nil
			}
		}
	}

	// 2) Agent 定制网关
	if agentID != "" {
		if a, ok := g.FindAgent(agentID); ok && a.ProviderID != "" {
			useAgent := g.cfg.Gateway.Mode == "per-agent"
			if !useAgent {
				// 统一模式：只有模型在 Agent 绑定的提供方中确实存在时才按 Agent 走
				for _, p := range providers {
					if p.ID == a.ProviderID && contains(p.Models, model) {
						useAgent = true
					}
				}
			}
			if useAgent {
				for _, p := range providers {
					if p.ID == a.ProviderID {
						return p, model, nil
					}
				}
			}
		}
	}

	// 3) 按模型名匹配（协议优先）
	for _, p := range providers {
		if kind != "" && p.Protocol != "" && p.Protocol != kind && p.Protocol != "both" {
			continue
		}
		if contains(p.Models, model) {
			return p, model, nil
		}
	}
	// 4) 默认提供方
	def, err := g.DefaultProvider()
	if err != nil {
		return config.Provider{}, model, err
	}
	return def, model, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// authorized 校验本地访问令牌（未配置 token 时不校验）
func (g *Gateway) authorized(r *http.Request) bool {
	token := strings.TrimSpace(g.cfg.Gateway.Token)
	if token == "" {
		return true
	}
	candidates := []string{}
	if a := r.Header.Get("Authorization"); a != "" {
		candidates = append(candidates, strings.TrimSpace(strings.TrimPrefix(a, "Bearer ")))
	}
	candidates = append(candidates,
		strings.TrimSpace(r.Header.Get("x-api-key")),
		strings.TrimSpace(r.Header.Get("api-key")),
		// Gemini CLI / Google SDK 用 x-goog-api-key 传密钥
		strings.TrimSpace(r.Header.Get("x-goog-api-key")),
		r.URL.Query().Get("token"),
		r.URL.Query().Get("key"),
	)
	for _, c := range candidates {
		if c == token {
			return true
		}
	}
	return false
}

// HandleProxy 处理 /v1/* 网关代理路由
func (g *Gateway) HandleProxy(w http.ResponseWriter, r *http.Request) {
	if !g.authorized(r) {
		// 记录被拒的鉴权来源（不打印令牌本身），便于排查「Agent 说 401 但不知道发的是什么」
		log.Printf("gateway 拒绝请求 %s %s（未携带或令牌不匹配；auth头=%v x-api-key=%v 查询令牌=%v）",
			r.Method, r.URL.Path,
			r.Header.Get("Authorization") != "", r.Header.Get("x-api-key") != "",
			r.URL.Query().Get("token") != "")
		writeErr(w, http.StatusUnauthorized, "invalid gateway token")
		return
	}

	path := r.URL.Path
	switch {
	case path == "/v1/models" || path == "/v1/models/":
		g.handleModels(w, r)
	case strings.HasPrefix(path, "/v1/messages"):
		g.handleAnthropic(w, r)
	case strings.HasPrefix(path, "/v1/responses"):
		// Codex 新版只用 responses 协议；与 chat/completions 同样按模型路由并流式转发
		g.handleOpenAI(w, r)
	default:
		g.handleOpenAI(w, r)
	}
}

// handleModels 聚合所有启用提供方的模型列表
func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	wantProvider := r.URL.Query().Get("provider")
	type modelItem struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		OwnedBy string `json:"owned_by"`
	}
	list := []modelItem{}
	for _, p := range g.Providers() {
		if wantProvider != "" && !strings.EqualFold(p.ID, wantProvider) {
			continue
		}
		for _, m := range p.Models {
			list = append(list, modelItem{ID: m, Object: "model", OwnedBy: p.ID})
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"object": "list", "data": list})
}

// handleOpenAI 代理 OpenAI 兼容请求
func (g *Gateway) handleOpenAI(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}

	model, agentID := "", agentIDOf(r)
	if len(body) > 0 {
		var payload struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(body, &payload) == nil {
			model = payload.Model
		}
	}
	if model == "" {
		model = r.URL.Query().Get("model")
	}

	provider, resolved, err := g.Resolve(model, agentID, "openai")
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if model != "" && len(body) > 0 {
		// provider/model 前缀或「单一模型上游」都需要转发前改写 model
		target := mapModel(provider, resolved)
		if target != model {
			var payload map[string]interface{}
			if json.Unmarshal(body, &payload) == nil {
				payload["model"] = target
				if b, err := json.Marshal(payload); err == nil {
					body = b
				}
			}
		}
	}
	g.forward(w, r, provider, r.URL.Path, body)
}

// handleAnthropic 代理 Anthropic 原生 /v1/messages
func (g *Gateway) handleAnthropic(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	model, agentID := "", agentIDOf(r)
	if len(body) > 0 {
		var payload struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(body, &payload) == nil {
			model = payload.Model
		}
	}
	// 优先找支持 anthropic 的提供方；只有 both 类型能同时承接两种路径
	provider, resolved, err := g.Resolve(model, agentID, "anthropic")
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	// 上游必须能处理 /v1/messages：anthropic 原生，或声明 both（自建网关常见）
	if provider.Protocol != "anthropic" && provider.Protocol != "both" {
		writeErr(w, http.StatusBadGateway,
			"提供方 "+provider.ID+" 不支持 anthropic 协议，无法处理 /v1/messages；请在网关页把该提供方协议设为 anthropic 或 both，或改用 OpenAI 兼容 Agent")
		return
	}
	if model != "" && len(body) > 0 {
		// 同上：单一模型上游需要把各家 Agent 的模型名映射到它实际提供的模型
		target := mapModel(provider, resolved)
		if target != model {
			var payload map[string]interface{}
			if json.Unmarshal(body, &payload) == nil {
				payload["model"] = target
				if b, err := json.Marshal(payload); err == nil {
					body = b
				}
			}
		}
	}
	g.forward(w, r, provider, r.URL.Path, body)
}

// forward 转发请求并流式回写响应
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, provider config.Provider, path string, body []byte) {
	url := joinURL(provider.BaseURL, path)
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, url, reader)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "build request: "+err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")

	// 认证头与协议头统一由 applyAuth 处理（forward 与自检共用，避免两处漂移）
	applyAuth(req, provider, r.Header.Get("anthropic-version"))
	if provider.Protocol == "anthropic" || provider.Protocol == "both" {
		if v := r.Header.Get("anthropic-beta"); v != "" {
			req.Header.Set("anthropic-beta", v)
		}
	}
	if v := r.Header.Get("Accept"); v != "" {
		req.Header.Set("Accept", v)
	}
	for k, v := range provider.Headers {
		req.Header.Set(k, v)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		log.Printf("gateway %s %s → %s 失败: %v", r.Method, r.URL.Path, provider.ID, err)
		writeErr(w, http.StatusBadGateway, "upstream error: "+err.Error())
		return
	}
	defer resp.Body.Close()
	// 记录每一次真实外呼，便于在「模型网关」页排错与核对 Agent 是否走本网关
	log.Printf("gateway %s %s model=%s provider=%s upstream=%d", r.Method, r.URL.Path, modelOf(body), provider.ID, resp.StatusCode)
	g.record(r.URL.Path, modelOf(body), agentIDOf(r), strconv.Itoa(resp.StatusCode))

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Fusion-Provider", provider.ID)
	w.WriteHeader(resp.StatusCode)

	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 8192)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// joinURL 拼接提供方 BaseURL 与请求路径，自动去重 /v1
func joinURL(base, path string) string {
	b := strings.TrimRight(base, "/")
	p := path
	if strings.HasSuffix(b, "/v1") && (p == "/v1" || strings.HasPrefix(p, "/v1/")) {
		p = strings.TrimPrefix(p, "/v1")
	}
	if p == "" {
		return b
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return b + p
}

// mapModel 让「单一模型」的上游可以直接承接各家 Agent 的默认模型名。
// 例：上游只提供 deepseek-v4-flash，而 Claude Code 请求 claude-sonnet-*，
// 若原样转发会得到 404 model not found；此时按提供方唯一模型改写。
func mapModel(p config.Provider, model string) string {
	if model == "" || len(p.Models) == 0 {
		return model
	}
	if contains(p.Models, model) {
		return model
	}
	if len(p.Models) == 1 {
		return p.Models[0]
	}
	return model
}

// modelOf 从请求体里取 model（用于日志）
func modelOf(body []byte) string {
	if len(body) == 0 {
		return "-"
	}
	var payload struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Model == "" {
		return "-"
	}
	return payload.Model
}

// SelfTest 用当前配置对指定提供方做一次最小外呼，返回状态与耗时。
// 用于「网关页一键测试连接」，避免只能等 Agent 报错才发现 Key/地址有误。
func (g *Gateway) SelfTest(providerID string) map[string]interface{} {
	out := map[string]interface{}{"ok": false}
	p, ok := findProviderByID(g.cfg, providerID)
	if !ok {
		out["error"] = "提供方不存在: " + providerID
		return out
	}
	if !p.Enabled {
		out["error"] = "提供方未启用"
		return out
	}
	if p.BaseURL == "" {
		out["error"] = "BaseURL 为空"
		return out
	}
	model := ""
	if len(p.Models) > 0 {
		model = p.Models[0]
	}
	if model == "" {
		out["error"] = "未配置模型列表"
		return out
	}

	payload, _ := json.Marshal(map[string]interface{}{
		"model":      model,
		"max_tokens": 8,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
	})
	path := "/v1/chat/completions"
	if p.Protocol == "anthropic" {
		path = "/v1/messages"
		payload, _ = json.Marshal(map[string]interface{}{
			"model":      model,
			"max_tokens": 8,
			"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		})
	}

	start := time.Now()
	req, err := http.NewRequest(http.MethodPost, joinURL(p.BaseURL, path), bytes.NewReader(payload))
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	req.Header.Set("Content-Type", "application/json")
	applyAuth(req, p, "")
	resp, err := g.client.Do(req)
	elapsed := time.Since(start).Milliseconds()
	out["latencyMs"] = elapsed
	out["provider"] = p.ID
	out["model"] = model
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	out["upstreamStatus"] = resp.StatusCode
	out["ok"] = resp.StatusCode >= 200 && resp.StatusCode < 300
	if !out["ok"].(bool) {
		out["error"] = "上游返回 " + http.StatusText(resp.StatusCode)
		out["body"] = string(body)
	}
	return out
}

func findProviderByID(cfg *config.Config, id string) (config.Provider, bool) {
	for _, p := range cfg.Gateway.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return config.Provider{}, false
}

// applyAuth 按提供方配置设置上游鉴权头，供 forward 与 SelfTest 共用
func applyAuth(req *http.Request, p config.Provider, forwardedVersion string) {
	style := strings.ToLower(strings.TrimSpace(p.AuthStyle))
	useBearer := style == "bearer" || style == "both"
	useAPIKey := style == "x-api-key" || style == "both"
	if style == "" || style == "auto" {
		useAPIKey = p.Protocol == "anthropic"
		useBearer = !useAPIKey
	}
	if (style == "" || style == "auto") && p.Protocol == "both" {
		useAPIKey, useBearer = true, true
	}
	if useAPIKey {
		req.Header.Set("x-api-key", p.APIKey)
	}
	if useBearer {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	if p.Protocol == "anthropic" || p.Protocol == "both" {
		v := forwardedVersion
		if v == "" {
			v = "2023-06-01"
		}
		req.Header.Set("anthropic-version", v)
	}
}

func agentIDOf(r *http.Request) string {
	if v := r.Header.Get("X-Fusion-Agent"); v != "" {
		return v
	}
	return r.URL.Query().Get("agent")
}

func headerOr(r *http.Request, key, def string) string {
	if v := r.Header.Get(key); v != "" {
		return v
	}
	return def
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]interface{}{
		"error": map[string]string{"message": msg, "type": "fusion_gateway_error"},
	})
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
