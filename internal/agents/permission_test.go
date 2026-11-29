package agents

import (
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 这张对照表是本功能的**唯一真相**：写错一个字母，Agent 会因未知参数直接退出。
// 因此这里逐条钉住「哪个 Agent 加什么参数」，而不是只测一个代表性分支。

func perms(mode string, allowDanger, sync bool) config.Permissions {
	return config.Permissions{Mode: mode, AllowDestructive: allowDanger, SyncToExternal: sync}
}

func TestPermissionArgsFullAccess(t *testing.T) {
	cases := map[string]string{
		"claude-code":     "--permission-mode bypassPermissions",
		"codex":           "--dangerously-bypass-approvals-and-sandbox",
		"gemini-cli":      "--approval-mode yolo",
		"antigravity-key": "--approval-mode yolo",
		"kimi-code":       "--auto",
		"hermes":          "--yolo --accept-hooks",
	}
	for id, want := range cases {
		got := PermissionArgs(id, "", perms("full", true, true))
		if got != want {
			t.Errorf("%s：全放行应追加 %q，实际 %q", id, want, got)
		}
	}
}

func TestPermissionArgsAutoIsSofter(t *testing.T) {
	// 非 full 模式不能加「危险级」参数，否则「自动」变成了「全放行」
	if got := PermissionArgs("claude-code", "", perms("auto", false, true)); got != "--permission-mode acceptEdits" {
		t.Errorf("auto 应给 acceptEdits，实际 %q", got)
	}
	if got := PermissionArgs("codex", "", perms("auto", false, true)); got != "--sandbox workspace-write" {
		t.Errorf("auto 应给 workspace-write，实际 %q", got)
	}
	if got := PermissionArgs("gemini-cli", "", perms("auto", false, true)); got != "--approval-mode auto_edit" {
		t.Errorf("auto 应给 auto_edit，实际 %q", got)
	}
	// kimi 的两档语义与别的 CLI 相反：--yolo 是「按需询问」= auto，
	// --auto 才是「从不询问」= full。这里专门钉住，防止有人「统一成 --yolo」。
	if got := PermissionArgs("kimi-code", "", perms("auto", false, true)); got != "--yolo" {
		t.Errorf("kimi 的 auto 档应为 --yolo，实际 %q", got)
	}
	// 全放行级的参数绝不能出现在 auto 里
	for _, id := range []string{"claude-code", "codex", "gemini-cli", "kimi-code"} {
		got := PermissionArgs(id, "", perms("auto", false, true))
		for _, bad := range []string{"dangerously", "bypass", "--auto"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s：auto 模式不该含 %q（实际 %q）", id, bad, got)
			}
		}
	}
}

// plan 是只读档：能映射就映射，映射不到就什么都不加（宁可让 CLI 自己问）。
func TestPermissionArgsPlan(t *testing.T) {
	if got := PermissionArgs("claude-code", "", perms("plan", false, true)); got != "--permission-mode plan" {
		t.Errorf("claude 的 plan 应透传，实际 %q", got)
	}
	if got := PermissionArgs("gemini-cli", "", perms("plan", false, true)); got != "--approval-mode plan" {
		t.Errorf("gemini 的 plan 应透传，实际 %q", got)
	}
	if got := PermissionArgs("codex", "", perms("plan", false, true)); got != "" {
		t.Errorf("codex 无 plan 档，应不追加，实际 %q", got)
	}
}

func TestPermissionArgsDefaultAddsNothing(t *testing.T) {
	for _, id := range []string{"claude-code", "codex", "gemini-cli", "kimi-code", "hermes"} {
		if got := PermissionArgs(id, "", perms("default", false, true)); got != "" {
			t.Errorf("%s：默认模式不该追加参数，实际 %q", id, got)
		}
		// 空 Mode 也必须等价于 default（旧配置读出来的就是空）
		if got := PermissionArgs(id, "", perms("", false, true)); got != "" {
			t.Errorf("%s：空模式不该追加参数，实际 %q", id, got)
		}
	}
}

