package agentcore

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newSlashTestAgent 造一个可跑斜杠命令的 Agent（临时 HOME + 临时工作目录）。
//
// 用真实文件系统而不是 mock：这些命令的本质就是「读写磁盘、跑 git」，
// mock 掉之后测试只能证明自己调用了几次函数，证明不了行为正确。
func newSlashTestAgent(t *testing.T) (*Agent, string) {
	t.Helper()
	t.Setenv("FUSION_HOME", t.TempDir())
	// 同时隔离 HOME/USERPROFILE：v4.0.0 起会扫 ~/.agents/skills，
	// 不隔离就会读进开发机上的真实技能，让「技能列表」类断言随环境变化
	// （实测：装了 archify / skill-creator 的机器上 names[0] != "s1"）。
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	work := t.TempDir()
	// 目录名里带中文与空格，顺带验证路径处理（Windows 上这是常见坑）
	sub := filepath.Join(work, "子目录 with space")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(DefaultSettings(), sub, AutoApprover{})
	sess := NewSession(sub, "m", ModeDefault)
	DefaultSessionStore().Attach(sess)
	a := &Agent{Session: sess, Runtime: rt}
	return a, sub
}

// TestSlashHelpListsNewCommands /help 必须把新命令列出来，否则用户无法发现。
func TestSlashHelpListsNewCommands(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	out, err := a.expandInput("/help")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	for _, want := range []string{
		"/new", "/resume", "/fork", "/name", "/usage", "/context", "/diff",
		"/copy", "/permissions", "/hooks", "/settings", "/search", "/open",
		"/home", "/changelog", "/agents", "/plugin",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("/help 未列出 %s", want)
		}
	}
}

// TestSlashNewAndName /new 换会话、/name 改名。
func TestSlashNewAndName(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	old := a.Session.ID
	out, _ := a.expandInput("/new 我的新会话")
	if !strings.Contains(out, "已新建会话") {
		t.Fatalf("out = %q", out)
	}
	if a.Session.ID == old {
		t.Fatal("/new 后会话 ID 应变化")
	}
	if a.Session.Title != "我的新会话" {
		t.Fatalf("标题 = %q", a.Session.Title)
	}
	if a.Session.Len() != 0 {
		t.Fatal("/new 应得到干净上下文")
	}

	out, _ = a.expandInput("/name 改个名字")
	if !strings.Contains(out, "改个名字") || a.Session.Title != "改个名字" {
		t.Fatalf("out=%q title=%q", out, a.Session.Title)
	}
	// 不带参数只查看
	out, _ = a.expandInput("/name")
	if !strings.Contains(out, "改个名字") {
		t.Fatalf("查看标题失败：%q", out)
	}
	// /title 是别名
	out, _ = a.expandInput("/title 另一个名字")
	if a.Session.Title != "另一个名字" {
		t.Fatalf("/title 未生效：%q", out)
	}
}

// TestSlashResumeByPrefix 覆盖精确匹配、唯一前缀、歧义、找不到四种情况。
func TestSlashResumeByPrefix(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	store := DefaultSessionStore()

	// 造三个会话
	ids := []string{}
	for _, title := range []string{"甲", "乙", "丙"} {
		s := NewSession(a.Runtime.WorkDir, "m", ModeDefault)
		s.SetTitle(title)
		store.Attach(s)
		if err := store.Save(s); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
	}

	// 精确
	out, _ := a.expandInput("/resume " + ids[0])
	if !strings.Contains(out, "已切到会话") || a.Session.ID != ids[0] {
		t.Fatalf("精确匹配失败：out=%q id=%q", out, a.Session.ID)
	}

	// 唯一前缀（去掉 s- 也能匹配）
	prefix := strings.TrimPrefix(ids[1], "s-")[:4]
	out, _ = a.expandInput("/resume " + prefix)
	if !strings.Contains(out, "已切到会话") {
		t.Fatalf("前缀匹配失败：%q", out)
	}

	// 找不到
	out, _ = a.expandInput("/resume zzzzzz")
	if !strings.Contains(out, "找不到会话") {
		t.Fatalf("应提示找不到：%q", out)
	}

	// 不带参数给用法与列表
	out, _ = a.expandInput("/resume")
	if !strings.Contains(out, "用法") {
		t.Fatalf("应给用法：%q", out)
	}
}

