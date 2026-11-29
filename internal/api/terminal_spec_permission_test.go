package api

import (
	"net/url"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// buildTerminalSpec 是「用户点开会话时真实执行的命令」的唯一来源。
// 权限设置改得对不对，最终都要落到这里，所以单独钉住。

func specTestServer(t *testing.T, mode string, allowDestructive bool) (*Server, string) {
	t.Helper()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Permissions.Mode = mode
		c.Permissions.AllowDestructive = allowDestructive
		c.Permissions.SyncToExternal = true
	})
	dir := t.TempDir()
	cfg := srv.store.Get()
	cfg.Agents = []config.Agent{
		{ID: "claude-code", Name: "Claude Code", Command: "claude"},
		{ID: "codex", Name: "Codex", Command: "codex"},
		{ID: "kimi-code", Name: "Kimi", Command: "kimi"},
		{ID: "opencode", Name: "OpenCode", Command: "opencode"},
		{ID: "fusion", Name: "Fusion", Command: config.SelfCommand, Builtin: true},
	}
	cfg.Tree = []config.TreeNode{{Path: dir, AgentID: "claude-code", Agent: "Claude Code"}}
	cfg.Gateway.Providers = []config.Provider{{
		ID: "p1", Name: "p1", BaseURL: "http://127.0.0.1:1", Enabled: true, Models: []string{"m1"},
	}}
	cfg.Gateway.Default = "p1"
	if err := srv.store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	return srv, dir
}

func specFor(t *testing.T, srv *Server, dir, agentID string) (string, string) {
	t.Helper()
	q := url.Values{}
	q.Set("dir", dir)
	q.Set("agentId", agentID)
	spec, err := srv.buildTerminalSpec("t1", q)
	if err != nil {
		t.Fatalf("buildTerminalSpec: %v", err)
	}
	return spec.Command, spec.Args
}

func TestTerminalSpecAppliesPermissionArgs(t *testing.T) {
	srv, dir := specTestServer(t, "full", true)
	cmd, args := specFor(t, srv, dir, "claude-code")
	if cmd != "claude" {
		t.Errorf("命令应为 claude，实际 %q", cmd)
	}
	if !strings.Contains(args, "bypassPermissions") {
		t.Errorf("全放行下 claude 应带 bypassPermissions，实际 %q", args)
	}
	if _, a := specFor(t, srv, dir, "codex"); !strings.Contains(a, "dangerously") {
		t.Errorf("全放行下 codex 应带 dangerously-bypass，实际 %q", a)
	}
	// kimi 的档位语义相反，必须用 --auto（不是 --yolo）
	if _, a := specFor(t, srv, dir, "kimi-code"); a != "--auto" {
		t.Errorf("全放行下 kimi 应为 --auto，实际 %q", a)
	}
	// 没有参数可加的 CLI 保持原样（不猜）
	if _, a := specFor(t, srv, dir, "opencode"); a != "" {
		t.Errorf("opencode 不该被追加参数，实际 %q", a)
	}
}

func TestTerminalSpecDefaultModeAddsNothing(t *testing.T) {
	srv, dir := specTestServer(t, "default", false)
	for _, id := range []string{"claude-code", "codex", "kimi-code", "opencode"} {
		if _, a := specFor(t, srv, dir, id); a != "" {
			t.Errorf("默认模式下 %s 不该有额外参数，实际 %q", id, a)
		}
	}
}

// 内置 Agent：完全允许必须同时给 --mode yolo 与 --dangerously-skip-permissions。
//
// 只给 --mode yolo 时，runtime.Decide 仍会对高危命令返回 ask——
// 那正是「设了完全允许却还在弹确认」的根因。
func TestTerminalSpecBuiltinFullAccess(t *testing.T) {
	srv, dir := specTestServer(t, "full", true)
	cmd, args := specFor(t, srv, dir, "fusion")
	if cmd == "" {
		t.Fatal("内置 Agent 应指向面板自身可执行文件")
	}
	if !strings.Contains(args, "agent") {
		t.Errorf("内置 Agent 应以 agent 子命令启动，实际 %q", args)
	}
	if !strings.Contains(args, "--mode yolo") {
		t.Errorf("全放行应带 --mode yolo，实际 %q", args)
	}
	if !strings.Contains(args, "--dangerously-skip-permissions") {
		t.Errorf("放开高危时应带 --dangerously-skip-permissions，实际 %q", args)
	}
}

// 只开「完全允许」但不开高危放行：要给 yolo 但**不能**给 skip-permissions。
func TestTerminalSpecBuiltinFullWithoutDestructive(t *testing.T) {
	srv, dir := specTestServer(t, "full", false)
	_, args := specFor(t, srv, dir, "fusion")
	if !strings.Contains(args, "--mode yolo") {
		t.Errorf("应带 --mode yolo，实际 %q", args)
	}
	if strings.Contains(args, "--dangerously-skip-permissions") {
		t.Errorf("未放开高危时不该带 skip-permissions，实际 %q", args)
	}
}

// 用户自己写了参数时不能被覆盖或重复。
func TestTerminalSpecRespectsUserArgs(t *testing.T) {
	srv, _ := specTestServer(t, "full", true)
	cfg := srv.store.Get()
	for i := range cfg.Agents {
		if cfg.Agents[i].ID == "claude-code" {
			cfg.Agents[i].Args = "--permission-mode manual"
		}
	}
	if err := srv.store.Save(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg = srv.store.Get()
	cfg.Tree = []config.TreeNode{{Path: dir, AgentID: "claude-code", Agent: "Claude Code"}}
	_ = srv.store.Save()

	_, args := specFor(t, srv, dir, "claude-code")
	if args != "--permission-mode manual" {
		t.Errorf("用户参数应原样保留且不被追加，实际 %q", args)
	}
}