package api

import (
	"net/http"
	"strings"

	"fusionagent/internal/config"
)

// handleLaunchEnv 返回「面板启动该 Agent 时实际会注入的环境变量」。
//
// 为什么需要这个接口：
//
//	E2E 要验证「CLI 能不能穿过面板网关」，就必须用**面板真实注入的变量**去启动 CLI。
//	早期测试脚本手写了一份近似变量表，结果与 gatewayEnv 的实现逐渐漂移
//	（漏了 ANTHROPIC_MODEL / ANTHROPIC_DEFAULT_*_MODEL / FUSION_* 等），
//	于是「测试通过」并不等于「用户点开终端时的行为通过」。
//
// 安全：Key / Token 一律不回传明文，只给「是否已设置」与长度，便于断言变量被注入过。
//
// GET /api/agents/{id}/launch-env[?model=xxx]
//
//	→ { agentId, model, injectEnv, vars: [{key, value?}], tokenMasked: true }
func (s *Server) handleLaunchEnv(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method not allowed"})
		return
	}
	cfg := s.store.Get()
	var agent config.Agent
	found := false
	for _, a := range cfg.Agents {
		if a.ID == id {
			agent = a
			found = true
			break
		}
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "Agent 不存在: " + id})
		return
	}

	// model 优先级：显式查询参数 > Agent 绑定模型 > 默认启用提供方的首个模型
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if model == "" {
		model = agent.Model
	}
	if model == "" {
		if p, err := defaultEnabledProvider(cfg); err == nil && len(p.Models) > 0 {
			model = p.Models[0]
		}
	}

	raw := gatewayEnv(cfg, agent, model)
	token := strings.TrimSpace(cfg.Gateway.Token)

	type envVar struct {
		Key    string `json:"key"`
		Value  string `json:"value"`
		Masked bool   `json:"masked,omitempty"`
		// ValueLen 仅对令牌生效（不回传明文）
		ValueLen int `json:"valueLen,omitempty"`
		// Cleared 标记「显式置空」的变量（如 GOOGLE_API_KEY=）。
		// 这类变量必须真正以空值注入，否则会从系统继承别家网关的 Key。
		// 注意这里不用 omitempty：value 为 "" 本身就是要断言的内容。
		Cleared bool `json:"cleared,omitempty"`
	}
	vars := make([]envVar, 0, len(raw))
	for _, kv := range raw {
		key, val, _ := strings.Cut(kv, "=")
		switch {
		case token != "" && val == token:
			// 令牌：只暴露长度，避免任何形式的回传
			vars = append(vars, envVar{Key: key, Masked: true, ValueLen: len(val)})
		case val == "":
			// 显式清空（如 GOOGLE_API_KEY=）——必须保留空值语义
			vars = append(vars, envVar{Key: key, Value: "", Cleared: true})
		default:
			vars = append(vars, envVar{Key: key, Value: val})
		}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"agentId":     agent.ID,
		"agentName":   agent.Name,
		"model":       model,
		"injectEnv":   cfg.Gateway.InjectEnv,
		"localUrl":    cfg.Gateway.LocalURL,
		"tokenMasked": true,
		"vars":        vars,
		// skipped 恒为 false：v2.5 起所有 Agent 都走网关（不再有 OAuth 特例）
		"skipped": false,
	})
}
