package api

import (
	"strings"
	"testing"
)

// mise 的 npm 工具目录名是扁平化的（npm-<flat>），必须能还原成正确包名，
// 否则会生成 `mise upgrade npm:earendil/works-...` 这类错误命令（真实踩过）。
func TestGuessMiseToolFlattenedNpm(t *testing.T) {
	cases := map[string]string{
		`C:\Users\u\AppData\Roaming\CherryStudio\Toolchain\mise\installs\npm-earendil-works-pi-coding-agent\1.0.3\bin\pi.exe`: "npm:@earendil-works/pi-coding-agent",
		`C:\mise\installs\npm-moonshot-ai-kimi-code\2.1.1\bin\kimi.exe`:                                                       "npm:@moonshot-ai/kimi-code",
		`C:\mise\installs\npm-openclaw\2026.9.6\bin\openclaw.exe`:                                                             "npm:openclaw",
	}
	for path, want := range cases {
		got := guessMiseTool(path)
		if got != want {
			t.Errorf("guessMiseTool(%q)\n  得到 %q\n  期望 %q", path, got, want)
		}
	}
}

// 非 npm 前缀（mise 自带后端）应原样返回。
func TestGuessMiseToolNonNpm(t *testing.T) {
	got := guessMiseTool(`/home/u/.local/share/mise/installs/node/22.0.0/bin/node`)
	if got != "node" {
		t.Errorf("应返回 node，得到 %q", got)
	}
	got = guessMiseTool(`/home/u/.local/share/mise/installs/pipx-hermes-agent/0.19/bin/hermes`)
	if got != "pipx-hermes-agent" {
		t.Errorf("应原样返回 pipx-hermes-agent，得到 %q", got)
	}
}

// 生成的 mise 升级命令必须包含 @latest，否则 mise 不会升级到最新版。
func TestMiseUpgradeCommandShape(t *testing.T) {
	cmd, _, can, _ := upgradePlan(agentRef{ID: "pi", Command: "pi"}, "mise",
		`C:\mise\installs\npm-earendil-works-pi-coding-agent\1.0.3\bin\pi.exe`, "")
	if !can {
		t.Fatal("pi 应可升级")
	}
	if !strings.HasPrefix(cmd, "mise upgrade ") || !strings.HasSuffix(cmd, "@latest") {
		t.Errorf("mise 升级命令格式不对: %q", cmd)
	}
	if !strings.Contains(cmd, "@earendil-works/pi-coding-agent") {
		t.Errorf("包名还原错误: %q", cmd)
	}
}
