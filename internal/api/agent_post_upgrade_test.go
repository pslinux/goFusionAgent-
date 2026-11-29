package api

import "testing"

// 回归背景：openclaw 跨大版本升级后会要求迁移本地 sqlite schema，
// 不迁移就直接拒绝启动（报 "schema migration pending ... run doctor --fix"）。
// 修复流程必须带上这一步，否则用户看到「升级成功」却依然用不了。
func TestPostUpgradeCommand(t *testing.T) {
	if got := postUpgradeCommand("openclaw"); got != "openclaw doctor --fix" {
		t.Fatalf("openclaw 升级后必须执行 doctor --fix，实际 %q", got)
	}
	// 未收录的工具不得凭空产生命令（避免误执行）
	for _, id := range []string{"claude-code", "codex", "gemini-cli", "pi", "kimi-code", "opencode", "fusion", "antigravity-key", ""} {
		if got := postUpgradeCommand(id); got != "" {
			t.Errorf("%q 不应有后置命令，实际 %q", id, got)
		}
	}
}
