package api

import (
	"net/http"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 权限策略的接口契约：这一层最容易出的错是「保存时静默覆盖别的字段」，
// 以及「说了完全允许，但高危命令仍在问却不告诉用户」。

func permTestServer(t *testing.T) (http.Handler, *Server) {
	t.Helper()
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")
	return mux, srv
}

func TestPermissionsDefaultsAreConservative(t *testing.T) {
	mux, _ := permTestServer(t)
	rec := doReq(mux, "GET", "/api/permissions", nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	if body["mode"] != "default" {
		t.Errorf("默认档位应为 default，实际 %v", body["mode"])
	}
	if body["allowDestructive"] != false {
		t.Errorf("默认不放行高危命令，实际 %v", body["allowDestructive"])
	}
	if body["fullySilent"] != false {
		t.Errorf("默认不该是「完全静默」，实际 %v", body["fullySilent"])
	}
	modes, _ := body["modes"].([]any)
	if len(modes) != 5 {
		t.Fatalf("档位数=%d，期望 5（default/accept-edits/auto/plan/full）", len(modes))
	}
	ids := []string{}
	for _, m := range modes {
		ids = append(ids, m.(map[string]any)["id"].(string))
	}
	if strings.Join(ids, ",") != "default,accept-edits,auto,plan,full" {
		t.Errorf("档位顺序不对：%v（保守的应在前）", ids)
	}
}

// 保存只改 mode 时，不能把 allowDestructive / syncToExternal 冲成零值。
func TestPermissionsPartialUpdateKeepsOtherFields(t *testing.T) {
	mux, srv := permTestServer(t)
	rec := doReq(mux, "POST", "/api/permissions", map[string]any{
		"mode": "auto", "allowDestructive": true, "syncToExternal": true,
	})
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(mux, "POST", "/api/permissions", map[string]any{"mode": "full"})
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	cfg := srv.store.Get()
	if cfg.Permissions.Mode != "full" {
		t.Errorf("mode=%q，期望 full", cfg.Permissions.Mode)
	}
	if !cfg.Permissions.AllowDestructive {
		t.Error("只改 mode 时不该把 allowDestructive 冲回 false")
	}
	if !cfg.Permissions.SyncToExternal {
		t.Error("只改 mode 时不该把 syncToExternal 冲回 false")
	}
}

// 完全允许 + 高危放行 = 真的不再问；缺一半必须明确警告。
func TestPermissionsFullAccessNeedsDestructiveForSilence(t *testing.T) {
	mux, _ := permTestServer(t)
	rec := doReq(mux, "POST", "/api/permissions", map[string]any{"mode": "full"})
	body := decodeMap(rec.Body.Bytes())
	if body["fullySilent"] != false {
		t.Error("只开 full 时不该宣称「完全静默」——高危命令仍会问")
	}
	warn, _ := body["warning"].(string)
	if !strings.Contains(warn, "高危") {
		t.Errorf("应提示高危命令仍会确认，实际 %q", warn)
	}
	rec = doReq(mux, "POST", "/api/permissions", map[string]any{"allowDestructive": true})
	body = decodeMap(rec.Body.Bytes())
	if body["fullySilent"] != true {
		t.Error("full + allowDestructive 应达成完全静默")
	}
	if body["warning"] != nil {
		t.Errorf("已完全静默时不该再有警告，实际 %v", body["warning"])
	}
}

func TestPermissionsRejectsUnknownMode(t *testing.T) {
	mux, srv := permTestServer(t)
	rec := doReq(mux, "POST", "/api/permissions", map[string]any{"mode": "definitely-not-a-mode"})
	if rec.Code != 400 {
		t.Fatalf("status=%d，期望 400（不能把错字静默当成 default）", rec.Code)
	}
	msg, _ := decodeMap(rec.Body.Bytes())["error"].(string)
	if !strings.Contains(msg, "未知权限档位") {
		t.Errorf("文案应指出未知档位，实际 %q", msg)
	}
	if srv.store.Get().Permissions.Mode != "default" {
		t.Error("非法请求不该改动已保存的策略")
	}
}

// 逐 Agent 的生效情况：能跟随的给出参数，不能跟随的必须说明原因。
func TestPermissionsAgentEffects(t *testing.T) {
	mux, srv := permTestServer(t)
	cfg := srv.store.Get()
	cfg.Agents = append(cfg.Agents,
		config.Agent{ID: "claude-code", Name: "Claude Code", Command: "claude"},
		config.Agent{ID: "opencode", Name: "OpenCode", Command: "opencode"},
		config.Agent{ID: "fusion", Name: "Fusion", Command: config.SelfCommand, Builtin: true},
	)
	if err := srv.store.Save(); err != nil {
		t.Fatal(err)
	}
	doReq(mux, "POST", "/api/permissions", map[string]any{"mode": "full", "allowDestructive": true})

	rec := doReq(mux, "GET", "/api/permissions", nil)
	body := decodeMap(rec.Body.Bytes())
	rows, _ := body["agents"].([]any)
	if len(rows) == 0 {
		t.Fatal("agents 为空")
	}
	got := map[string]map[string]any{}
	for _, r := range rows {
		m := r.(map[string]any)
		got[m["id"].(string)] = m
	}
	if a := got["claude-code"]; a == nil || a["args"] == "" {
		t.Errorf("claude-code 应获得启动参数，实际 %v", a)
	}
	if a := got["opencode"]; a == nil || a["note"] == "" {
		t.Errorf("opencode 无法跟随，必须给出原因，实际 %v", a)
	}
	if a := got["fusion"]; a == nil || a["note"] != nil {
		t.Errorf("内置 Agent 走 mode（且已放开高危），不该有「无法跟随」的说明，实际 %v", a)
	}
}

// 关掉同步后：外部 CLI 一个参数都不加，并且要能解释为什么。
func TestPermissionsSyncOffExplainsItself(t *testing.T) {
	mux, srv := permTestServer(t)
	cfg := srv.store.Get()
	cfg.Agents = append(cfg.Agents, config.Agent{ID: "claude-code", Name: "Claude Code", Command: "claude"})
	_ = srv.store.Save()
	doReq(mux, "POST", "/api/permissions", map[string]any{"mode": "full", "syncToExternal": false})
	body := decodeMap(doReq(mux, "GET", "/api/permissions", nil).Body.Bytes())
	for _, r := range body["agents"].([]any) {
		m := r.(map[string]any)
		if m["id"] == "claude-code" {
			if m["args"] != "" {
				t.Errorf("关闭同步后不该追加参数，实际 %v", m["args"])
			}
			if note, _ := m["note"].(string); !strings.Contains(note, "关闭") {
				t.Errorf("应说明「已关闭同步」，实际 %q", note)
			}
		}
	}
}

// 旧配置（没有 permissions 段）必须自动补成保守默认，而不是读成「全放行」。
func TestPermissionsLegacyConfigNormalizesToDefault(t *testing.T) {
	var c config.Config
	c.Normalize()
	if c.Permissions.Mode != "default" {
		t.Errorf("旧配置应归一化为 default，实际 %q", c.Permissions.Mode)
	}
	if c.Permissions.AllowDestructive {
		t.Error("旧配置不该被默认放开高危命令")
	}
	if !c.Permissions.SyncToExternal {
		t.Error("旧配置应默认同步到外部 Agent（否则「设置了没反应」）")
	}
}