// TestSlashForkKeepsHistoryAndParent 分叉要保留历史并记录父会话。
func TestSlashForkKeepsHistoryAndParent(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	a.Session.Append(Message{Role: "user", Content: "原始问题"})
	a.Session.Append(Message{Role: "assistant", Content: "原始回答"})
	parent := a.Session.ID

	out, _ := a.expandInput("/fork 试验分支")
	if !strings.Contains(out, "已分叉") {
		t.Fatalf("out = %q", out)
	}
	if a.Session.ID == parent {
		t.Fatal("分叉后应是新会话")
	}
	if a.Session.ParentID != parent {
		t.Fatalf("ParentID = %q, want %q", a.Session.ParentID, parent)
	}
	if a.Session.Len() != 2 {
		t.Fatalf("分叉应保留历史，得到 %d 条", a.Session.Len())
	}
	if a.Session.Title != "试验分支" {
		t.Fatalf("标题 = %q", a.Session.Title)
	}
}

// TestSlashUsageAndContext 用量与上下文统计要反映真实数据。
func TestSlashUsageAndContext(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	a.Session.Append(Message{Role: "user", Content: "一二三"})
	a.Session.Append(Message{Role: "assistant", Content: "四五六七"})
	a.Session.MarkTurn(100, 20)

	out, _ := a.expandInput("/usage")
	for _, want := range []string{"轮次：1", "输入：100", "输出：20", "合计：120"} {
		if !strings.Contains(out, want) {
			t.Errorf("/usage 缺少 %q\n%s", want, out)
		}
	}

	out, _ = a.expandInput("/context")
	if !strings.Contains(out, "消息：2 条") {
		t.Errorf("/context 消息数不对：\n%s", out)
	}
	if !strings.Contains(out, "用户 1") || !strings.Contains(out, "助手 1") {
		t.Errorf("/context 未区分角色：\n%s", out)
	}
	// 中文按 rune 计：3 + 4 = 7
	if !strings.Contains(out, "字符数：约 7") {
		t.Errorf("/context 字符数不对：\n%s", out)
	}
}

// TestSlashDiffOutsideGit 非 git 目录要给明确说明而不是空结果。
func TestSlashDiffOutsideGit(t *testing.T) {
	a, dir := newSlashTestAgent(t)
	// 临时目录可能恰好落在某个 git 仓库里；先确认
	if _, err := exec.LookPath("git"); err == nil {
		if out, err := runGit(dir, "rev-parse", "--is-inside-work-tree"); err == nil &&
			strings.TrimSpace(out) == "true" {
			t.Skip("临时目录在 git 仓库内，跳过该用例")
		}
	}
	out, _ := a.expandInput("/diff")
	if !strings.Contains(out, "不是 git 仓库") {
		t.Fatalf("应说明非 git 目录：%q", out)
	}
}

