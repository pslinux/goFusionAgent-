package agentcore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLooksLikeSessionID 锁定 `-c <id>` 防呆的判定边界。
//
// 判错任何一个方向都有代价：把真实提问当成 ID → 用户的问题被吞掉；
// 把 ID 当成提问 → 模型被问「s-xxx 是什么意思」。
func TestLooksLikeSessionID(t *testing.T) {
	yes := []string{"s-37c4e357f9ca", "s-0005d6ca8186", "s-abcdef123456", "s-ABCDEF"}
	no := []string{"", "s-", "hello", "s-xyz", "4+4", "sum", "s-37c4e357f9ca-extra", "--continue"}
	for _, v := range yes {
		if !looksLikeSessionID(v) {
			t.Errorf("looksLikeSessionID(%q) = false, want true", v)
		}
	}
	for _, v := range no {
		if looksLikeSessionID(v) {
			t.Errorf("looksLikeSessionID(%q) = true, want false", v)
		}
	}
}

// TestNormalizeConvID 验证「-c 后误跟 ID」能被纠正并把剩余文本当提问。
func TestNormalizeConvID(t *testing.T) {
	// 典型误用：`-c <id> -p "问题"`。位置参数里连 "-p" 都被粘了进来，
	// 必须剥掉，否则提问会变成字面量 "-p 问题"，模型只能去猜这是什么命令。
	id, rest, hint := normalizeConvID("s-37c4e357f9ca -p 4+4")
	if id != "s-37c4e357f9ca" {
		t.Fatalf("id = %q", id)
	}
	if rest != "4+4" {
		t.Fatalf("rest = %q, want %q（应剥掉游离的 -p）", rest, "4+4")
	}
	if hint == "" {
		t.Fatal("应给出提示，否则用户不知道被纠正了")
	}

	// 只有 ID：这正是 --conversation 的正确用法，不许打扰用户
	id, rest, hint = normalizeConvID("s-37c4e357f9ca")
	if id != "s-37c4e357f9ca" || rest != "" || hint != "" {
		t.Fatalf("纯 ID 不应改写：id=%q rest=%q hint=%q", id, rest, hint)
	}

	// 不像 ID 的值原样返回，且不打扰用户
	id, rest, hint = normalizeConvID("随便一个名字")
	if id != "随便一个名字" || rest != "" || hint != "" {
		t.Fatalf("非 ID 输入不应改写：id=%q rest=%q hint=%q", id, rest, hint)
	}
}

// TestFirstNonEmptyPrompt 显式 -p 必须优先于启发式粘住的文本。
func TestFirstNonEmptyPrompt(t *testing.T) {
	if got := firstNonEmptyPrompt("显式问题", "-p 粘住的"); got != "显式问题" {
		t.Fatalf("got %q", got)
	}
	if got := firstNonEmptyPrompt("", "-p 粘住的"); got != "-p 粘住的" {
		t.Fatalf("got %q", got)
	}
	if got := firstNonEmptyPrompt("  ", "  "); got != "" {
		t.Fatalf("got %q", got)
	}
}

// TestDisableSlashKeepsInputVerbatim 锁定 --disable-slash-commands：
// 以 / 开头的提示词必须原样下发，不能被当成命令吃掉。
func TestDisableSlashKeepsInputVerbatim(t *testing.T) {
	rt := &Runtime{Settings: DefaultSettings(), WorkDir: t.TempDir()}
	sess := NewSession(rt.WorkDir, "m", ModeDefault)
	a := &Agent{Session: sess, Runtime: rt}

	a.DisableSlash = true
	in := "/help 这个斜杠是提示词的一部分"
	got, err := a.expandInput(in)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != in {
		t.Fatalf("expandInput 改写了输入：%q", got)
	}

	// 关闭该开关时，/help 应被当成命令处理（返回帮助文本而不是原样）
	a.DisableSlash = false
	got, err = a.expandInput("/help")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got == "/help" {
		t.Fatal("/help 未被当作命令处理")
	}
	if !strings.Contains(got, "/model") {
		t.Fatalf("帮助内容异常：%q", oneLine(got, 120))
	}
}

