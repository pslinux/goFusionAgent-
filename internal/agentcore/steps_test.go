package agentcore

import (
	"os"
	"path/filepath"
	"testing"
)

// ---------- update_steps：编号稳定与进度口径 ----------

// 按 key 合并时，序号不能跳：这是「步骤清单」与「待办清单」分开的原因。
// 插一条新步骤后，已完成的 1、2 必须还是 1、2，新步骤排在末尾。
func TestStepsMergeKeepsOrderAndIDs(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	rt.SetSteps([]Step{
		{Key: "read", Title: "读代码", Status: "done"},
		{Key: "edit", Title: "改代码", Status: "in_progress"},
	}, true)

	rt.SetSteps([]Step{
		{Key: "test", Title: "跑测试", Status: "pending"},
		{Key: "edit", Title: "改代码", Status: "done"},
	}, false)

	got := rt.Steps()
	if len(got) != 3 {
		t.Fatalf("合并后应有 3 条，实际 %d：%+v", len(got), got)
	}
	wantTitles := []string{"读代码", "改代码", "跑测试"}
	for i, w := range wantTitles {
		if got[i].Title != w {
			t.Errorf("第 %d 条应为 %q，实际 %q（序号漂移）", i+1, w, got[i].Title)
		}
		if got[i].ID != i+1 {
			t.Errorf("第 %d 条 ID 应为 %d，实际 %d", i+1, i+1, got[i].ID)
		}
	}
	if got[1].Status != "done" {
		t.Errorf("按 key 更新应改为 done，实际 %s", got[1].Status)
	}
}

// 没有 key 时按标题合并：模型常常只写 title，不能因此产生重复条目。
func TestStepsMergeFallsBackToTitle(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	rt.SetSteps([]Step{{Title: "A", Status: "pending"}, {Title: "B", Status: "pending"}}, true)
	rt.SetSteps([]Step{{Title: "A", Status: "done"}}, false)

	got := rt.Steps()
	if len(got) != 2 {
		t.Fatalf("同标题应合并不新增，实际 %d 条：%+v", len(got), got)
	}
	if got[0].Status != "done" {
		t.Errorf("A 应更新为 done，实际 %s", got[0].Status)
	}
}

// 空标题必须丢掉：否则 M 虚高，进度永远到不了 100%。
func TestStepsDropEmptyTitles(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	rt.SetSteps([]Step{
		{Title: "  "},
		{Title: "有效"},
		{Title: ""},
	}, true)
	if n := len(rt.Steps()); n != 1 {
		t.Fatalf("空标题应被丢弃，剩 %d 条：%+v", n, rt.Steps())
	}
}

