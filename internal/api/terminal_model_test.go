package api

import (
	"strings"
	"testing"

	"fusionagent/internal/config"
)

func joinEnv(list []string) string { return strings.Join(list, "\n") }

func containsLine(text, want string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l == want {
			return true
		}
	}
	return false
}

// 单一模型上游：注入给 CLI 的模型名必须是上游真实模型，
// 否则 Claude Code 这类 CLI 会在本地校验阶段就拒绝启动（实测直接 exited）。
func TestBuildTerminalSpecMapsModelToSingleModelProvider(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "qhbig", Name: "qhbig", BaseURL: "https://x/v1",
			APIKey: "k", Models: []string{"deepseek-v4-flash"},
			Enabled: true, Protocol: "both", AuthStyle: "bearer",
		}}
		c.Gateway.Default = "qhbig"
		c.Tree = []config.TreeNode{{
			Path: root, AgentID: "claude-code", Agent: "Claude Code",
			Model: "claude-sonnet-4-20250514", Provider: "qhbig",
		}}
	})

	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Model != "deepseek-v4-flash" {
		t.Fatalf("model should be mapped to upstream model, got %q", spec.Model)
	}

	// 注入的环境变量必须同步使用映射后的模型，否则 CLI 仍会按旧名请求
	env := joinEnv(spec.Env)
	for _, want := range []string{
		"ANTHROPIC_MODEL=deepseek-v4-flash",
		"ANTHROPIC_DEFAULT_OPUS_MODEL=deepseek-v4-flash",
		"ANTHROPIC_DEFAULT_SONNET_MODEL=deepseek-v4-flash",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL=deepseek-v4-flash",
		"FUSION_AGENT_MODEL=deepseek-v4-flash",
	} {
		if !containsLine(env, want) {
			t.Errorf("env missing %q:\n%s", want, env)
		}
	}
}

// 多模型上游不应改写模型名
func TestBuildTerminalSpecKeepsModelForMultiModelProvider(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.Providers = []config.Provider{{
			ID: "multi", BaseURL: "https://x/v1", APIKey: "k",
			Models: []string{"gpt-4o", "gpt-4o-mini"}, Enabled: true, Protocol: "openai",
		}}
		c.Gateway.Default = "multi"
	})
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "codex", "model", "gpt-4o-mini"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Model != "gpt-4o-mini" {
		t.Fatalf("model should stay, got %q", spec.Model)
	}
}
