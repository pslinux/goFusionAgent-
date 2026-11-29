package agents

import (
	"strings"
	"testing"

	"fusionagent/internal/config"
)

func newSvc() *Service {
	cfg := config.Default()
	return New(cfg)
}

// 空 ID 必须给出可自查的错误，而不是笼统失败。
// 前端曾因纯中文名推导出空 ID，只看到 400。
func TestUpsertRejectsEmptyIDWithHint(t *testing.T) {
	s := newSvc()
	err := s.Upsert(config.Agent{ID: "   ", Name: "审计临时", Command: "echo"})
	if err == nil {
		t.Fatal("expected error for empty id")
	}
	if !strings.Contains(err.Error(), "不能为空") {
		t.Fatalf("error should mention empty id, got %q", err.Error())
	}
}

// ID 只允许安全字符：中文/空格/斜杠会让 URL 编码与查找出问题
func TestUpsertRejectsUnsafeID(t *testing.T) {
	s := newSvc()
	for _, id := range []string{"带中文", "a b", "a/b", "a\\b", "a:b", "a?b"} {
		if err := s.Upsert(config.Agent{ID: id, Name: id, Command: "echo"}); err == nil {
			t.Errorf("id %q should be rejected", id)
		}
	}
}

// 合法 ID 可正常新增与更新，且空名称会回填为 ID
func TestUpsertAcceptsSafeIDAndFillsName(t *testing.T) {
	s := newSvc()
	before := len(s.List())

	if err := s.Upsert(config.Agent{ID: "my_agent-1", Command: "echo"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if len(s.List()) != before+1 {
		t.Fatalf("agent not appended: %d → %d", before, len(s.List()))
	}
	a, ok := s.Get("my_agent-1")
	if !ok {
		t.Fatal("agent not found")
	}
	if a.Name != "my_agent-1" {
		t.Errorf("empty name should default to id, got %q", a.Name)
	}

	// 更新同名 ID 不应新增
	if err := s.Upsert(config.Agent{ID: "my_agent-1", Name: "改名", Command: "echo hi"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(s.List()) != before+1 {
		t.Fatalf("update should not append: %d", len(s.List()))
	}
	a, _ = s.Get("my_agent-1")
	if a.Name != "改名" || a.Command != "echo hi" {
		t.Errorf("update not applied: %+v", a)
	}
}

// 内置 Agent 通过 Upsert 修改时保留内置标记（保证仍不可删除）
func TestUpsertKeepsBuiltinFlag(t *testing.T) {
	s := newSvc()
	if err := s.Upsert(config.Agent{ID: "claude-code", Name: "Claude Code", Command: "claude --yolo", Builtin: false}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	a, _ := s.Get("claude-code")
	if !a.Builtin {
		t.Error("builtin flag lost after upsert")
	}
	if err := s.Delete("claude-code"); err == nil {
		t.Error("builtin agent should not be deletable")
	}
}

func TestValidID(t *testing.T) {
	valid := []string{"a", "abc", "a-b", "a_b", "Agent1", "x-y_z9"}
	invalid := []string{"", "a b", "中文", "a/b", "a.b", "a:b", "a@b"}
	for _, id := range valid {
		if !validID(id) {
			t.Errorf("%q should be valid", id)
		}
	}
	for _, id := range invalid {
		if validID(id) {
			t.Errorf("%q should be invalid", id)
		}
	}
}