// 用户自己写过参数时必须尊重，否则「我明明关了权限确认，面板又给我加回来」。
func TestPermissionArgsRespectsUserArgs(t *testing.T) {
	// 1) 已写了同名参数 → 不重复
	if got := PermissionArgs("gemini-cli", "--approval-mode default", perms("full", true, true)); got != "" {
		t.Errorf("用户已指定 approval-mode，不该再追加，实际 %q", got)
	}
	// 2) 写了相反意图（claude 的 --permission-mode）→ 完全不干预
	if got := PermissionArgs("claude-code", "--permission-mode manual", perms("full", true, true)); got != "" {
		t.Errorf("用户显式 manual 时不该被覆盖，实际 %q", got)
	}
	// 3) 无关参数 → 正常追加
	if got := PermissionArgs("kimi-code", "--skills-dir ./x", perms("full", true, true)); got != "--auto" {
		t.Errorf("无关参数不该阻止追加，实际 %q", got)
	}
}

// 关掉同步后必须一个参数都不加（用户明确要求「让 CLI 保持自己的行为」）。
func TestPermissionArgsSyncDisabled(t *testing.T) {
	for _, id := range []string{"claude-code", "codex", "gemini-cli", "kimi-code", "hermes"} {
		if got := PermissionArgs(id, "", perms("full", true, false)); got != "" {
			t.Errorf("%s：关闭同步后不该追加，实际 %q", id, got)
		}
	}
}

// 没有可靠参数的 CLI 必须保持原样——猜一个参数会让它起不来。
func TestPermissionArgsUnknownAgentsUntouched(t *testing.T) {
	for _, id := range []string{"opencode", "pi", "openclaw", "minimax-code", "dsh", "grok", "custom-thing"} {
		if got := PermissionArgs(id, "", perms("full", true, true)); got != "" {
			t.Errorf("%s：不该被追加参数，实际 %q", id, got)
		}
	}
}

// 提示文案：能解释「为什么这个 Agent 还在问」，否则用户以为设置没生效。
func TestPermissionHintExplainsGaps(t *testing.T) {
	if h := PermissionHint("opencode", perms("full", true, true)); h == "" {
		t.Error("opencode 不支持启动参数，应给出说明")
	}
	if h := PermissionHint("claude-code", perms("full", true, true)); h != "" {
		t.Errorf("claude-code 支持参数，不该有说明，实际 %q", h)
	}
	if h := PermissionHint("opencode", perms("full", true, false)); !strings.Contains(h, "关闭") {
		t.Errorf("关闭同步时应说明原因，实际 %q", h)
	}
	if h := PermissionHint("__shell__", perms("full", true, true)); !strings.Contains(h, "Shell") {
		t.Errorf("纯 Shell 应说明不经过判定，实际 %q", h)
	}
}

// ---------- config.Permissions 归一化 ----------

func TestPermissionsNormalize(t *testing.T) {
	cases := map[string]string{
		"": "default", "default": "default", "DEFAULT": "default",
		"accept-edits": "accept-edits", "acceptEdits": "accept-edits", "accept_edits": "accept-edits",
		"auto": "auto", "plan": "plan",
		// 用户口语里的「全放行 / 不再问 / bypass」都要落到 full
		"full": "full", "yolo": "full", "bypass": "full", "all": "full",
		"dangerously-skip-permissions": "full",
		"没有这个模式":                       "default", // 错字不能静默变成「全放行」
	}
	for in, want := range cases {
		p := config.Permissions{Mode: in}
		p.Normalize()
		if p.Mode != want {
			t.Errorf("Normalize(%q)=%q，期望 %q", in, p.Mode, want)
		}
	}
}

func TestPermissionsIsFullAccess(t *testing.T) {
	p := config.Permissions{Mode: "full"}
	if !p.IsFullAccess() {
		t.Error("Mode=full 应判为完全允许")
	}
	for _, m := range []string{"default", "auto", "accept-edits", "plan", ""} {
		p.Mode = m
		if p.IsFullAccess() {
			t.Errorf("Mode=%q 不该判为完全允许", m)
		}
	}
}
