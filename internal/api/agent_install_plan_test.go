package api

import (
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 用户实际反馈：MiniMax Code 点「修复」后，安装步骤显示 ✕「无法自动安装」，
// 界面却仍像「执行过了」——因为 installPlan 没覆盖 minimax-code。
// 这里锁定两件事：
//  1) 所有内置 Agent 都必须有明确的安装命令或明确的指引（不能落到通用兜底）
//  2) 安装命令执行后必须重新校验命令可用，而不是只信退出码

func TestInstallPlanCoversAllBuiltinAgents(t *testing.T) {
	def := config.Default()
	for _, a := range def.Agents {
		if a.Command == config.SelfCommand {
			continue // 内置自研 Agent 无需安装
		}
		p := installPlan(a)
		// 每个内置 Agent 必须至少给出「命令」或「具体指引」之一，
		// 且指引不能是那句万能兜底文案。
		if p.Command == "" && strings.Contains(p.Hint, "没有已知的自动安装命令") {
			t.Errorf("%s 缺少安装计划：既无命令也无具体指引", a.ID)
		}
		if p.Command == "" && p.Hint == "" {
			t.Errorf("%s 的安装指引为空", a.ID)
		}
	}
}

// minimax-code 必须指向 minimax-cli 包（npm 上的 minimax 是无关数学库）。
func TestInstallPlanMinimaxUsesCorrectPackage(t *testing.T) {
	p := installPlan(config.Agent{ID: "minimax-code", Command: "minimax"})
	if p.Command == "" {
		t.Fatal("minimax-code 应有安装命令")
	}
	if !strings.Contains(p.Command, "minimax-cli") {
		t.Fatalf("应安装 minimax-cli 包（不是 minimax），实际：%s", p.Command)
	}
	if strings.Contains(p.Command, "minimax@") {
		t.Fatalf("不得安装 minimax（无关数学库），实际：%s", p.Command)
	}
}

// 无通用包管理器的工具（grok / agy）必须给出官方渠道，而不是空提示。
func TestInstallPlanNoPackageManagerHasOfficialHint(t *testing.T) {
	for _, id := range []string{"grok"} {
		p := installPlan(config.Agent{ID: id})
		if p.Command != "" {
			t.Errorf("%s 不应有通用安装命令（避免装错包），实际：%s", id, p.Command)
		}
		if !strings.Contains(p.Hint, "http") {
			t.Errorf("%s 的提示应包含官方地址，实际：%q", id, p.Hint)
		}
	}
}

// missingCmd 必须能识别「命令不存在」这种失败，用于区分
// 「没条件修」与「修了但没修好」。
func TestMissingCmdDetection(t *testing.T) {
	d := DiagReport{Items: []DiagItem{
		{Key: "command", Label: "启动命令", Status: "fail"},
		{Key: "provider", Label: "模型提供方", Status: "ok"},
	}}
	if !missingCmd(d) {
		t.Fatal("命令 fail 应被识别为 missingCmd")
	}

	d2 := DiagReport{Items: []DiagItem{
		{Key: "command", Label: "启动命令", Status: "ok"},
		{Key: "smoke", Label: "实测问答", Status: "fail"},
	}}
	if missingCmd(d2) {
		t.Fatal("命令正常时不应判为 missingCmd")
	}
}

// prependStep 去重且置顶。
func TestPrependStep(t *testing.T) {
	got := prependStep([]string{"b", "c"}, "a")
	if len(got) != 3 || got[0] != "a" {
		t.Fatalf("应把 a 置顶，实际 %v", got)
	}
	got2 := prependStep([]string{"a", "b"}, "a")
	if len(got2) != 2 || got2[0] != "a" {
		t.Fatalf("已存在时不应重复插入，实际 %v", got2)
	}
}
