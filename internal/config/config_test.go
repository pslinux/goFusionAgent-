package config

import "testing"

// 发布包里的脱敏模板 agents: [] 必须能自动补全内置清单，
// 否则全新安装看不到任何外部 Agent（真实踩过）。
func TestNormalizeFillsEmptyAgents(t *testing.T) {
	c := &Config{Agents: nil}
	c.Normalize()

	want := len(Default().Agents)
	if len(c.Agents) != want {
		t.Fatalf("空 Agent 列表应补全为 %d 个内置，实际 %d", want, len(c.Agents))
	}
	hasFusion := false
	for _, a := range c.Agents {
		if a.ID == "fusion" {
			hasFusion = true
		}
	}
	if !hasFusion {
		t.Fatal("补全后应包含内置 fusion")
	}
	if c.DefaultAgentID != "fusion" {
		t.Errorf("默认 Agent 应为 fusion，实际 %q", c.DefaultAgentID)
	}
}

// 已有 Agent 时不应被内置清单覆盖（用户可能刻意只保留几个）。
func TestNormalizeKeepsUserAgentList(t *testing.T) {
	c := &Config{Agents: []Agent{{ID: "only-one", Name: "Only", Command: "x"}}}
	c.Normalize()
	// 用户 1 个 + 补齐全部缺失的内置 Agent
	want := 1 + len(Default().Agents)
	if len(c.Agents) != want {
		t.Fatalf("应为 1 + %d = %d 个，实际 %d", len(Default().Agents), want, len(c.Agents))
	}
	found := false
	for _, a := range c.Agents {
		if a.ID == "only-one" {
			found = true
		}
	}
	if !found {
		t.Fatal("用户 Agent 被覆盖")
	}
	// 用户的自定义 Agent 不能被改成内置
	for _, a := range c.Agents {
		if a.ID == "only-one" && a.Builtin {
			t.Error("用户 Agent 被误标为内置")
		}
	}
}

// 新增字段的默认值必须补齐（发布包模板可能缺字段）。
func TestNormalizeFillsNewFields(t *testing.T) {
	c := &Config{}
	c.Normalize()
	if c.ExportsDir == "" {
		t.Error("ExportsDir 未补默认值")
	}
	if c.DataDir == "" {
		t.Error("DataDir 未补默认值")
	}
	if c.Auth.SessionHours <= 0 {
		t.Error("Auth.SessionHours 未补默认值")
	}
	if c.Auth.Issuer == "" {
		t.Error("Auth.Issuer 未补默认值")
	}
	if c.Version != CurrentVersion {
		t.Errorf("Version 应为 %d，实际 %d", CurrentVersion, c.Version)
	}
}

// 老配置（v2.1 及之前默认免登录）应一次性迁移为「要求登录」。
func TestNormalizeMigratesToRequireLogin(t *testing.T) {
	c := &Config{}
	c.Auth.Enabled = false
	c.Auth.LocalBypass = true
	c.Normalize()
	if !c.Auth.Enabled {
		t.Error("旧默认配置应迁移为启用登录")
	}
	if c.Auth.LocalBypass {
		t.Error("旧默认配置应关闭本机免登录")
	}
	if !c.Auth.PromptLoginMigrated {
		t.Error("应记录迁移标记，避免反复覆盖用户选择")
	}

	// 二次 Normalize 不应再次改动（用户可能刻意关掉）
	c.Auth.Enabled = false
	c.Auth.LocalBypass = true
	c2 := c
	c2.Normalize()
	if c2.Auth.Enabled {
		t.Error("用户刻意关闭后被再次改回，说明迁移不是一次性的")
	}
}

// Default 配置必须是可直接使用的（默认 Agent 存在、监听仅本机）。
func TestDefaultIsUsable(t *testing.T) {
	d := Default()
	if d.DefaultAgentID != "fusion" {
		t.Errorf("默认 Agent 应为 fusion，实际 %q", d.DefaultAgentID)
	}
	if d.Listen != "127.0.0.1:8890" {
		t.Errorf("默认应只监听本机，实际 %q", d.Listen)
	}
	// v6：默认要求登录（用户明确要求「打开页面首先需要登录」）
	if !d.Auth.Enabled {
		t.Error("默认应启用登录")
	}
	if d.Auth.LocalBypass {
		t.Error("默认不应开启本机免登录（否则本机打开页面不需要登录）")
	}
	if d.ExportsDir == "" || d.DataDir == "" {
		t.Error("导出/数据目录应有默认值")
	}
	// 内置 Agent 的 ID 唯一
	seen := map[string]bool{}
	for _, a := range d.Agents {
		if seen[a.ID] {
			t.Errorf("Agent ID 重复: %s", a.ID)
		}
		seen[a.ID] = true
	}
}
