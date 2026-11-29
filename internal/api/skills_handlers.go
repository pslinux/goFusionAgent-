package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"fusionagent/internal/agentcore"
)

// handleSkills 列出技能（面板「技能」页）与可导入来源。
//
//	GET  /api/skills?dir=&agentId=       当前目录可见的技能
//	GET  /api/skills/import-sources      各来源是否存在、各有多少个技能
//	POST /api/skills/import {source}     导入（source = claude/gemini/codex/copilot/vscode/codebuddy/dir:<路径>/all）
func (s *Server) handleSkills(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		dir := strings.TrimSpace(q.Get("dir"))
		if dir == "" {
			dir, _ = os.Getwd()
		}
		settings := s.agentSettingsFromPanel(q.Get("model"), dir)
		set := agentcore.LoadSkills(dir, settings)
		items := make([]map[string]any, 0, len(set.Items))
		for _, it := range set.Items {
			items = append(items, map[string]any{
				"name": it.Name, "description": it.Description,
				"path": it.Path, "source": it.Source,
			})
		}
		writeJSON(w, 200, map[string]any{
			"items": items, "total": len(items), "dir": dir,
			"roots": []string{
				"<项目>/.fusion/skills/<名>/SKILL.md",
				"~/.fusion/skills/<名>/SKILL.md",
				"插件：~/.fusion/plugins/<名>/skills/<名>/SKILL.md",
			},
		})
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

// handleSkillImport 处理「列出可导入技能」与「按选择导入」。
//
//	GET  /api/skills/import-sources     各来源是否存在、各有多少个技能
//	POST /api/skills/import {source, names[]}
//	     names 为空表示该来源全部（CLI 语义）；面板会先列出来让用户勾选
func (s *Server) handleSkillImport(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"sources": agentcore.SkillImportSources()})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	var body struct {
		Source string   `json:"source"`
		Names  []string `json:"names"`
		// List=true 时只列不导（面板二次确认用）
		List bool `json:"list"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	src := strings.TrimSpace(body.Source)
	if src == "" {
		src = "all"
	}

	if body.List {
		items, err := agentcore.ListImportableSkills(src)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		if items == nil {
			items = []agentcore.ImportableSkill{}
		}
		writeJSON(w, 200, map[string]any{"source": src, "items": items, "total": len(items)})
		return
	}

	imported, skipped, err := agentcore.ImportPluginsSelected(src, body.Names)
	if err != nil {
		s.auditReq(r, "skills.import", src, nil, "fail", 0)
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	// 空切片会序列化成 null，前端 .length/.includes 直接崩；
	// 与本项目其它接口一致，统一收敛为 []。
	if imported == nil {
		imported = []string{}
	}
	if skipped == nil {
		skipped = []string{}
	}
	s.auditReq(r, "skills.import", src, map[string]any{
		"imported": len(imported), "skipped": len(skipped), "requested": len(body.Names),
	}, "ok", 0)
	writeJSON(w, 200, map[string]any{
		"ok": true, "source": src,
		"imported": imported, "skipped": skipped,
		"count": len(imported),
		"note":  "导入的技能以插件形式安装在 ~/.fusion/plugins；同名已存在时跳过，不覆盖",
	})
}
