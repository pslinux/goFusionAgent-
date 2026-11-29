package keepalive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 用户规则必须与「会话保持区块」互不干扰：这是两个独立开关的核心保证。
func TestRulesAndKeepAliveAreIndependent(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(file, []byte("# 项目说明\n\n用户正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 两个都注入
	if _, err := Prepare(Options{Enabled: true, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "fusion"}); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareRules(RulesOptions{Enabled: true, WorkDir: dir, Text: "- 回答用中文", AgentID: "fusion"}); err != nil {
		t.Fatal(err)
	}
	text := readFile(file)
	if !strings.Contains(text, BlockStart) {
		t.Fatal("缺少会话保持区块")
	}
	if !strings.Contains(text, RulesBlockStart) {
		t.Fatal("缺少规则区块")
	}
	if !strings.Contains(text, "用户正文") {
		t.Fatal("用户正文被破坏")
	}

	// 只关会话保持：规则必须还在
	if _, err := Prepare(Options{Enabled: false, WorkDir: dir, PanelVersion: "2.7.0", AgentID: "fusion"}); err != nil {
		t.Fatal(err)
	}
	text = readFile(file)
	if strings.Contains(text, BlockStart) {
		t.Fatal("会话保持区块应被移除")
	}
	if !strings.Contains(text, RulesBlockStart) {
		t.Fatal("关闭会话保持不应连带删掉用户规则")
	}

	// 只关规则：会话保持区块（已关）不受影响，且规则区块消失
	if _, err := PrepareRules(RulesOptions{Enabled: false, WorkDir: dir}); err != nil {
		t.Fatal(err)
	}
	text = readFile(file)
	if strings.Contains(text, RulesBlockStart) {
		t.Fatal("规则区块应被移除")
	}
	if !strings.Contains(text, "用户正文") {
		t.Fatal("清理规则伤到了用户正文")
	}
}

// 规则内容重复注入必须幂等（改一次保存不该产生两段）。
func TestRulesIdempotent(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		if _, err := PrepareRules(RulesOptions{Enabled: true, WorkDir: dir, Text: "- 用中文", AgentID: "codex"}); err != nil {
			t.Fatal(err)
		}
	}
	text := readFile(filepath.Join(dir, "AGENTS.md"))
	if n := strings.Count(text, RulesBlockStart); n != 1 {
		t.Fatalf("规则区块应只有 1 个，实际 %d：\n%s", n, text)
	}
	if text != strings.Replace(text, "- 用中文", "- 用中文", 1) {
		t.Fatal("内容异常")
	}
}

// 规则正文要落到 RULES.md，并给出指纹与字符数（面板要显示）。
func TestRulesFileAndFingerprint(t *testing.T) {
	dir := t.TempDir()
	res, err := PrepareRules(RulesOptions{Enabled: true, WorkDir: dir, Text: "- 先给结论\n- 改动最小", AgentID: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Enabled || res.FP == "" {
		t.Fatalf("结果不完整: %+v", res)
	}
	if res.Chars <= 0 {
		t.Fatalf("字符数应大于 0: %d", res.Chars)
	}
	got := readFile(filepath.Join(dir, filepath.FromSlash(SubDir), RulesName))
	if !strings.Contains(got, "先给结论") {
		t.Fatalf("规则文件内容缺失:\n%s", got)
	}
	// claude-code 应写 CLAUDE.md（不是 AGENTS.md）
	if !strings.Contains(readFile(filepath.Join(dir, "CLAUDE.md")), RulesBlockStart) {
		t.Fatal("CLAUDE.md 未注入")
	}
}

// 环境变量只放标志 + 文件路径，正文不进环境变量（避免换行被截断）。
func TestRulesEnvVars(t *testing.T) {
	res := RulesResult{Enabled: true, File: "/x/RULES.md", Chars: 10}
	env := strings.Join(res.EnvVars(), "\n")
	if !strings.Contains(env, "FUSION_RULES=1") || !strings.Contains(env, "FUSION_RULES_FILE=/x/RULES.md") {
		t.Fatalf("环境变量不对: %s", env)
	}
	// 关闭时不注入
	if len((RulesResult{Enabled: false}).EnvVars()) != 0 {
		t.Fatal("关闭时不应注入环境变量")
	}
}

func readFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}
