package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"fusionagent/internal/keepalive"
)

// handlePromptRules 读取/预览用户提示词规则。
//
//	GET  /api/prompt-rules?dir=&agentId=  → 规则正文、生效范围、目标文件、是否已注入
//	POST /api/prompt-rules {dir, agentId} → 立即按当前配置注入一次（含关闭时的清理）
//
// 为什么单独一个接口而不是塞进 /api/keepalive：
// 两者开关独立、语义不同（一个是内置协议，一个是用户内容），
// 混在一起会让前端「关一个顺手关掉另一个」。
func (s *Server) handlePromptRules(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get()
	q := r.URL.Query()
	dir := strings.TrimSpace(q.Get("dir"))
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	agentID := strings.TrimSpace(q.Get("agentId"))
	if agentID == "" {
		agentID = cfg.DefaultAgentID
	}
	agent, ok := s.agents.Get(agentID)
	if !ok {
		agent = defaultAgent(cfg)
	}

	switch r.Method {
	case http.MethodGet:
		targets := keepalive.InstructionFiles(agent.ID, cfg.KeepAlive.Files)
		injected := make([]string, 0, len(targets))
		for _, f := range targets {
			if keepalive.HasRulesBlock(filepath.Join(dir, f)) {
				injected = append(injected, f)
			}
		}
		rulesFile := filepath.Join(dir, filepath.FromSlash(keepalive.SubDir), keepalive.RulesName)
		writeJSON(w, 200, map[string]any{
			"enabled":  cfg.PromptRules.Enabled,
			"scope":    cfg.PromptRules.Scope,
			"text":     cfg.PromptRules.Text,
			"chars":    len([]rune(strings.TrimSpace(cfg.PromptRules.Text))),
			"dir":      dir,
			"agentId":  agent.ID,
			"targets":  targets,
			"injected": injected,
			"file":     rulesFile,
			// 提示「会不会影响外部 CLI」：scope=builtin 时不写约定文件
			"affectsCli": cfg.PromptRules.AppliesToCLI(),
		})

	case http.MethodPost:
		var body struct {
			Dir     string `json:"dir"`
			AgentID string `json:"agentId"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
		if strings.TrimSpace(body.Dir) != "" {
			if abs, err := filepath.Abs(strings.TrimSpace(body.Dir)); err == nil {
				dir = abs
			}
		}
		if strings.TrimSpace(body.AgentID) != "" {
			agentID = strings.TrimSpace(body.AgentID)
			if a, ok := s.agents.Get(agentID); ok {
				agent = a
			}
		}
		enabled := cfg.PromptRules.AppliesToCLI()
		res, err := keepalive.PrepareRules(keepalive.RulesOptions{
			Enabled: enabled,
			WorkDir: dir,
			Text:    cfg.PromptRules.EffectiveText(),
			AgentID: agent.ID,
			Files:   cfg.KeepAlive.Files,
		})
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		s.auditReq(r, "promptRules.inject", dir, map[string]any{
			"enabled": res.Enabled, "chars": res.Chars, "files": res.Files,
		}, "ok", 0)
		writeJSON(w, 200, map[string]any{
			"ok": true, "enabled": res.Enabled, "files": res.Files,
			"chars": res.Chars, "fp": res.FP, "file": res.File,
			"header": res.Header(), "dir": dir,
		})

	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}
