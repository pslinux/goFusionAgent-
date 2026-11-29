package agents

import (
	"testing"

	"fusionagent/internal/config"
)

func TestListBuiltinCount(t *testing.T) {
	cfg := config.Default()
	s := New(cfg)
	// 内置 Agent 数量随版本增长：v1=11 外部、v2 加 fusion、v2.1 加 Antigravity、
	// v2.4 加 Antigravity 免 Google 登录变体。这里以 config.Default() 为准，
	// 避免每加一个内置 Agent 就要改数字（写死数字 = 假红制造机，见 D-115）。
	want := len(config.Default().Agents)
	if len(s.List()) != want {
		t.Fatalf("expected %d builtin agents, got %d", want, len(s.List()))
	}
	// fusion 必须存在且是默认 Agent
	if _, ok := s.Get("fusion"); !ok {
		t.Fatal("内置自研 Agent fusion 缺失")
	}
	if cfg.DefaultAgentID != "fusion" {
		t.Fatalf("默认 Agent 应为 fusion，实际 %q", cfg.DefaultAgentID)
	}
}

func TestResolveByDir(t *testing.T) {
	cfg := config.Default()
	s := New(cfg)
	tree := []config.TreeNode{
		{Path: "D:/proj/backend", AgentID: "codex", Agent: "Codex", Model: "gpt-4o"},
	}
	a, ok := s.Resolve("D:/proj/backend/sub", tree)
	if !ok || a.ID != "codex" {
		t.Fatalf("expected codex, got %v ok=%v", a, ok)
	}
}

func TestResolveDeepestPrefix(t *testing.T) {
	cfg := config.Default()
	s := New(cfg)
	tree := []config.TreeNode{
		{Path: "D:/proj", AgentID: "codex"},
		{Path: "D:/proj/frontend", AgentID: "claude-code"},
	}
	a, _ := s.Resolve("D:/proj/frontend/src", tree)
	if a.ID != "claude-code" {
		t.Fatalf("expected claude-code (deepest), got %s", a.ID)
	}
}

func TestResolveDefaultWhenNoBinding(t *testing.T) {
	cfg := config.Default()
	s := New(cfg)
	a, ok := s.Resolve("D:/elsewhere", nil)
	if !ok {
		t.Fatalf("expected a default agent")
	}
	if !a.Builtin {
		t.Fatalf("expected builtin default")
	}
}

func TestCannotDeleteBuiltin(t *testing.T) {
	cfg := config.Default()
	s := New(cfg)
	if err := s.Delete("codex"); err == nil {
		t.Fatalf("expected error deleting builtin")
	}
}
