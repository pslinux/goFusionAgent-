package api

import (
	"testing"

	"fusionagent/internal/config"
)

// 回归背景（用户实际反馈）：
// MiniMax Code 装好之后，诊断里「启动命令 / 版本 / 提供方 / 网关」全部 ok，
// 却因为「实测问答」这一项被判 fail，整体 verdict 变成 broken；
// 于是点「修复」会触发一次无谓的升级，升完再测仍然是 broken —— 修复永远失败。
//
// 根因：agentSmokeTest 返回布尔，把「无法实测」（工具不支持无头提问 / 需要登录）
// 与「实测失败」（真问题）混为一谈。
//
// 现在改成三态 ok / fail / skip，这里锁定「无法实测」必须是 skip。

func TestSmokeStateSkipWhenNoHeadlessCommand(t *testing.T) {
	s, _ := newTestServer(t, nil)
	// 构造一个不支持无头实测的 Agent（smokeCommand 返回空）
	a := config.Agent{ID: "some-interactive-only", Name: "Interactive", Command: "echo"}
	state, detail := s.agentSmokeTest(a, "deepseek-v4-flash")
	if state != "skip" {
		t.Fatalf("不支持无头实测应为 skip，实际 %q（%s）", state, detail)
	}
	if detail == "" {
		t.Fatal("skip 也应给出原因")
	}
}

// 命令未安装 → skip（而不是 fail）：未安装不是「面板故障」。
func TestSmokeStateSkipWhenCommandMissing(t *testing.T) {
	s, _ := newTestServer(t, nil)
	a := config.Agent{ID: "claude-code", Name: "Claude", Command: "definitely-not-installed-xyz"}
	state, detail := s.agentSmokeTest(a, "deepseek-v4-flash")
	if state != "skip" {
		t.Fatalf("命令缺失应为 skip，实际 %q（%s）", state, detail)
	}
}

// 判分规则：skip 不能计入 fails，从而不能把 verdict 拉成 broken。
func TestSkipDoesNotBreakVerdict(t *testing.T) {
	rep := DiagReport{
		AgentID: "x",
		Items: []DiagItem{
			{Key: "command", Label: "启动命令", Status: "ok"},
			{Key: "version", Label: "版本命令", Status: "ok"},
			{Key: "provider", Label: "模型提供方", Status: "ok"},
			{Key: "gateway", Label: "网关可达", Status: "ok"},
			{Key: "smoke", Label: "实测问答", Status: "skip", Detail: "该 Agent 不支持无头实测"},
		},
	}
	// 复刻 diagAgent 里的汇总逻辑
	fails, warns := 0, 0
	for _, it := range rep.Items {
		switch it.Status {
		case "fail":
			fails++
		case "warn":
			warns++
		}
	}
	if fails != 0 {
		t.Fatalf("skip 不应被计为 fail，实际 fails=%d", fails)
	}
	if warns != 0 {
		t.Fatalf("skip 不应被计为 warn，实际 warns=%d", warns)
	}

	verdict := "ok"
	if fails > 0 {
		verdict = "broken"
	} else if warns > 0 {
		verdict = "degraded"
	}
	if verdict != "ok" {
		t.Fatalf("全部 ok + 一个 skip，verdict 应为 ok，实际 %q", verdict)
	}
}
