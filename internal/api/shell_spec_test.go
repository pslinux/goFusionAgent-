package api

import (
	"testing"

	"fusionagent/internal/config"
)

// 选择「纯 Shell」时应启动平台默认 shell，而不是任何 Agent 命令。
func TestBuildTerminalSpecShellAgent(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, nil)

	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", config.ShellAgentID))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Command != "" {
		t.Fatalf("shell spec should have empty Command, got %q", spec.Command)
	}
	if spec.AgentID != config.ShellAgentID {
		t.Fatalf("agentId = %q", spec.AgentID)
	}
	if spec.AgentName != "Shell" {
		t.Fatalf("agentName = %q", spec.AgentName)
	}
	if len(spec.Env) != 0 {
		t.Fatalf("shell should not inject gateway env, got %v", spec.Env)
	}
	if spec.Cols <= 0 || spec.Rows <= 0 {
		t.Fatalf("terminal size not set: %+v", spec)
	}
}

// 纯 Shell 不受目录绑定影响（绑定了 Agent 也仍应开 shell）。
func TestBuildTerminalSpecShellIgnoresBinding(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Tree = []config.TreeNode{{Path: root, AgentID: "claude-code", Model: "claude-sonnet-4-20250514", Provider: "anthropic"}}
	})
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", config.ShellAgentID))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.AgentID != config.ShellAgentID || spec.Model != "" || spec.Provider != "" {
		t.Fatalf("shell should bypass binding: %+v", spec)
	}
}
