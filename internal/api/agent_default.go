package api

import (
	"net/http"
	"strings"

	"fusionagent/internal/config"
)

// handleSetDefaultAgent 把某个 Agent 设为默认（新建终端/工作区未绑定时使用）。
// POST /api/agents/:id/default
func (s *Server) handleSetDefaultAgent(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if _, ok := s.agents.Get(id); !ok {
		writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
		return
	}
	cfg := s.store.Get()
	cfg.DefaultAgentID = id
	if err := s.store.Save(); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	s.auditReq(r, "agent.set_default", id, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "defaultAgentId": id})
}

// handleAgentsVersionsAll 批量版本探测（前端「检查更新」按钮）。
func (s *Server) handleAgentsVersionsAll(w http.ResponseWriter, r *http.Request) {
	s.handleAgentsVersions(w, r)
}

// handleSetRepairAgent 设置「代修工具」：当某个 Agent 损坏时由它推动修复。
// POST /api/agents/:id/repair-agent
//
// 与 /default 的区别：/default 决定「新终端用哪个 Agent」，
// /repair-agent 决定「谁来修别人」。两者互不影响（D-101）。
func (s *Server) handleSetRepairAgent(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	a, ok := s.agents.Get(id)
	if !ok {
		writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
		return
	}
	// 修复工具本身必须可用：否则「救援通道」形同虚设。
	// 这里做一次真实的可用性检查，而不是只校验 ID 存在。
	if a.Command != config.SelfCommand {
		if _, err := lookPath(a.Command); err != nil {
			writeJSON(w, 400, map[string]interface{}{
				"error":  "该 Agent 未安装或不在 PATH 中，无法作为修复工具",
				"detail": "命令 " + a.Command + " 找不到；请先安装，或选择其它已安装的 Agent",
			})
			return
		}
	}
	cfg := s.store.Get()
	cfg.RepairAgentID = id
	if err := s.store.Save(); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	// 回读校验：不能只信 Save 返回 nil（D-084 同类原则）
	applied := s.store.Get().RepairAgentID == id
	if !applied {
		writeJSON(w, 500, map[string]interface{}{
			"error": "配置未生效（回读校验失败）", "repairAgentId": s.store.Get().RepairAgentID,
		})
		return
	}
	s.auditReq(r, "agent.set_repair_agent", id, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "repairAgentId": id})
}

// agentDefaults 返回默认 Agent 与可用的升级/修复能力摘要，供前端初始化。
func (s *Server) agentDefaults() map[string]interface{} {
	cfg := s.store.Get()
	def := cfg.DefaultAgentID
	if def == "" {
		def = "fusion"
	}
	rep := cfg.RepairAgentID
	if rep == "" {
		rep = "fusion"
	}
	out := map[string]interface{}{
		"defaultAgentId": def,
		"repairAgentId":  rep,
		"shellAgentId":   "shell",
	}
	if a, ok := s.agents.Get(def); ok {
		out["defaultAgent"] = map[string]string{
			"id": a.ID, "name": a.Name, "model": a.Model, "providerId": a.ProviderID,
		}
	}
	if a, ok := s.agents.Get(rep); ok {
		out["repairAgent"] = map[string]string{
			"id": a.ID, "name": a.Name, "model": a.Model, "providerId": a.ProviderID,
		}
	}
	return out
}

// shellAlias 兼容前端早期使用的 "shell" 别名。
func shellAlias(id string) string {
	if strings.EqualFold(id, "shell") {
		return "__shell__"
	}
	return id
}
