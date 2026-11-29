package openwith

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 「用哪个程序打开」这一层的测试重心在**安全边界**上：
// 接口只认候选 id、不接受可执行路径；参数拼装不把路径拆开。

// stubLookPath 让探测结果与运行机器装了什么无关。
func stubLookPath(hits map[string]string) func() {
	old := lookPath
	lookPath = func(name string) (string, error) {
		if p, ok := hits[strings.ToLower(name)]; ok {
			return p, nil
		}
		return "", os.ErrNotExist
	}
	return func() { lookPath = old }
}

func resetCache() {
	cacheMu.Lock()
	cache = map[string]cacheEntry{}
	cacheMu.Unlock()
}

func TestDetectAlwaysHasDefault(t *testing.T) {
	defer stubLookPath(map[string]string{})()
	resetCache()
	dir := t.TempDir()
	p := filepath.Join(dir, "a.unknownext")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	apps := Detect(p)
	if len(apps) == 0 || apps[0].ID != DefaultID {
		t.Fatalf("第一项必须是系统默认应用，实际 %+v", apps)
	}
	if !apps[0].Available {
		t.Error("系统默认应用必须可用")
	}
}

// 不可用的条目也要返回（带 Note）：前端可以解释「为什么没有 VS Code」，
// 静默消失会让用户以为功能没做。
func TestDetectKeepsUnavailableWithNote(t *testing.T) {
	defer stubLookPath(map[string]string{})()
	resetCache()
	p := filepath.Join(t.TempDir(), "n.md")
	if err := os.WriteFile(p, []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	apps := Detect(p)
	var vscode *App
	for i := range apps {
		if apps[i].ID == "vscode" {
			vscode = &apps[i]
		}
	}
	if vscode == nil {
		t.Fatalf("md 文件应出现 vscode 候选（可用或不可用都要有）：%+v", apps)
	}
	if vscode.Available {
		t.Error("未装时不应标为可用")
	}
	if !strings.Contains(vscode.Note, "未检测到安装") {
		t.Errorf("应说明原因，实际 %q", vscode.Note)
	}
}

// 探测到的应用要标为可用，且 Command 指向真实可执行文件（不下发前端）。
func TestDetectMarksFoundAppAvailable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "code.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	defer stubLookPath(map[string]string{"code": exe})()
	resetCache()
	p := filepath.Join(dir, "n.md")
	if err := os.WriteFile(p, []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	apps := Detect(p)
	var hit *App
	for i := range apps {
		if apps[i].ID == "vscode" {
			hit = &apps[i]
		}
	}
	if hit == nil || !hit.Available || hit.Command != exe {
		t.Fatalf("应探测到 vscode：%+v", hit)
	}
}

// 只按「文件类型」出现：typora 不该出现在 .go 文件的下拉里。
func TestDetectFiltersByExt(t *testing.T) {
	defer stubLookPath(map[string]string{})()
	resetCache()
	dir := t.TempDir()
	goFile := filepath.Join(dir, "a.go")
	if err := os.WriteFile(goFile, []byte("package x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, a := range Detect(goFile) {
		if a.ID == "typora" || a.ID == "winword" || a.ID == "excel" {
			t.Errorf("%s 不应出现在 .go 的候选里", a.ID)
		}
	}
}

// Resolve：未知 id 必须报错并列出可用项；空 id 视为「系统默认」。
func TestResolveRejectsUnknown(t *testing.T) {
	defer stubLookPath(map[string]string{})()
	resetCache()
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(p, `C:\Windows\System32\calc.exe`); err == nil {
		t.Fatal("未知 id 必须被拒（不接受可执行路径）")
	} else if !strings.Contains(err.Error(), "可用") {
		t.Errorf("错误应列出可用项，实际 %q", err.Error())
	}
	a, err := Resolve(p, "")
	if err != nil || a.ID != DefaultID {
		t.Fatalf("空 id 应解析为系统默认：%+v %v", a, err)
	}
}

// 未安装的候选被选中时要说明「不可用」，而不是静默失败。
func TestResolveExplainsUnavailable(t *testing.T) {
	defer stubLookPath(map[string]string{})()
	resetCache()
	p := filepath.Join(t.TempDir(), "a.md")
	if err := os.WriteFile(p, []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(p, "vscode"); err == nil || !strings.Contains(err.Error(), "不可用") {
		t.Fatalf("应提示不可用，实际 %v", err)
	}
}

// 缓存按扩展名生效：同一扩展名第二次不再重算（否则侧栏每次点文件都读注册表）。
func TestDetectCachesByExt(t *testing.T) {
	calls := 0
	old := lookPath
	lookPath = func(name string) (string, error) {
		calls++
		return "", os.ErrNotExist
	}
	defer func() { lookPath = old }()
	resetCache()
	dir := t.TempDir()
	a := filepath.Join(dir, "a.md")
	b := filepath.Join(dir, "b.md")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("# x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	Detect(a)
	first := calls
	Detect(b)
	if calls != first {
		t.Fatalf("同扩展名应命中缓存：%d → %d", first, calls)
	}
}

// quoteWin 是 .cmd/.bat 的启动路径：带空格的路径必须整体被引号包住，
// 否则 cmd 会把 `C:\Program Files\x.cmd` 拆成两个参数（真实踩过）。
func TestQuoteWinWrapsSpaces(t *testing.T) {
	got := quoteWin([]string{`C:\Program Files\a.cmd`, `D:\my docs\x.md`})
	if !strings.Contains(got, `"C:\Program Files\a.cmd"`) {
		t.Errorf("可执行文件应被引号包住：%s", got)
	}
	if !strings.Contains(got, `"D:\my docs\x.md"`) {
		t.Errorf("文件路径应被引号包住：%s", got)
	}
}

// dedupe：同一可执行文件只留一条（PATH 与安装路径可能命中同一个）。
func TestDedupeByCommand(t *testing.T) {
	apps := []App{
		{ID: "a", Command: `C:\x\code.exe`},
		{ID: "b", Command: `c:\X\CODE.EXE`},
		{ID: DefaultID},
		{ID: DefaultID},
	}
	got := dedupe(apps)
	if len(got) != 2 {
		t.Fatalf("应去重到 2 条（一个 exe + 一个 default），实际 %d：%+v", len(got), got)
	}
}

// slug 用于把 exe 名转成 URL 安全 id，不暴露本机路径。
func TestSlugIsPathFree(t *testing.T) {
	for _, in := range []string{`C:\Program Files\X\My App.exe`, "notepad++.exe", "中文.exe"} {
		s := slug(in)
		if strings.ContainsAny(s, `\/: `) {
			t.Errorf("id 不应含路径或空格：%q → %q", in, s)
		}
		if s == "" {
			t.Errorf("%q 的 slug 为空", in)
		}
	}
}

// Windows 专属的注册表解析：只在 Windows 上跑（reg query 的输出格式是平台事实）。
func TestParseCommandLineStripsFilePlaceholder(t *testing.T) {
	exe, args := parseCommandLine(`"C:\Program Files\App\app.exe" /open "%1"`)
	if exe != `C:\Program Files\App\app.exe` {
		t.Errorf("exe=%q", exe)
	}
	for _, a := range args {
		if strings.Contains(a, "%1") {
			t.Errorf("文件占位符 %%%%1 不该当成固定参数：%v", args)
		}
	}
}

func TestSplitRegLine(t *testing.T) {
	if _, d := splitRegLine(`    (Default)    REG_SZ    "C:\x\a.exe" "%1"`); d == "" {
		t.Error("应能取到 REG_SZ 的值")
	}
	if n, d := splitRegLine("    a    REG_SZ    code.exe"); n != "a" || d != "code.exe" {
		t.Errorf("name=%q data=%q", n, d)
	}
}

// 非 Windows 上不应尝试注册表（systemApps 走平台分支）。
func TestSystemAppsNotPanic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.md")
	if err := os.WriteFile(p, []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = systemApps(p)
	if runtime.GOOS != "windows" && len(systemApps(p)) > 200 {
		t.Error("非 Windows 不应返回大量条目")
	}
}