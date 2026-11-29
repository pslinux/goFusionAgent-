package agentcore

import "testing"

// 「全部同意」（v3.4.0，用户需求「修改还是需要人工挨个确认，增加全部同意功能」）的测试。
//
// 这一层的失败方式很隐蔽：开关「看起来打开了」但 Decide 仍返回 ask，
// 用户依旧被逐个打断——正是这次要解决的问题本身。
// 所以断言必须落在 Decide 的**返回值**上，而不是「字段被设成了 true」。

func permRT(t *testing.T, mode Mode) *Runtime {
	t.Helper()
	st := DefaultSettings()
	st.Mode = mode
	return NewRuntime(st, t.TempDir(), AutoApprover{AllowAll: false})
}

func mustAsk(t *testing.T, rt *Runtime, tool string, args map[string]any) {
	t.Helper()
	d, reason := rt.Decide(tool, args)
	if d != DecisionAsk {
		t.Fatalf("%s 应当询问，实际 %s（%s）", tool, d, reason)
	}
}

func mustAllow(t *testing.T, rt *Runtime, tool string, args map[string]any) {
	t.Helper()
	d, reason := rt.Decide(tool, args)
	if d != DecisionAllow {
		t.Fatalf("%s 应当放行，实际 %s（%s）", tool, d, reason)
	}
}

// 默认（关闭）时行为不变：仍然逐个询问。
func TestAllowAllDefaultsOff(t *testing.T) {
	rt := permRT(t, ModeDefault)
	if rt.AllowAll() {
		t.Fatal("默认必须是关闭（保守默认）")
	}
	mustAsk(t, rt, "write_file", map[string]any{"path": "a.txt"})
	mustAsk(t, rt, "run_command", map[string]any{"command": "npm test"})
}

// 打开后：不同工具、不同路径、不同命令都不再询问 —— 这正是「不再挨个确认」。
func TestAllowAllStopsRepeatedPrompts(t *testing.T) {
	rt := permRT(t, ModeDefault)
	rt.SetAllowAll(true, false)

	cases := []struct {
		tool string
		args map[string]any
	}{
		{"write_file", map[string]any{"path": "a.txt"}},
		{"write_file", map[string]any{"path": "src/b.go"}},
		{"edit_file", map[string]any{"path": "c.md", "old_string": "x", "new_string": "y"}},
		{"multi_edit", map[string]any{"path": "d.ts"}},
		{"run_command", map[string]any{"command": "npm install"}},
		{"run_command", map[string]any{"command": "go test ./..."}},
	}
	for _, c := range cases {
		mustAllow(t, rt, c.tool, c.args)
	}
}

// 边界不变：即使全部同意，高危命令仍然询问（D-279 的取舍不被绕过）。
func TestAllowAllStillAsksDestructive(t *testing.T) {
	rt := permRT(t, ModeDefault)
	rt.SetAllowAll(true, false)

	mustAsk(t, rt, "run_command", map[string]any{"command": "rm -rf /"})
	mustAsk(t, rt, "run_command", map[string]any{"command": "format c:"})
	if rt.PermissionState().Warning == "" {
		t.Error("只开常规放行时必须解释「高危仍会问」，否则用户以为静默了")
	}
}

// 打开「连高危也放行」：高危不再问。
func TestAllowAllWithDangerSilencesEverything(t *testing.T) {
	rt := permRT(t, ModeDefault)
	rt.SetAllowAll(true, true)
	mustAllow(t, rt, "run_command", map[string]any{"command": "rm -rf /"})
	st := rt.PermissionState()
	if !st.FullySilent {
		t.Fatal("打开高危放行后应为完全静默")
	}
	if st.Warning != "" {
		t.Errorf("完全静默时不该再警告，实际 %q", st.Warning)
	}
}

// deny 规则仍然最高优先：全部同意不能覆盖显式禁止。
func TestAllowAllCannotOverrideDeny(t *testing.T) {
	rt := permRT(t, ModeDefault)
	rt.Settings.Deny = []string{"run_command:rm*"}
	rt.SetAllowAll(true, true)
	d, reason := rt.Decide("run_command", map[string]any{"command": "rm -rf build"})
	if d != DecisionDeny {
		t.Fatalf("显式禁止必须优先，实际 %s（%s）", d, reason)
	}
}

// 关掉时必须连高危一起关：否则「关掉了却还在静默」比不关更危险。
func TestSetAllowAllOffResetsDanger(t *testing.T) {
	rt := permRT(t, ModeDefault)
	rt.SetAllowAll(true, true)
	rt.SetAllowAll(false, false)
	if rt.AllowAll() || rt.DangerAllowed() {
		t.Fatalf("关闭后两个开关都应关闭：allowAll=%v danger=%v", rt.AllowAll(), rt.DangerAllowed())
	}
	mustAsk(t, rt, "write_file", map[string]any{"path": "a.txt"})
}

// 单独设 danger 而没有 allowAll 时不该生效（避免语义含糊）。
func TestDangerRequiresAllowAll(t *testing.T) {
	rt := permRT(t, ModeDefault)
	rt.SetAllowAll(false, true)
	if rt.DangerAllowed() {
		t.Fatal("未开全部同意时，「连高危也放行」不应生效")
	}
	mustAsk(t, rt, "write_file", map[string]any{"path": "a.txt"})
}

// 计划模式仍然只读：全部同意是「别问」，不是「改掉执行模式」。
func TestAllowAllDoesNotBreakPlanMode(t *testing.T) {
	rt := permRT(t, ModePlan)
	rt.SetAllowAll(true, true)
	d, _ := rt.Decide("write_file", map[string]any{"path": "a.txt"})
	if d == DecisionAllow {
		t.Fatal("计划模式必须仍然拒绝写操作（全部同意不等于放弃只读约束）")
	}
}