package api

import (
	"strings"
	"testing"
)

// npm 全局包装器路径里没有 node_modules 时，必须回落到已知包名表，
// 否则会出现「已安装、能跑，但升级按钮永远置灰且没有原因」（真实踩过）。
func TestUpgradePlanNpmFallsBackToKnownPackage(t *testing.T) {
	// 模拟 AppData\Roaming\npm\gemini.ps1：不含 node_modules
	cmd, hint, can, _ := upgradePlan(agentRef{ID: "gemini-cli", Command: "gemini"}, "npm",
		`C:\Users\u\AppData\Roaming\npm\gemini.ps1`, "")
	if !can {
		t.Fatalf("应可升级，hint=%q", hint)
	}
	if !strings.Contains(cmd, "@google/gemini-cli@latest") {
		t.Errorf("升级命令应含官方包名，实际 %q", cmd)
	}

	cmd, _, can, _ = upgradePlan(agentRef{ID: "opencode", Command: "opencode"}, "npm",
		`C:\Users\u\AppData\Roaming\npm\opencode.ps1`, "")
	if !can || !strings.Contains(cmd, "opencode-ai@latest") {
		t.Errorf("opencode 升级命令不对: %q can=%v", cmd, can)
	}

	// 路径里能推出包名时优先用推导值（不依赖硬编码表）
	cmd, _, can, _ = upgradePlan(agentRef{ID: "x", Command: "x"}, "npm",
		`/usr/lib/node_modules/@scope/some-pkg/bin/x`, "")
	if !can || !strings.Contains(cmd, "@scope/some-pkg@latest") {
		t.Errorf("应从路径推导包名: %q", cmd)
	}
}

func TestUpgradePlanUnknownManagerHasReason(t *testing.T) {
	cmd, hint, can, _ := upgradePlan(agentRef{ID: "mystery", Command: "mystery"}, "unknown", `D:\x\mystery.exe`, "")
	if can || cmd != "" {
		t.Errorf("未知来源不应可升级: cmd=%q can=%v", cmd, can)
	}
	if strings.TrimSpace(hint) == "" {
		t.Error("未知来源必须给出人工指引，不能静默")
	}
}

// 每个内置 Agent 都必须有「能否升级 + 原因」的确定结论，不允许静默。
func TestKnownNpmPackageCoversBuiltins(t *testing.T) {
	// 这些工具官方都是 npm 分发；缺失会导致包装器路径无法推导时升级按钮失效
	for _, id := range []string{
		"claude-code", "codex", "gemini-cli", "opencode", "kimi-code", "pi",
	} {
		pkg, ok := knownNpmPackage[id]
		if !ok || pkg == "" {
			t.Errorf("%s 缺少已知 npm 包名", id)
		}
	}
}