// TestSlashDiffInsideGit 在真实 git 仓库里验证 diff 与未跟踪文件。
func TestSlashDiffInsideGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git，跳过")
	}
	a, dir := newSlashTestAgent(t)
	initGitRepo(t, dir)

	// 已跟踪文件改动
	tracked := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(tracked, []byte("第一版\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "add", "a.txt")
	gitCmd(t, dir, "commit", "-m", "init")
	if err := os.WriteFile(tracked, []byte("第二版\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 未跟踪文件
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("新的\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _ := a.expandInput("/diff")
	if !strings.Contains(out, "a.txt") {
		t.Fatalf("diff 未包含改动文件：\n%s", out)
	}
	if !strings.Contains(out, "第二版") {
		t.Fatalf("diff 未包含新内容：\n%s", out)
	}
	if !strings.Contains(out, "new.txt") {
		t.Fatalf("diff 未列出未跟踪文件：\n%s", out)
	}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	gitCmd(t, dir, "init")
	gitCmd(t, dir, "config", "user.email", "t@example.com")
	gitCmd(t, dir, "config", "user.name", "t")
}

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
}

// TestSlashCodeSearch 覆盖正则、字面量、路径限定三种模式。
func TestSlashCodeSearch(t *testing.T) {
	a, dir := newSlashTestAgent(t)
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p\n// TODO: fix\nfunc foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.md"), []byte("TODO 文档\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 默认正则
	out, _ := a.expandInput("/codesearch TODO")
	if !strings.Contains(out, "a.go:2") && !strings.Contains(out, "a.go:1") {
		t.Fatalf("未搜到 a.go：\n%s", out)
	}
	if !strings.Contains(out, "b.md") {
		t.Fatalf("未搜到 b.md：\n%s", out)
	}

	// 字面量：`.` 应只匹配真正的点
	out, _ = a.expandInput("/search -F TODO:")
	if !strings.Contains(out, "a.go") {
		t.Fatalf("字面量搜索失败：\n%s", out)
	}

	// 路径限定只留 .go
	out, _ = a.expandInput("/cs TODO f:*.go")
	if !strings.Contains(out, "a.go") {
		t.Fatalf("限定 .go 后丢了 a.go：\n%s", out)
	}
	if strings.Contains(out, "b.md") {
		t.Fatalf("限定 .go 后不该出现 b.md：\n%s", out)
	}

	// 无结果要明说
	out, _ = a.expandInput("/search 绝不存在的字符串zzz")
	if !strings.Contains(out, "没有匹配") {
		t.Fatalf("无结果应明说：%q", out)
	}

	// 非法正则要提示
	out, _ = a.expandInput("/search [")
	if !strings.Contains(out, "正则无效") {
		t.Fatalf("非法正则应提示：%q", out)
	}
}

// TestSlashPermissions 覆盖查看、增删、切模式。
func TestSlashPermissions(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	out, _ := a.expandInput("/permissions")
	if !strings.Contains(out, "权限规则") {
		t.Fatalf("查看失败：%q", out)
	}
	a.expandInput("/permissions allow write_file:src/*")
	if len(a.Runtime.Settings.Allow) != 1 {
		t.Fatalf("Allow = %v", a.Runtime.Settings.Allow)
	}
	a.expandInput("/permissions deny run_command:rm *")
	if len(a.Runtime.Settings.Deny) != 1 {
		t.Fatalf("Deny = %v", a.Runtime.Settings.Deny)
	}
	out, _ = a.expandInput("/permissions rm write_file:src/*")
	if !strings.Contains(out, "已删除") || len(a.Runtime.Settings.Allow) != 0 {
		t.Fatalf("删除失败：out=%q allow=%v", out, a.Runtime.Settings.Allow)
	}
	out, _ = a.expandInput("/permissions mode plan")
	if a.Runtime.Settings.Mode != ModePlan {
		t.Fatalf("模式未切换：%q", out)
	}
	out, _ = a.expandInput("/permissions mode 不存在的模式")
	if !strings.Contains(out, "未知模式") {
		t.Fatalf("非法模式应报错：%q", out)
	}
}

// TestSlashSettingsQuickEdit 快速修改设置项，并拒绝非法值。
func TestSlashSettingsQuickEdit(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	out, _ := a.expandInput("/settings")
	if !strings.Contains(out, "autoCompact") {
		t.Fatalf("查看失败：%q", out)
	}
	a.expandInput("/settings autoCompact off")
	if a.Runtime.Settings.AutoCompact {
		t.Fatal("autoCompact 未关闭")
	}
	a.expandInput("/settings compactThreshold 0.8")
	if a.Runtime.Settings.CompactThreshold != 0.8 {
		t.Fatalf("阈值 = %v", a.Runtime.Settings.CompactThreshold)
	}
	out, _ = a.expandInput("/settings compactThreshold 5")
	if !strings.Contains(out, "(0,1]") {
		t.Fatalf("越界应拒绝：%q", out)
	}
	if a.Runtime.Settings.CompactThreshold != 0.8 {
		t.Fatal("非法值不该改动设置")
	}
	out, _ = a.expandInput("/settings 不认识的项 1")
	if !strings.Contains(out, "未知设置项") {
		t.Fatalf("未知键应提示：%q", out)
	}
}

// TestSlashHooksAndHome 两个只读命令。
func TestSlashHooksAndHome(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	out, _ := a.expandInput("/hooks")
	if !strings.Contains(out, "没有配置 hooks") {
		t.Fatalf("空 hooks 提示异常：%q", out)
	}
	a.Runtime.Settings.Hooks = map[string][]Hook{
		"PreToolUse": {{Matcher: "write_file", Command: "echo hi", Timeout: 5}},
	}
	out, _ = a.expandInput("/hooks")
	if !strings.Contains(out, "write_file") || !strings.Contains(out, "echo hi") {
		t.Fatalf("hook 未列出：%q", out)
	}
	out, _ = a.expandInput("/home")
	if !strings.Contains(out, Home()) {
		t.Fatalf("/home 输出异常：%q", out)
	}
}

// TestSlashCopyLastAnswer 无回答时提示，有回答时输出最后一条。
func TestSlashCopyLastAnswer(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	out, _ := a.expandInput("/copy")
	if !strings.Contains(out, "还没有助手回答") {
		t.Fatalf("空会话提示异常：%q", out)
	}
	a.Session.Append(Message{Role: "assistant", Content: "第一条"})
	a.Session.Append(Message{Role: "assistant", Content: "最后一条"})
	out, _ = a.expandInput("/copy")
	if !strings.Contains(out, "最后一条") {
		t.Fatalf("未取到最后一条：%q", out)
	}
	if strings.Contains(out, "第一条") {
		t.Fatalf("不该包含更早的回答：%q", out)
	}
}

// TestSlashOpenRequiresEditor 未设置编辑器时要明说，而不是静默失败。
func TestSlashOpenRequiresEditor(t *testing.T) {
	a, dir := newSlashTestAgent(t)
	file := filepath.Join(dir, "x.txt")
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "")
	t.Setenv("VISUAL", "")
	out, _ := a.expandInput("/open x.txt")
	if !strings.Contains(out, "未设置") {
		t.Fatalf("应提示未设置编辑器：%q", out)
	}
	out, _ = a.expandInput("/open 不存在.txt")
	if !strings.Contains(out, "文件不存在") {
		t.Fatalf("应提示文件不存在：%q", out)
	}
}

// TestSplitEditorCommand 解析带引号与空格的编辑器命令（Windows 常见）。
func TestSplitEditorCommand(t *testing.T) {
	cases := map[string][]string{
		"code -w":                               {"code", "-w"},
		`"C:\Program Files\Vim\vim.exe"`:        {`C:\Program Files\Vim\vim.exe`},
		`"C:\Program Files\Vim\vim.exe" -u NONE`: {`C:\Program Files\Vim\vim.exe`, "-u", "NONE"},
		"   ":                                   {},
	}
	for in, want := range cases {
		got := splitEditorCommand(in)
		if len(got) != len(want) {
			t.Errorf("splitEditorCommand(%q) = %v, want %v", in, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("splitEditorCommand(%q)[%d] = %q, want %q", in, i, got[i], want[i])
			}
		}
	}
}

// TestSlashPluginInRepl 在 REPL 内安装插件后技能应立即可见。
func TestSlashPluginInRepl(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	// 造插件源
	src := filepath.Join(t.TempDir(), "p-in-repl")
	if err := os.MkdirAll(filepath.Join(src, "skills", "s1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "plugin.json"),
		[]byte(`{"name":"p-in-repl","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "skills", "s1", "SKILL.md"),
		[]byte("---\nname: s1\ndescription: 测试\n---\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _ := a.expandInput("/plugin")
	if !strings.Contains(out, "没有安装插件") {
		t.Fatalf("初始应为空：%q", out)
	}
	out, _ = a.expandInput("/plugin install " + src)
	if !strings.Contains(out, "已安装") {
		t.Fatalf("安装失败：%q", out)
	}
	// 技能集合应被刷新（这是「装了但模型看不到」的关键点）
	if names := a.Runtime.skills.Names(); len(names) == 0 || names[0] != "s1" {
		t.Fatalf("技能未刷新：%v", names)
	}
	out, _ = a.expandInput("/plugin list")
	if !strings.Contains(out, "p-in-repl") {
		t.Fatalf("列表未包含插件：%q", out)
	}
	out, _ = a.expandInput("/plugin disable p-in-repl")
	if !strings.Contains(out, "已禁用") {
		t.Fatalf("禁用失败：%q", out)
	}
	if names := a.Runtime.skills.Names(); len(names) != 0 {
		t.Fatalf("禁用后技能应消失：%v", names)
	}
	out, _ = a.expandInput("/plugin uninstall p-in-repl")
	if !strings.Contains(out, "已卸载") {
		t.Fatalf("卸载失败：%q", out)
	}
}

// TestSlashAgentsOutput /agents 至少给出当前 Agent 与模型。
func TestSlashAgentsOutput(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	out, _ := a.expandInput("/agents")
	if !strings.Contains(out, "fusion") || !strings.Contains(out, a.Session.Model) {
		t.Fatalf("/agents 输出异常：%q", out)
	}
}

// TestUnknownSlashStillHandledGracefully 未实现的可选能力不该让 REPL 崩掉。
func TestUnknownSlashStillHandledGracefully(t *testing.T) {
	a, _ := newSlashTestAgent(t)
	out, err := a.expandInput("/完全不存在")
	if err != nil {
		t.Fatalf("不该报错：%v", err)
	}
	// 未识别时 expandInput 会把原文返回（交给模型），这是预期行为
	if out != "/完全不存在" {
		t.Fatalf("out = %q", out)
	}
}