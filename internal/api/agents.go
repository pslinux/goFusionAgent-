package api

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"

	"fusionagent/internal/config"
)

// handleAgents 列出或新增 Agent
func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.agents.List())
	case http.MethodPost, http.MethodPut:
		var a config.Agent
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
			return
		}
		if err := s.agents.Upsert(a); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
			return
		}
		if err := s.store.Save(); err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		writeJSON(w, 200, a)
	default:
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
	}
}

// handleAgentItem 更新/删除单个 Agent，或检测命令是否可用
func (s *Server) handleAgentItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/agents/")
	id := strings.Trim(rest, "/")

	// GET /api/agents/versions —— 批量探测所有 Agent 版本
	if strings.Trim(rest, "/") == "versions" {
		s.handleAgentsVersions(w, r)
		return
	}

	// GET/POST /api/agents/{id}/config —— 生成或写入该 Agent 的网关配置
	if strings.HasSuffix(rest, "/config") {
		s.handleAgentConfig(w, r)
		return
	}

	// 版本相关：GET /api/agents/{id}/version、POST /api/agents/{id}/version/check
	if strings.HasSuffix(rest, "/version/check") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/version/check")
		s.handleAgentVersion(w, r, id)
		return
	}
	if strings.HasSuffix(rest, "/version") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/version")
		s.handleAgentVersion(w, r, id)
		return
	}
	// POST /api/agents/{id}/upgrade —— 一键升级
	if strings.HasSuffix(rest, "/upgrade") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/upgrade")
		s.handleAgentUpgrade(w, r, id)
		return
	}
	// GET /api/agents/{id}/launch-env —— 面板启动该 Agent 时实际注入的环境变量
	if strings.HasSuffix(rest, "/launch-env") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/launch-env")
		s.handleLaunchEnv(w, r, id)
		return
	}
	// GET /api/agents/{id}/diagnose —— 体检
	if strings.HasSuffix(rest, "/diagnose") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/diagnose")
		s.handleDiagnose(w, r, id)
		return
	}
	// POST /api/agents/{id}/repair —— 一键修复
	if strings.HasSuffix(rest, "/repair") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/repair")
		s.handleRepair(w, r, id)
		return
	}
	// POST /api/agents/{id}/default —— 设为默认 Agent
	if strings.HasSuffix(rest, "/default") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/default")
		s.handleSetDefaultAgent(w, r, id)
		return
	}
	// POST /api/agents/{id}/repair-agent —— 设为「代修工具」
	// 注意：必须放在 /repair 之后判断，但两者后缀不同（/repair vs /repair-agent），
	// 且 /repair 用的是 HasSuffix，因此顺序不影响正确性。
	if strings.HasSuffix(rest, "/repair-agent") {
		id := strings.TrimSuffix(strings.Trim(rest, "/"), "/repair-agent")
		s.handleSetRepairAgent(w, r, id)
		return
	}

	// GET /api/agents/{id}/check  —— 检测命令是否在 PATH 中
	if strings.HasSuffix(rest, "/check") {
		if r.Method != http.MethodGet {
			writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
			return
		}
		id = strings.TrimSuffix(id, "/check")
		a, ok := s.agents.Get(id)
		if !ok {
			writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
			return
		}
		exe := firstToken(a.Command)
		if exe == "" {
			writeJSON(w, 200, map[string]interface{}{"id": id, "available": false, "reason": "该 Agent 未配置启动命令"})
			return
		}
		// 内置自研 Agent 的命令是 __self__，由面板进程自己实现，不在 PATH 中。
		// 这里必须直接判可用，否则默认 Agent 会显示「命令不在 PATH 中」——
		// 用户看到默认 Agent 不可用，会误以为整个面板坏了。
		if exe == config.SelfCommand {
			writeJSON(w, 200, map[string]interface{}{
				"id":          id,
				"command":     exe,
				"available":   true,
				"path":        "(内置)",
				"name":        "fusionagent",
				"selfManaged": true,
			})
			return
		}
		path, err := exec.LookPath(exe)
		if err != nil {
			writeJSON(w, 200, map[string]interface{}{"id": id, "command": exe, "available": false, "reason": "命令不在 PATH 中"})
			return
		}
		writeJSON(w, 200, map[string]interface{}{"id": id, "command": exe, "available": true, "path": path, "name": filepath.Base(path)})
		return
	}

	if id == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "缺少 agent id"})
		return
	}
	switch r.Method {
	case http.MethodPut:
		var a config.Agent
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
			return
		}
		a.ID = id
		if err := s.agents.Upsert(a); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
			return
		}
		_ = s.store.Save()
		writeJSON(w, 200, a)
	case http.MethodDelete:
		if err := s.agents.Delete(id); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
			return
		}
		_ = s.store.Save()
		writeJSON(w, 200, map[string]interface{}{"deleted": id})
	default:
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
	}
}

// handleProviders 返回网关提供方与模式
func (s *Server) handleProviders(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get()
	writeJSON(w, 200, map[string]interface{}{
		"mode":      cfg.Gateway.Mode,
		"default":   cfg.Gateway.Default,
		"localUrl":  cfg.Gateway.LocalURL,
		"token":     cfg.Gateway.Token,
		"injectEnv": cfg.Gateway.InjectEnv,
		"providers": maskProviders(cfg.Gateway.Providers),
		"agents":    cfg.Agents,
	})
}

// maskProviders 不回传明文 API Key，仅返回掩码与是否已配置
func maskProviders(list []config.Provider) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(list))
	for _, p := range list {
		out = append(out, map[string]interface{}{
			"id":       p.ID,
			"name":     p.Name,
			"baseUrl":  p.BaseURL,
			"apiKey":   "",
			"hasKey":   p.APIKey != "",
			"keyHint":  keyHint(p.APIKey),
			"models":   p.Models,
			"enabled":  p.Enabled,
			"priority": p.Priority,
			"custom":   p.Custom,
			"protocol": p.Protocol,
			"headers":  p.Headers,
		})
	}
	return out
}

// keyHint 只显示尾部 4 位，便于确认配置的是哪把 key
func keyHint(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}

// firstToken 取命令首词，兼容带引号的路径
func firstToken(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	if cmd[0] == '"' {
		if i := strings.Index(cmd[1:], "\""); i >= 0 {
			return cmd[1 : i+1]
		}
	}
	if i := strings.IndexAny(cmd, " \t"); i > 0 {
		return cmd[:i]
	}
	return cmd
}