// TestPluginLifecycle 覆盖 install → list → disable → enable → uninstall。
//
// 用 FUSION_HOME 指到临时目录，避免污染真实 ~/.fusion。
func TestPluginLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)

	// 造一个插件：plugin.json + skills/demo/SKILL.md
	src := filepath.Join(t.TempDir(), "myplugin")
	if err := os.MkdirAll(filepath.Join(src, "skills", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"myplugin","version":"1.0.0","description":"测试插件"}`
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	skill := "---\nname: demo\ndescription: 一个演示技能\n---\n\n正文\n"
	if err := os.WriteFile(filepath.Join(src, "skills", "demo", "SKILL.md"), []byte(skill), 0o644); err != nil {
		t.Fatal(err)
	}

	// 校验应通过
	problems, err := ValidatePlugin(src, true)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}

	p, err := InstallPlugin(src)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if !p.Enabled {
		t.Fatal("新装插件应默认启用")
	}

	list, err := ListPlugins()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].Name != "myplugin" || !list[0].Enabled {
		t.Fatalf("list = %+v", list)
	}

	// 重复安装必须报错而不是静默覆盖
	if _, err := InstallPlugin(src); err == nil {
		t.Fatal("重复安装应报错")
	}

	if _, err := SetPluginEnabled("myplugin", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	list, _ = ListPlugins()
	if list[0].Enabled {
		t.Fatal("禁用后 Enabled 应为 false")
	}

	// 禁用后不再提供技能
	if roots := PluginSkillRoots(); len(roots) != 0 {
		t.Fatalf("禁用插件不应贡献技能根，得到 %v", roots)
	}
	if _, err := SetPluginEnabled("myplugin", true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if roots := PluginSkillRoots(); len(roots) != 1 {
		t.Fatalf("启用后应有 1 个技能根，得到 %v", roots)
	}

	if err := UninstallPlugin("myplugin"); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	list, _ = ListPlugins()
	if len(list) != 0 {
		t.Fatalf("卸载后列表应为空，得到 %+v", list)
	}
}

// TestPluginSkillAppearsInLoadSkills 验证插件技能真的能被 LoadSkills 发现，
// 否则「装了插件但模型看不到」就是空壳。
func TestPluginSkillAppearsInLoadSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)
	work := t.TempDir()

	dst := filepath.Join(home, "plugins", "p1", "skills", "greeter")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "plugins", "p1", "plugin.json"),
		[]byte(`{"name":"p1","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "SKILL.md"),
		[]byte("---\nname: greeter\ndescription: 打招呼\n---\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "plugins.json"),
		[]byte(`{"plugins":{"p1":{"enabled":true,"version":"1.0.0"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	set := LoadSkills(work, DefaultSettings())
	names := set.Names()
	found := false
	for _, n := range names {
		if n == "greeter" {
			found = true
		}
	}
	if !found {
		t.Fatalf("插件技能未被加载：%v", names)
	}
	body, err := set.View("greeter")
	if err != nil {
		t.Fatalf("view: %v", err)
	}
	if !strings.Contains(body, "打招呼") {
		t.Fatalf("技能内容异常：%q", oneLine(body, 80))
	}
}

// TestMCPAddAndPersist 覆盖 mcp add 的 stdio / http 两种形态与写盘结果。
func TestMCPAddAndPersist(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)

	msg, err := AddMCPServer(MCPAddOptions{Name: "fs", Command: "npx", Args: []string{"-y", "pkg", "/work"}})
	if err != nil {
		t.Fatalf("add stdio: %v", err)
	}
	if !strings.Contains(msg, "stdio") {
		t.Fatalf("msg = %q", msg)
	}

	// URL 自动识别为 http
	if _, err := AddMCPServer(MCPAddOptions{
		Name: "api", Command: "https://example.com/mcp",
		Headers: []string{"Authorization: Bearer T"},
	}); err != nil {
		t.Fatalf("add http: %v", err)
	}

	// 同名重复必须要求 --force
	if _, err := AddMCPServer(MCPAddOptions{Name: "fs", Command: "npx"}); err == nil {
		t.Fatal("重复添加应报错")
	}
	if _, err := AddMCPServer(MCPAddOptions{Name: "fs", Command: "npx", Force: true}); err != nil {
		t.Fatalf("force 覆盖失败：%v", err)
	}

	// 落盘检查：不能丢 args，且 http 要带 url/headers
	b, err := os.ReadFile(filepath.Join(home, "settings.json"))
	if err != nil {
		t.Fatalf("settings.json 未生成：%v", err)
	}
	var saved struct {
		MCPServers map[string]MCPServer `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatalf("settings.json 非法：%v", err)
	}
	if got := saved.MCPServers["fs"].Args; len(got) != 0 {
		t.Fatalf("force 覆盖后 args 应为空（以最后一次为准），得到 %v", got)
	}
	api := saved.MCPServers["api"]
	if api.URL != "https://example.com/mcp" || api.Headers["Authorization"] != "Bearer T" {
		t.Fatalf("http 配置异常：%+v", api)
	}

	// enable/disable
	if err := SetMCPEnabled("fs", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	servers, _ := ListMCPServers()
	if !servers["fs"].Disabled {
		t.Fatal("禁用未生效")
	}

	if err := RemoveMCPServer("fs"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	servers, _ = ListMCPServers()
	if _, ok := servers["fs"]; ok {
		t.Fatal("删除未生效")
	}
}

// TestMCPAddRejectsBadInput 校验必须先于写入：坏配置写进去以后会被静默跳过。
func TestMCPAddRejectsBadInput(t *testing.T) {
	t.Setenv("FUSION_HOME", t.TempDir())

	if _, err := AddMCPServer(MCPAddOptions{Name: "x", Command: ""}); err == nil {
		t.Fatal("空命令应报错")
	}
	if _, err := AddMCPServer(MCPAddOptions{Name: "x", Command: "not-a-url", Type: "http"}); err == nil {
		t.Fatal("http 类型给非 URL 应报错")
	}
	if _, err := AddMCPServer(MCPAddOptions{Name: "x", Command: "npx", Env: []string{"BAD"}}); err == nil {
		t.Fatal("非法 --env 应报错")
	}
	if _, err := AddMCPServer(MCPAddOptions{Name: "y1", Command: "https://e.com/mcp"}); err != nil {
		t.Fatalf("URL 自动识别失败：%v", err)
	}
	if _, err := AddMCPServer(MCPAddOptions{
		Name: "y2", Command: "https://e2.com/mcp", Headers: []string{"NoColon"},
	}); err == nil {
		t.Fatal("非法 --header 应报错")
	}
}

// TestSaveMCPPreservesOtherKeys 确认写 mcpServers 不会顺手清掉用户其它设置。
func TestSaveMCPPreservesOtherKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)

	orig := `{"model":"keep-me","statusLine":{"command":"echo hi"},"custom":{"k":1}}`
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := AddMCPServer(MCPAddOptions{Name: "s1", Command: "echo"}); err != nil {
		t.Fatalf("add: %v", err)
	}

	b, _ := os.ReadFile(filepath.Join(home, "settings.json"))
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("结果非法 JSON：%v", err)
	}
	if got["model"] != "keep-me" {
		t.Fatalf("model 被改动：%v", got["model"])
	}
	if _, ok := got["statusLine"]; !ok {
		t.Fatal("statusLine 丢失")
	}
	if _, ok := got["custom"]; !ok {
		t.Fatal("自定义键丢失")
	}
	if _, ok := got["mcpServers"]; !ok {
		t.Fatal("mcpServers 未写入")
	}
	// 覆盖前应留 .bak
	if _, err := os.Stat(filepath.Join(home, "settings.json.bak")); err != nil {
		t.Fatalf("缺少 .bak 备份：%v", err)
	}
}