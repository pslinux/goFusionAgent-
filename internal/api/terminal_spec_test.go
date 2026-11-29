package api

import (
	"path/filepath"
	"testing"

	"fusionagent/internal/config"
)

// 显式指定 Agent 时不应继承其他 Agent 的目录绑定模型，
// 否则横幅与网关会显示/路由到错误模型（实测：选 Codex 却显示 claude-sonnet）。
func TestBuildTerminalSpecExplicitAgentIgnoresForeignBinding(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Tree = []config.TreeNode{{
			Path:     root,
			AgentID:  "claude-code",
			Agent:    "Claude Code",
			Model:    "claude-sonnet-4-20250514",
			Provider: "anthropic",
		}}
	})

	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "codex"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.AgentID != "codex" {
		t.Fatalf("agent = %s", spec.AgentID)
	}
	if spec.Model != "gpt-4o" {
		t.Fatalf("explicit agent should use its own model, got %q", spec.Model)
	}
	if spec.Provider != "openai" {
		t.Fatalf("explicit agent should use its own provider, got %q", spec.Provider)
	}

	// 未指定 Agent 时仍按目录绑定解析（继承行为保留）
	spec, err = srv.buildTerminalSpec("t2", urlValues("dir", root))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.AgentID != "claude-code" || spec.Model != "claude-sonnet-4-20250514" || spec.Provider != "anthropic" {
		t.Fatalf("binding not inherited: %+v", spec)
	}
}

// 同一 Agent 的目录绑定仍应生效（模型/提供方可按目录覆盖）
func TestBuildTerminalSpecSameAgentKeepsNodeOverrides(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Tree = []config.TreeNode{{
			Path:     root,
			AgentID:  "claude-code",
			Agent:    "Claude Code",
			Model:    "claude-opus-4-20250514",
			Provider: "anthropic",
		}}
	})
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "claude-code"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Model != "claude-opus-4-20250514" || spec.Provider != "anthropic" {
		t.Fatalf("node override lost: %+v", spec)
	}
}

// 提供方按模型校正：模型属于别的提供方时，不能带着错误协议去路由
func TestBuildTerminalSpecCorrectsProviderByModel(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Tree = []config.TreeNode{{Path: root, AgentID: "hermes", Agent: "Hermes", Provider: "anthropic"}}
	})
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "model", "gpt-4o-mini"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Provider != "openai" {
		t.Fatalf("provider should follow model, got %q", spec.Provider)
	}
	if spec.Model != "gpt-4o-mini" {
		t.Fatalf("model = %q", spec.Model)
	}
}

func TestProviderForModel(t *testing.T) {
	cfg := config.Default()
	cases := map[string]string{
		"gpt-4o":                   "openai",
		"claude-sonnet-4-20250514": "anthropic",
		"gemini-2.5-pro":           "google",
		"google/gemini-2.5-flash":  "google",
		"moonshot/kimi-k2":         "moonshot",
		"unknown-model":            "",
		"":                         "",
	}
	for model, want := range cases {
		if got := providerForModel(cfg, model); got != want {
			t.Errorf("providerForModel(%q) = %q want %q", model, got, want)
		}
	}
	// 禁用的提供方不参与反查（xai 默认 enabled=false）
	if got := providerForModel(cfg, "grok-4"); got != "" {
		t.Errorf("disabled provider should be ignored, got %q", got)
	}
}

func TestProviderServesModel(t *testing.T) {
	cfg := config.Default()
	if !providerServesModel(cfg, "openai", "gpt-4o") {
		t.Error("openai should serve gpt-4o")
	}
	if providerServesModel(cfg, "openai", "claude-sonnet-4-20250514") {
		t.Error("openai should not serve claude model")
	}
	if providerServesModel(cfg, "nope", "gpt-4o") {
		t.Error("unknown provider should not serve anything")
	}
}

// 目录绑定路径在 Windows 与 Unix 下都要能正确解析
func TestBuildTerminalSpecCleanDir(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, nil)
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", filepath.Join(root, ".", ""), "agentId", "codex"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Dir != filepath.Clean(root) {
		t.Fatalf("dir not cleaned: %q", spec.Dir)
	}
}
