package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"fusionagent/internal/config"
	"fusionagent/internal/keepalive"
)

// prepareKeepAlive 在打开终端时准备会话保持注入。
//
// 设计取舍：
//   - 注入是「尽力而为」：写不进 AGENTS.md（只读、被编辑器锁住）不能挡住开终端，
//     否则用户的任务直接开不了工；协议全文与环境变量仍然可用。
//   - 关闭开关时执行一次清理（移除托管区块），避免留下「关了还在生效」的困惑。
//   - Shell（纯终端）不注入：用户在那里跑的是任意命令，塞提示词没有意义。
func (s *Server) prepareKeepAlive(cfg *config.Config, agent config.Agent, model, dir, sessionID string) *keepalive.Result {
	if agent.ID == config.ShellAgentID {
		return nil
	}
	res, err := keepalive.Prepare(keepalive.Options{
		Enabled:      cfg.KeepAlive.Enabled,
		WorkDir:      dir,
		PanelVersion: Version,
		AgentID:      agent.ID,
		AgentName:    agent.Name,
		SessionID:    sessionID,
		Model:        model,
		Files:        cfg.KeepAlive.Files,
	})
	if err != nil {
		return nil
	}
	return &res
}

// preparePromptRules 把「顶部 → 提示词规则」写进同一个约定文件。
//
// 为什么要单独一步而不是合并进 prepareKeepAlive：
//   - 两者开关独立（关掉会话保持不该删掉用户规则）；
//   - 规则是「每次对话都要生效」的全局约束，与会话保持无关；
//   - 合并会让「只关心规则」的用户被迫接受会话保持协议。
func (s *Server) preparePromptRules(cfg *config.Config, agent config.Agent, dir string) *keepalive.RulesResult {
	if agent.ID == config.ShellAgentID || !cfg.PromptRules.AppliesToCLI() {
		return nil
	}
	res, err := keepalive.PrepareRules(keepalive.RulesOptions{
		Enabled: true,
		WorkDir: dir,
		Text:    cfg.PromptRules.EffectiveText(),
		AgentID: agent.ID,
		Files:   cfg.KeepAlive.Files,
	})
	if err != nil {
		return nil
	}
	return &res
}

// handleKeepAlive 提供会话保持的读取 / 预览 / 立即注入。
//
//	GET  /api/keepalive?dir=&agentId=   读取开关、协议全文、目标文件
//	POST /api/keepalive {dir, agentId}  立即按当前开关对目录注入一次
//
// 为什么要单独一个接口：用户在面板上改完开关，需要「现在就看到效果」，
// 而不是等下一次开终端；也便于 E2E 直接断言注入产物。
func (s *Server) handleKeepAlive(w http.ResponseWriter, r *http.Request) {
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
		agent = config.Agent{ID: agentID, Name: agentID}
	}

	switch r.Method {
	case http.MethodGet:
		targets := keepalive.InstructionFiles(agent.ID, cfg.KeepAlive.Files)
		injected := make([]string, 0, len(targets))
		for _, f := range targets {
			if keepalive.HasBlock(filepath.Join(dir, f)) {
				injected = append(injected, f)
			}
		}
		statePath := filepath.Join(dir, filepath.FromSlash(keepalive.SubDir), keepalive.StateName)
		_, stateErr := os.Stat(statePath)
		// 空切片会序列化成 null（前端 .forEach/.map 直接崩）；
		// 这里统一收敛为 []，与本项目「集合字段永不为 null」的契约一致。
		files := cfg.KeepAlive.Files
		if files == nil {
			files = []string{}
		}
		if targets == nil {
			targets = []string{}
		}
		writeJSON(w, 200, map[string]any{
			"enabled":   cfg.KeepAlive.Enabled,
			"files":     files,
			"prompt":    keepalive.Prompt(Version),
			"version":   keepalive.PromptVersion,
			"panel":     Version,
			"dir":       dir,
			"agentId":   agent.ID,
			"targets":   targets,
			"injected":  injected,
			"statePath": statePath,
			"hasState":  stateErr == nil,
			"subDir":    keepalive.SubDir,
		})

	case http.MethodPost:
		var body struct {
			Dir     string   `json:"dir"`
			AgentID string   `json:"agentId"`
			Files   []string `json:"files"`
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
		files := body.Files
		if len(files) == 0 {
			files = cfg.KeepAlive.Files
		}
		res, err := keepalive.Prepare(keepalive.Options{
			Enabled:      cfg.KeepAlive.Enabled,
			WorkDir:      dir,
			PanelVersion: Version,
			AgentID:      agent.ID,
			AgentName:    agent.Name,
			Files:        files,
		})
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		s.auditReq(r, "keepalive.inject", dir, map[string]any{
			"enabled": res.Enabled, "files": res.Files, "resumed": res.Resumed,
		}, "ok", 0)
		// 同上：POST 返回的 files 也可能是 nil（关闭时不会写任何文件）
		filesOut := res.Files
		if filesOut == nil {
			filesOut = []string{}
		}
		writeJSON(w, 200, map[string]any{
			"ok": true, "enabled": res.Enabled, "files": filesOut,
			"resumed": res.Resumed, "header": res.Header(),
			"promptFp": res.PromptFP, "version": res.PromptVer,
			"statePath": res.StateAt, "dir": res.Dir,
		})

	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}
