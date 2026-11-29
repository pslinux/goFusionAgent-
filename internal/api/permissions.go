package api

import (
	"net/http"
	"strings"

	"fusionagent/internal/agents"
	"fusionagent/internal/config"
)

// 权限策略相关的面板接口。
//
//	GET  /api/permissions   当前策略 + 每个 Agent 会得到的启动参数 + 覆盖情况
//	POST /api/permissions   更新策略 {mode, allowDestructive, syncToExternal}
//
// 为什么需要一个「预览」接口而不是只做保存：
//   用户改完设置后最关心的是「到底还问不问」。而不同 Agent 的实现方式不同
//   （内置 Agent 走 mode、外部 CLI 走各自的 flag、有的 CLI 根本没有这个参数），
//   只回一个 {ok:true} 等于让他自己去试。这里把「每个 Agent 会怎样」直接列出来。

// permissionModeOption 是面板对外暴露的一档权限策略。
type permissionModeOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Desc string `json:"desc"`
	// Asks 表示「这一档仍会向你确认」（用于界面加粗提示）
	Asks bool `json:"asks"`
	// NeedsDestructive 表示「要真正不再问，还需打开 allowDestructive」
	NeedsDestructive bool `json:"needsDestructive"`
}

// PermissionModes 返回面板支持的权限档位（顺序即界面顺序，保守在前）。
//
// 与 agentcore.ModeList 的关系：那边是「内置 Agent 的执行模式」，
// 这里是「面板的产品语言」。多出来的 full 档就是「完全允许」，
// 它落到内置 Agent 时映射为 yolo（详见 agentcoreModeForPermissions）。
func PermissionModes() []permissionModeOption {
	return []permissionModeOption{
		{ID: "default", Name: "默认（每次确认）", Desc: "写文件、执行命令都先问你", Asks: true},
		{ID: "accept-edits", Name: "接受编辑", Desc: "自动保存文件改动，执行命令仍会问", Asks: true},
		{ID: "auto", Name: "自动", Desc: "只读命令与文件编辑自动放行，其它仍会问", Asks: true},
		{ID: "plan", Name: "计划（只读）", Desc: "只出方案，不改文件不执行命令", Asks: false},
		{
			ID: "full", Name: "完全允许（不再确认）",
			Desc:             "所有工具调用直接执行，不再弹出任何确认",
			Asks:             false,
			NeedsDestructive: true,
		},
	}
}

// handlePermissions 读/写全局 Agent 权限策略。
func (s *Server) handlePermissions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.writePermissions(w, nil)
	case http.MethodPost, http.MethodPut:
		var body struct {
			Mode             *string `json:"mode"`
			AllowDestructive *bool   `json:"allowDestructive"`
			SyncToExternal   *bool   `json:"syncToExternal"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "请求体解析失败：" + err.Error()})
			return
		}
		cfg := s.store.Get()
		// 用指针区分「没传」与「传了 false」：否则前端只想改 mode 时，
		// 会把 allowDestructive / syncToExternal 一起改成零值（这类静默覆盖踩过多次）。
		if body.Mode != nil {
			p := config.Permissions{Mode: *body.Mode, AllowDestructive: cfg.Permissions.AllowDestructive, SyncToExternal: cfg.Permissions.SyncToExternal}
			p.Normalize()
			if strings.TrimSpace(*body.Mode) != "" && p.Mode == "default" && !equalFoldTrim(*body.Mode, "default") {
				writeJSON(w, 400, map[string]any{
					"error": "未知权限档位：" + *body.Mode + "（可选 default / accept-edits / auto / plan / full）",
				})
				return
			}
			cfg.Permissions.Mode = p.Mode
		}
		if body.AllowDestructive != nil {
			cfg.Permissions.AllowDestructive = *body.AllowDestructive
		}
		if body.SyncToExternal != nil {
			cfg.Permissions.SyncToExternal = *body.SyncToExternal
		}
		if err := s.store.Save(); err != nil {
			writeJSON(w, 500, map[string]any{"error": "保存失败：" + err.Error()})
			return
		}
		s.auditReq(r, "permissions.update", cfg.Permissions.Mode, map[string]any{
			"allowDestructive": cfg.Permissions.AllowDestructive,
			"syncToExternal":   cfg.Permissions.SyncToExternal,
		}, "ok", 0)
		// 保存后直接把「现在的实际效果」回给前端，省掉一次往返
		s.writePermissions(w, nil)
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

// writePermissions 输出现行策略与逐 Agent 的生效情况。
func (s *Server) writePermissions(w http.ResponseWriter, extra map[string]any) {
	cfg := s.store.Get()
	p := cfg.Permissions

	type agentEffect struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Command string `json:"command"`
		// Args 最终追加的权限参数（空 = 这个 Agent 不跟随全局设置）
		Args string `json:"args"`
		// Note 为空表示已跟随；有值说明为什么没跟随
		Note string `json:"note,omitempty"`
		// Builtin 表示是面板自带的（内置 Agent 走 mode，不是追加 flag）
		Builtin bool `json:"builtin"`
	}
	effects := make([]agentEffect, 0, len(cfg.Agents))
	for _, a := range cfg.Agents {
		e := agentEffect{ID: a.ID, Name: a.Name, Command: a.Command, Builtin: a.Builtin}
		if a.Command == config.SelfCommand {
			// 内置 Agent 的能力由 mode 承载，不拼参数
			e.Args = ""
			e.Note = ""
			if p.IsFullAccess() && !p.AllowDestructive {
				e.Note = "完全允许模式下，高危命令（如 rm -rf /）仍会确认；如需全部放行请打开「连高危命令也放行」"
			}
		} else {
			e.Args = agents.PermissionArgs(a.ID, a.Args, p)
			e.Note = agents.PermissionHint(a.ID, p)
		}
		effects = append(effects, e)
	}

	out := map[string]any{
		"ok":               true,
		"mode":             p.Mode,
		"modes":            PermissionModes(),
		"allowDestructive": p.AllowDestructive,
		"syncToExternal":   p.SyncToExternal,
		// fullySilent：是否真的「一条确认都不会再弹」
		"fullySilent": p.IsFullAccess() && p.AllowDestructive,
		"agents":      effects,
	}
	if p.IsFullAccess() && !p.AllowDestructive {
		out["warning"] = "已开启「完全允许」，但高危命令仍会单独确认（这是刻意的安全边界）。要连它一起放行，请同时打开「连高危命令也放行」。"
	}
	for k, v := range extra {
		out[k] = v
	}
	writeJSON(w, 200, out)
}

func equalFoldTrim(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}
