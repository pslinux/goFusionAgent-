package keepalive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 注入必须「无损」：用户已有的指令文件正文一字不动，只多一个托管区块。
func TestPreparePreservesUserContent(t *testing.T) {
	dir := t.TempDir()
	original := "# 我的项目\n\n这是用户自己写的说明，不能被改。\n"
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Prepare(Options{Enabled: true, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "codex"})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if !res.Enabled || res.PromptFP == "" {
		t.Fatalf("结果不完整: %+v", res)
	}

	got, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	text := string(got)
	if !strings.Contains(text, "这是用户自己写的说明") {
		t.Fatalf("用户正文被破坏:\n%s", text)
	}
	if !strings.Contains(text, BlockStart) || !strings.Contains(text, BlockEnd) {
		t.Fatalf("缺少托管区块:\n%s", text)
	}
	if strings.Count(text, BlockStart) != 1 {
		t.Fatalf("区块重复:\n%s", text)
	}
}

// 重复开终端（同一目录多次注入）必须幂等：区块只有一份，状态文件不被重置。
func TestPrepareIsIdempotentAndKeepsState(t *testing.T) {
	dir := t.TempDir()
	first, err := Prepare(Options{Enabled: true, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "fusion"})
	if err != nil {
		t.Fatalf("prepare#1: %v", err)
	}
	if first.Resumed {
		t.Fatal("首次注入不应判定为续接")
	}

	// 模拟 Agent 写了自己的进度
	statePath := filepath.Join(dir, filepath.FromSlash(SubDir), StateName)
	progress := "# 会话状态\n\n## 下一步\n\n- 继续改 Keepalive 注入\n\n## 已完成\n\n- 已接入面板\n"
	if err := os.WriteFile(statePath, []byte(progress), 0o644); err != nil {
		t.Fatal(err)
	}

	second, err := Prepare(Options{Enabled: true, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "fusion"})
	if err != nil {
		t.Fatalf("prepare#2: %v", err)
	}
	if !second.Resumed {
		t.Fatal("已有进度时应判定为续接（可直接拉起会话）")
	}
	got, _ := os.ReadFile(statePath)
	if !strings.Contains(string(got), "继续改 Keepalive 注入") {
		t.Fatalf("状态文件被覆盖，续接能力丢失:\n%s", got)
	}
	text, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if strings.Count(string(text), BlockStart) != 1 {
		t.Fatalf("重复注入产生了多个区块:\n%s", text)
	}
}

// 关闭开关必须能彻底清理托管区块，且不伤用户正文。
func TestDisabledRemovesBlock(t *testing.T) {
	dir := t.TempDir()
	user := "# 项目说明\n\n保留我。\n"
	if err := os.WriteFile(filepath.Join(dir, "GEMINI.md"), []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(Options{Enabled: true, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "gemini-cli"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "GEMINI.md")
	if !HasBlock(file) {
		t.Fatal("注入后应有区块")
	}

	res, err := Prepare(Options{Enabled: false, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "gemini-cli"})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if res.Enabled {
		t.Fatal("关闭后 enabled 应为 false")
	}
	if HasBlock(file) {
		t.Fatal("关闭后区块应被移除")
	}
	got, _ := os.ReadFile(file)
	if !strings.Contains(string(got), "保留我。") {
		t.Fatalf("清理伤到了用户正文:\n%s", got)
	}
}

// 只由托管区块构成的文件，关闭后应删除而不是留一个空文件。
func TestDisabledDeletesBlockOnlyFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := Prepare(Options{Enabled: true, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "CLAUDE.md")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("应先创建 CLAUDE.md: %v", err)
	}
	if _, err := Prepare(Options{Enabled: false, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("纯托管文件应被删除，实际 err=%v", err)
	}
}

// 协议内容必须覆盖「长会话能力」的要点，否则注入等于没注入。
func TestPromptCoversRequiredPoints(t *testing.T) {
	p := Prompt("2.7.0")
	for _, want := range []string{"STATE.md", "TASK-", "SNAP-", "VER-", "FP-", "REV", "不要重头开始", "覆盖写", PromptVersion} {
		if !strings.Contains(p, want) {
			t.Errorf("协议缺少关键点 %q", want)
		}
	}
	// 一行版必须不破坏内容（环境变量里用 \n 表示换行）
	line := oneLine(p)
	if strings.Contains(line, "\n") {
		t.Error("环境变量版不应含真实换行")
	}
	if !strings.Contains(line, "STATE.md") {
		t.Error("环境变量版丢失内容")
	}
}

// 不同 Agent 写不同的约定文件——写错文件等于没注入。
func TestInstructionFilesPerAgent(t *testing.T) {
	cases := map[string]string{
		"claude-code":  "CLAUDE.md",
		"hermes":       "CLAUDE.md",
		"gemini-cli":   "GEMINI.md",
		"codex":        "AGENTS.md",
		"fusion":       "AGENTS.md",
		"opencode":     "AGENTS.md",
		"unknown-tool": "AGENTS.md",
	}
	for agent, want := range cases {
		got := InstructionFiles(agent, nil)
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s → %v，期望 %s", agent, got, want)
		}
	}
	// 显式覆盖优先
	if got := InstructionFiles("codex", []string{"MY.md"}); len(got) != 1 || got[0] != "MY.md" {
		t.Errorf("覆盖无效: %v", got)
	}
}