// 状态别名要归一，未知状态按 pending（不能悄悄当成 done）。
func TestStepStatusAliases(t *testing.T) {
	cases := map[string]string{
		"done": "done", "COMPLETED": "done", "ok": "done",
		"running": "in_progress", "in-progress": "in_progress",
		"skip": "skipped", "error": "failed",
		"": "pending", "胡说": "pending",
	}
	for in, want := range cases {
		if got := isValidStepStatus(in); got != want {
			t.Errorf("isValidStepStatus(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// 进度口径：N/M + 失败/跳过计数 + 全部结束判定。
func TestStepProgressCounts(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	rt.SetSteps([]Step{
		{Key: "a", Title: "A", Status: "done"},
		{Key: "b", Title: "B", Status: "in_progress"},
		{Key: "c", Title: "C", Status: "pending"},
		{Key: "d", Title: "D", Status: "failed"},
		{Key: "e", Title: "E", Status: "skipped"},
	}, true)

	v := rt.StepProgress()
	if v.Total != 5 || v.Done != 1 || v.Failed != 1 || v.Skipped != 1 || v.Running != 1 {
		t.Fatalf("计数不对：%+v", v)
	}
	if v.AllDone {
		t.Error("还有 in_progress/pending，不应判为全部结束")
	}
	if v.Label != "1/5 steps · 1 failed · 1 skipped" {
		t.Errorf("状态行文案不对：%q", v.Label)
	}
	if v.Current != "B" {
		t.Errorf("当前步骤应为 B，实际 %q", v.Current)
	}
}

// 超过 7 条时窗口以「第一个未完成」为中心，且前面留一条已完成的便于对照。
func TestStepProgressWindow(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	var in []Step
	for i := 0; i < 12; i++ {
		st := "done"
		if i >= 8 {
			st = "pending"
		}
		in = append(in, Step{Key: string(rune('a' + i)), Title: "S" + string(rune('a'+i)), Status: st})
	}
	rt.SetSteps(in, true)

	v := rt.StepProgress()
	if len(v.Checklist) != maxVisibleSteps {
		t.Fatalf("窗口应为 %d 条，实际 %d", maxVisibleSteps, len(v.Checklist))
	}
	if v.Earlier == 0 || v.More != 0 {
		t.Errorf("应折叠前面的步骤（earlier=%d more=%d）", v.Earlier, v.More)
	}
	// 窗口里必须包含第一个未完成项（S{i}），否则用户看不到「正在做什么」
	found := false
	for _, s := range v.Checklist {
		if s.Status == "pending" {
			found = true
		}
	}
	if !found {
		t.Errorf("窗口里没有未完成步骤：%+v", v.Checklist)
	}

	// 全部结束后窗口移到末尾，收尾时能看到最终结果
	for i := range in {
		in[i].Status = "done"
	}
	rt.SetSteps(in, true)
	v = rt.StepProgress()
	if !v.AllDone || v.More != 0 {
		t.Errorf("全部完成后应显示末尾窗口：%+v", v)
	}
}

// 清空后进度归零（换任务时用 /steps clear）。
func TestStepsClear(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	rt.SetSteps([]Step{{Title: "A", Status: "done"}}, true)
	rt.ClearSteps()
	v := rt.StepProgress()
	if v.Total != 0 || v.Done != 0 || v.Label != "" {
		t.Fatalf("清空后应归零：%+v", v)
	}
	// 空清单必须自报「已结束」：前端用 `total>0 && !allDone` 决定画不画进度条，
	// allDone=false 会让清空后留下一条空进度条（E2E 第一次跑就抓到）。
	if !v.AllDone {
		t.Errorf("空清单应 AllDone=true，实际 %+v", v)
	}
}

// 步骤清单必须落在会话上：Runtime 是一次连接的对象，刷新/切会话就重建。
// 只放内存的表现是「进度条刷新后凭空消失」（E2E 真 DOM 断言抓到过）。
func TestStepsPersistToSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)
	dir := t.TempDir()

	sess := NewSession(dir, "m", ModeAuto)
	DefaultSessionStore().Attach(sess)
	rt := NewRuntime(DefaultSettings(), dir, AutoApprover{})
	rt.Session = sess

	rt.SetSteps([]Step{{Key: "a", Title: "读代码", Status: "done"}}, true)
	if len(sess.Steps) != 1 {
		t.Fatalf("步骤未写回会话：%+v", sess.Steps)
	}

	// 模拟「重启后新建 Runtime」：应当从会话恢复
	rt2 := NewRuntime(DefaultSettings(), dir, AutoApprover{})
	rt2.Session = sess
	rt2.RestoreSteps(sess.Steps)
	if v := rt2.StepProgress(); v.Total != 1 || v.Done != 1 {
		t.Fatalf("恢复后进度不对：%+v", v)
	}
	if rt2.Steps()[0].Title != "读代码" {
		t.Errorf("恢复的标题不对：%+v", rt2.Steps())
	}

	// 清空也要写回，否则重启后又"复活"
	rt2.ClearSteps()
	if len(sess.Steps) != 0 {
		t.Errorf("清空未写回会话：%+v", sess.Steps)
	}
}

// 步骤清单必须能从磁盘读回来（跨进程：刷新页面=新 Runtime）。
func TestStepsSurviveSessionReload(t *testing.T) {
	t.Setenv("FUSION_HOME", t.TempDir())
	dir := t.TempDir()

	sess := NewSession(dir, "m", ModeAuto)
	DefaultSessionStore().Attach(sess)
	rt := NewRuntime(DefaultSettings(), dir, AutoApprover{})
	rt.Session = sess
	rt.SetSteps([]Step{
		{Key: "a", Title: "第一步", Status: "done"},
		{Key: "b", Title: "第二步", Status: "in_progress"},
	}, true)

	loaded, err := DefaultSessionStore().Load(sess.ID)
	if err != nil {
		t.Fatalf("读回会话失败：%v", err)
	}
	if len(loaded.Steps) != 2 {
		t.Fatalf("磁盘上的步骤数不对：%+v", loaded.Steps)
	}
	if loaded.Steps[1].Status != "in_progress" {
		t.Errorf("状态没落盘：%+v", loaded.Steps)
	}
}

// ---------- 压缩阈值表达式 ----------

func TestParseCompactAt(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"700000", 700000, true},
		{"800K", 800000, true},
		{"800k", 800000, true},
		{"0.5M", 500000, true},
		{"0.5m", 500000, true},
		{"80%", int(float64(DefaultContextWindow) * 0.8), true},
		{"", 0, false},
		{"abc", 0, false},
		{"0", 0, false},
		{"-5", 0, false},
		{"%", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseCompactAt(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("ParseCompactAt(%q) = (%d,%v)，期望 (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

// compactAt 显式值必须优先于比例：否则用户设了「800K」却被 0.75 悄悄盖掉。
func TestShouldCompactPrefersExplicit(t *testing.T) {
	dir := t.TempDir()
	s := DefaultSettings()
	s.AutoCompact = true
	s.CompactThreshold = 0.75 // 比例口径约 100k token
	s.CompactAt = "1K"        // 显式 1k token
	rt := NewRuntime(s, dir, AutoApprover{})
	sess := NewSession(dir, "m", ModeAuto)
	rt.Session = sess
	a := NewAgent(sess, rt)

	sess.Append(Message{Role: "user", Content: "占位"})
	if a.shouldCompact() {
		t.Fatal("1 条短消息不该触发压缩")
	}
	sess.Append(Message{Role: "user", Content: string(make([]byte, 4000))})
	if !a.shouldCompact() {
		t.Fatal("超过 1k token 应触发压缩（显式阈值未生效）")
	}
}

// ---------- Auto 模式的越界访问口径（agy 1.5.14 / 1.5.16） ----------

func TestAutoModeAllowsOutsideRead(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	s := DefaultSettings()
	s.Mode = ModeAuto
	rt := NewRuntime(s, root, AutoApprover{})

	d, _ := rt.Decide("read_file", map[string]any{"path": filepath.Join(outside, "x.txt")})
	if d != DecisionAllow {
		t.Errorf("Auto 模式下工作区外读取应放行，实际 %s", d)
	}
}

func TestAutoModeOutsideWriteRules(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	s := DefaultSettings()
	s.Mode = ModeAuto
	rt := NewRuntime(s, root, AutoApprover{})

	// 纯新增（目标不存在）→ 放行
	fresh := filepath.Join(outside, "new.txt")
	if d, _ := rt.Decide("write_file", map[string]any{"path": fresh, "content": "x"}); d != DecisionAllow {
		t.Errorf("Auto 模式下工作区外新建文件应放行，实际 %s", d)
	}
	// 覆盖已有文件、且不在版本库内 → 必须问
	existing := filepath.Join(outside, "exist.txt")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if d, _ := rt.Decide("write_file", map[string]any{"path": existing, "content": "new"}); d != DecisionAsk {
		t.Errorf("覆盖工作区外非版本库文件应询问，实际 %s", d)
	}
	// 放进版本库后 → 放行（agy 1.5.16 的口径）
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	inRepo := filepath.Join(repo, "tracked.txt")
	if err := os.WriteFile(inRepo, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if d, _ := rt.Decide("write_file", map[string]any{"path": inRepo, "content": "new"}); d != DecisionAllow {
		t.Errorf("版本库内的越界写入应放行，实际 %s", d)
	}
	// 编辑越界文件：只有版本库内放行
	if d, _ := rt.Decide("edit_file", map[string]any{"path": existing, "old_string": "old", "new_string": "n"}); d != DecisionAsk {
		t.Errorf("编辑工作区外非版本库文件应询问，实际 %s", d)
	}
}

// 敏感目录即使 Auto + 读也不放行：这是安全边界，不是效率问题。
//
// 注意断言层次：真正的拦截点在 ResolvePath（沙箱打开时直接报错），
// 这里同时验证「新增的越界放行分支不会把敏感目录也放过去」。
func TestAutoModeNeverAllowsSensitiveDirs(t *testing.T) {
	if os.Getenv("APPDATA") == "" {
		t.Skip("本机没有 APPDATA，跳过 Windows 凭据目录用例")
	}
	root := t.TempDir()
	s := DefaultSettings()
	s.Mode = ModeAuto
	s.Sandbox = true
	s.ExtraDirs = []string{os.Getenv("APPDATA")}
	rt := NewRuntime(s, root, AutoApprover{})

	p := filepath.Join(os.Getenv("APPDATA"), "some-tool", "token.json")
	if mayAutoOutside(rt, "read_file", map[string]any{"path": p}) {
		t.Error("越界放行分支不得覆盖沙箱黑名单（AppData\\Roaming 可能存放其它工具的令牌）")
	}
	if _, err := rt.ResolvePath(p); err == nil {
		t.Error("沙箱打开时 ResolvePath 必须拒绝 AppData\\Roaming")
	}
}

// ---------- 技能发现：~/.agents/skills ----------

func TestAgentsSkillsDirIsDiscovered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("FUSION_HOME", filepath.Join(home, ".fusion"))

	root := t.TempDir()
	dir := AgentsSkillsDir()
	if dir == "" {
		t.Fatal("AgentsSkillsDir 不应为空")
	}
	skillDir := filepath.Join(dir, "pdf-tools")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: pdf-tools\ndescription: 处理 PDF\n---\n# 说明\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	set := LoadSkills(root, DefaultSettings())
	if _, ok := set.ByKey["pdf-tools"]; !ok {
		t.Fatalf("未从 ~/.agents/skills 发现技能：%+v", set.Items)
	}
	if set.ByKey["pdf-tools"].Source != "agents" {
		t.Errorf("来源应标为 agents，实际 %q", set.ByKey["pdf-tools"].Source)
	}
	// 来源明细里必须有这一项（否则面板「扫了没有」说不清）
	found := false
	for _, r := range SkillRoots(root, DefaultSettings()) {
		if r["source"] == "agents" {
			found = true
		}
	}
	if !found {
		t.Error("SkillRoots 里缺少 agents 来源")
	}
}

// 同名时 ~/.fusion/skills 优先于 ~/.agents/skills（本工具的显式配置赢）。
func TestSkillPrecedenceFusionOverAgents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("FUSION_HOME", filepath.Join(home, ".fusion"))

	write := func(dir, desc string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: same\ndescription: " + desc + "\n---\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".fusion", "skills", "same"), "fusion 版")
	write(filepath.Join(AgentsSkillsDir(), "same"), "agents 版")

	set := LoadSkills(t.TempDir(), DefaultSettings())
	got, ok := set.ByKey["same"]
	if !ok {
		t.Fatal("技能未加载")
	}
	if got.Source != "user" || got.Description != "fusion 版" {
		t.Errorf("应优先 ~/.fusion/skills，实际 source=%s desc=%s", got.Source, got.Description)
	}
}

// ---------- run_workflow：分波与成环 ----------

func TestWorkflowPlanWaves(t *testing.T) {
	steps := []WorkflowStep{
		{ID: "a"},
		{ID: "b"},
		{ID: "c", DependsOn: []string{"a", "b"}},
		{ID: "d", DependsOn: []string{"c"}},
	}
	waves, cyclic := workflowPlan(steps)
	if len(cyclic) != 0 {
		t.Fatalf("不应判为成环：%v", cyclic)
	}
	if len(waves) != 3 {
		t.Fatalf("应分 3 波，实际 %d：%+v", len(waves), waves)
	}
	if len(waves[0]) != 2 || len(waves[1]) != 1 || len(waves[2]) != 1 {
		t.Fatalf("分波不对：%d/%d/%d", len(waves[0]), len(waves[1]), len(waves[2]))
	}
	if waves[1][0].ID != "c" || waves[2][0].ID != "d" {
		t.Errorf("波次成员不对：%+v", waves)
	}
}

// 成环必须报错，不能悄悄少跑几步。
func TestWorkflowPlanDetectsCycle(t *testing.T) {
	steps := []WorkflowStep{
		{ID: "a", DependsOn: []string{"b"}},
		{ID: "b", DependsOn: []string{"a"}},
	}
	_, cyclic := workflowPlan(steps)
	if len(cyclic) == 0 {
		t.Fatal("成环应被检出")
	}
}

// 未知依赖按无依赖处理（不因为模型拼错一个 id 就整份失败）。
func TestWorkflowPlanUnknownDepIgnored(t *testing.T) {
	steps := []WorkflowStep{{ID: "a", DependsOn: []string{"nope"}}}
	waves, cyclic := workflowPlan(steps)
	if len(cyclic) != 0 || len(waves) != 1 {
		t.Fatalf("未知依赖应被忽略：waves=%v cyclic=%v", waves, cyclic)
	}
}

// 没有 provider 时工作流也不能「假装成功」：至少要报出子代理失败。
func TestRunWorkflowRejectsEmpty(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	if _, err := rt.runWorkflow(t.Context(), "x", []any{}); err == nil {
		t.Fatal("空步骤应报错")
	}
	// 缺 id / prompt 的行会被跳过，最终仍为空 → 报错
	if _, err := rt.runWorkflow(t.Context(), "x", []any{
		map[string]any{"prompt": "只有 prompt 没 id"},
	}); err == nil {
		t.Fatal("缺 id 的步骤应导致整体报错（不能默默跳过）")
	}
	// id 重复必须报错
	_, err := rt.runWorkflow(t.Context(), "x", []any{
		map[string]any{"id": "a", "prompt": "p1"},
		map[string]any{"id": "a", "prompt": "p2"},
	})
	if err == nil {
		t.Fatal("重复 id 应报错")
	}
}

// 编排进度要落到步骤清单上（终端状态行与面板都靠它）。
func TestWorkflowMarksSteps(t *testing.T) {
	rt := NewRuntime(DefaultSettings(), t.TempDir(), AutoApprover{})
	steps := workflowStepsOf([]WorkflowStep{{ID: "a", Prompt: "p1"}, {ID: "b", Prompt: "p2"}})
	rt.SetSteps(steps, true)
	rt.markStep("a", "done", "")
	v := rt.StepProgress()
	if v.Total != 2 || v.Done != 1 {
		t.Fatalf("工作流进度未落到清单：%+v", v)
	}
}

// ---------- 重试与配额识别 ----------

func TestParseRetryHint(t *testing.T) {
	cases := map[string]bool{
		"Please try again in 37s":              true,
		"rate limited, retry after 2 minutes":  true,
		"quota exceeded, try again in 900ms":   true,
		"something else entirely":              false,
	}
	for body, wantNonZero := range cases {
		d := parseRetryHint(body)
		if (d > 0) != wantNonZero {
			t.Errorf("parseRetryHint(%q) = %v，期望非零=%v", body, d, wantNonZero)
		}
	}
	if d := parseRetryHint("Please try again in 37s"); d.Seconds() != 37 {
		t.Errorf("37s 解析为 %v", d)
	}
	if d := parseRetryHint("retry after 2 minutes"); d.Minutes() != 2 {
		t.Errorf("2 minutes 解析为 %v", d)
	}
}

// 配额类错误不能重试（等下去永远不会成功），要立刻把话说清楚。
func TestQuotaErrorsNotRetried(t *testing.T) {
	q := &httpStatusError{Status: 429, Body: "You exceeded your current quota. spend cap reached"}
	if retryable(q) {
		t.Error("配额/预算类错误不应重试")
	}
	if !isQuotaExhausted(q) {
		t.Error("应识别为配额耗尽")
	}
	rate := &httpStatusError{Status: 429, Body: "rate limit, try again in 30s"}
	if !retryable(rate) {
		t.Error("普通限流应可重试")
	}
	if isQuotaExhausted(rate) {
		t.Error("普通限流不应判为配额耗尽")
	}
	// 402 一律按配额处理
	if !isQuotaExhausted(&httpStatusError{Status: 402}) {
		t.Error("402 应判为配额耗尽")
	}
}

// 退避上限 4 分钟：等更久用户会以为卡死。
func TestRetryDelayCapped(t *testing.T) {
	long := &httpStatusError{Status: 429, RetryAfter: 30 * 60 * 1e9}
	if got := retryDelay(long, 2); got > maxRetryWait {
		t.Errorf("退避超过上限：%v > %v", got, maxRetryWait)
	}
	short := &httpStatusError{Status: 429, RetryAfter: 37 * 1e9}
	if got := retryDelay(short, 2); got.Seconds() != 37 {
		t.Errorf("应尊重上游的 37s，实际 %v", got)
	}
	// 没有 Retry-After 时指数退避
	if got := retryDelay(&httpStatusError{Status: 500}, 2); got.Seconds() != 1 {
		t.Errorf("无 Retry-After 时应退避 1s，实际 %v", got)
	}
}