// Package openwith 回答「这个文件可以用哪些程序打开」，并负责安全地启动其中一个。
//
// 为什么需要单独一个包：
//   - 前端要的是「一列可选的应用」，不是「一条命令」；
//   - 安全边界必须留在后端：接口只接受**候选列表里的 id**，
//     绝不接受客户端传来的可执行文件路径或命令行（那等于开一个任意执行口子）；
//   - 平台差异（Windows 注册表 / macOS /Applications / Linux xdg-mime）
//     不该掺进 HTTP 代码，也不该让前端去猜。
//
// 依赖：只用标准库（Windows 的「打开方式」列表走 `reg query`，不引注册表库），
// 保持 Go 直接依赖仍为 2 个。
package openwith

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/filereader"
)

// DefaultID 是「用系统默认关联程序打开」的固定 id（与 v3.0.0 行为一致）。
const DefaultID = "default"

// App 是一个可选的「打开方式」。
type App struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	// Kind: default | editor | office | browser | image | pdf | terminal
	Kind      string `json:"kind"`
	Available bool   `json:"available"`
	// Source: builtin（默认）| registry（系统「打开方式」）| path（探测到安装）
	Source string `json:"source"`
	// Note 说明「为什么不可用 / 为什么没列出来」，前端直接展示。
	Note string `json:"note,omitempty"`
	// Command 是可执行文件的绝对路径，**不返回给前端**（前端只传 ID）。
	Command string `json:"-"`
	// Args 是调用时固定附加在文件路径之前的参数。
	Args []string `json:"-"`
	// openName 是 macOS 用 `open -a <name>` 时的应用名。
	openName string
}

// lookPath 可在测试里替换（避免断言依赖运行机器装了哪些软件）。
var lookPath = exec.LookPath

// runQuery 也可替换：Windows 的 `reg query` 在测试里不应真的打注册表。
var runQuery = defaultRunQuery

var (
	cacheMu sync.Mutex
	cache   = map[string]cacheEntry{}
)

type cacheEntry struct {
	at   time.Time
	apps []App
}

// cacheTTL 是候选列表的缓存时间：每次点文件都读一次注册表会让侧栏明显变慢，
// 但用户装完新软件后不应该等太久才能看到。
const cacheTTL = 60 * time.Second

// Detect 返回该文件可用的打开方式（第一项一定是「系统默认应用」）。
func Detect(path string) []App {
	ext := strings.ToLower(filepath.Ext(path))
	cacheMu.Lock()
	if e, ok := cache[ext]; ok && time.Since(e.at) < cacheTTL {
		out := append([]App(nil), e.apps...)
		cacheMu.Unlock()
		return out
	}
	cacheMu.Unlock()

	kind := filereader.KindFor(path)
	apps := []App{{ID: DefaultID, Name: "系统默认应用", Kind: "default", Available: true, Source: "builtin"}}
	// 系统「打开方式」列表优先：那是用户机器上真的注册过的程序。
	apps = append(apps, systemApps(path)...)
	// 再补常见应用：注册表常常只有 default 一项，只靠它会出现「下拉里只有一项」。
	apps = append(apps, knownApps(kind, filepath.Ext(path))...)

	apps = dedupe(apps)
	sort.SliceStable(apps, func(i, j int) bool {
		if weight(apps[i]) != weight(apps[j]) {
			return weight(apps[i]) < weight(apps[j])
		}
		// 可用的排前面：不可用的（未安装）放最后，免得占满下拉
		if apps[i].Available != apps[j].Available {
			return apps[i].Available
		}
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})

	cacheMu.Lock()
	cache[ext] = cacheEntry{at: time.Now(), apps: append([]App(nil), apps...)}
	cacheMu.Unlock()
	return apps
}

func weight(a App) int {
	switch a.Source {
	case "builtin":
		return 0
	case "registry":
		return 1
	default:
		return 2
	}
}

// Resolve 按 id 找到候选；找不到就报错并列出可用 id。
//
// 这是「只认白名单」的落点：即使有人手搓请求，也无法让后端执行任意程序。
func Resolve(path, id string) (App, error) {
	apps := Detect(path)
	id = strings.TrimSpace(id)
	if id == "" {
		id = DefaultID
	}
	for _, a := range apps {
		if a.ID != id {
			continue
		}
		if !a.Available {
			return App{}, fmt.Errorf("「%s」当前不可用%s", a.Name, noteSuffix(a.Note))
		}
		return a, nil
	}
	ids := make([]string, 0, len(apps))
	for _, a := range apps {
		if a.Available {
			ids = append(ids, a.ID)
		}
	}
	return App{}, fmt.Errorf("未知的打开方式「%s」；可用：%s", id, strings.Join(ids, ", "))
}

func noteSuffix(n string) string {
	if n == "" {
		return ""
	}
	return "（" + n + "）"
}

// Launch 启动应用打开文件，返回已启动的命令（调用方负责 Wait）。
func Launch(a App, path string) (*exec.Cmd, error) {
	if a.ID == DefaultID || (a.Command == "" && a.openName == "") {
		return systemDefault(path)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		args := append(append([]string{}, a.Args...), path)
		if isScript(a.Command) {
			// .cmd/.bat 不能直接 CreateProcess，必须经 cmd /c。
			line := append([]string{a.Command}, args...)
			cmd = exec.Command("cmd", "/c", quoteWin(line))
		} else {
			// 可执行文件 + 路径各自独立参数：路径里有空格也不会被拆开。
			cmd = exec.Command(a.Command, args...)
		}
	case "darwin":
		args := []string{"-a", a.openName}
		if a.openName == "" {
			args = append([]string{}, a.Args...)
		}
		args = append(args, path)
		cmd = exec.Command("open", args...)
	default:
		args := append(append([]string{}, a.Args...), path)
		cmd = exec.Command(a.Command, args...)
	}
	applyPlatformAttr(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func isScript(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".cmd", ".bat":
		return true
	}
	return false
}

// quoteWin 给一条命令行加引号（cmd /c 的解析规则与 posix shell 不同）。
func quoteWin(parts []string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			out = append(out, `""`)
			continue
		}
		if strings.ContainsAny(p, " \t") && !strings.HasPrefix(p, `"`) {
			out = append(out, `"`+strings.ReplaceAll(p, `"`, `\"`)+`"`)
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, " ")
}

// systemDefault 是 v3.0.0 的行为：用系统默认关联程序打开。
func systemDefault(path string) (*exec.Cmd, error) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		if _, err := lookPath("xdg-open"); err != nil {
			return nil, fmt.Errorf("当前系统没有 xdg-open，无法自动打开；文件路径：%s", path)
		}
		cmd = exec.Command("xdg-open", path)
	}
	applyPlatformAttr(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

// dedupe 按可执行路径（大小写不敏感）去重，保留先出现的（注册表优先）。
func dedupe(apps []App) []App {
	seen := map[string]bool{}
	out := make([]App, 0, len(apps))
	for _, a := range apps {
		key := strings.ToLower(filepath.Clean(a.Command))
		if a.ID == DefaultID {
			key = "default"
		}
		if key == "" {
			key = "id:" + a.ID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, a)
	}
	return out
}

// existsFile 判断绝对路径是否真的存在（用于「探测到的安装路径」）。
func existsFile(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// expand 展开 %VAR%（Windows）与 ~，便于把常见安装路径写成可读形式。
func expand(p string) string {
	p = os.ExpandEnv(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), string(os.PathSeparator)))
		}
	}
	return p
}

// slug 把可执行文件名转成稳定的 id（不含路径，避免把本机目录暴露在 URL 里）。
func slug(exe string) string {
	base := strings.ToLower(filepath.Base(exe))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = "app"
	}
	return s
}

// candidate 是「常见应用」的一条探测规则。
type candidate struct {
	ID    string
	Name  string
	Kind  string
	Exe   string   // PATH 里的名字
	Paths []string // 常见安装路径（可含 %VAR%）
	Args  []string
	// ForExt 非空时只在特定扩展名下出现（如 typora 只对 md 有意义）
	ForExt []string
	// Kinds 非空时只在特定文件类型下出现
	Kinds []string
}

// knownApps 把候选规则变成实际列表（PATH 命中或安装路径存在才算可用）。
//
// 不可用的条目**也返回**（Available=false + Note）：前端能解释
// 「为什么这里没有 VS Code」，比静默消失更有用。
func knownApps(kind, ext string) []App {
	ext = strings.ToLower(ext)
	var out []App
	for _, c := range candidates() {
		if len(c.ForExt) > 0 && !containsFold(c.ForExt, ext) {
			continue
		}
		if len(c.Kinds) > 0 && !containsFold(c.Kinds, kind) {
			continue
		}
		app := App{ID: c.ID, Name: c.Name, Kind: c.Kind, Source: "path", Args: c.Args}
		if p, err := lookPath(c.Exe); err == nil && p != "" {
			app.Command = p
			app.Available = true
			out = append(out, app)
			continue
		}
		var found string
		for _, raw := range c.Paths {
			p := expand(raw)
			if existsFile(p) || existsFile(p+".exe") {
				if !existsFile(p) {
					p += ".exe"
				}
				found = p
				break
			}
		}
		if found != "" {
			app.Command = found
			app.Available = true
			out = append(out, app)
			continue
		}
		app.Note = "未检测到安装"
		out = append(out, app)
	}
	return out
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// candidates 是「常见应用」白名单（顺序即下拉里的顺序）。
// 只列真正通用的程序：一个没人装的清单只会让下拉变长。
func candidates() []candidate {
	return []candidate{
		// 编辑器
		{ID: "vscode", Name: "VS Code", Kind: "editor", Exe: "code",
			Paths: []string{`%LOCALAPPDATA%\Programs\Microsoft VS Code\Code.exe`, `%ProgramFiles%\Microsoft VS Code\Code.exe`}},
		{ID: "cursor", Name: "Cursor", Kind: "editor", Exe: "cursor",
			Paths: []string{`%LOCALAPPDATA%\Programs\cursor\Cursor.exe`}},
		{ID: "notepadpp", Name: "Notepad++", Kind: "editor", Exe: "notepad++",
			Paths: []string{`%ProgramFiles%\Notepad++\notepad++.exe`, `%ProgramFiles(x86)%\Notepad++\notepad++.exe`}},
		{ID: "sublime", Name: "Sublime Text", Kind: "editor", Exe: "subl",
			Paths: []string{`%ProgramFiles%\Sublime Text\sublime_text.exe`}},
		{ID: "typora", Name: "Typora", Kind: "editor", Exe: "typora",
			Paths:  []string{`%LOCALAPPDATA%\Programs\Typora\Typora.exe`, `%ProgramFiles%\Typora\Typora.exe`},
			ForExt: []string{".md", ".markdown", ".mdown"}},
		// 文本 / 系统工具
		{ID: "notepad", Name: "记事本", Kind: "editor", Exe: "notepad",
			Paths: []string{`%SystemRoot%\notepad.exe`, `%SystemRoot%\system32\notepad.exe`},
			Kinds: []string{"text", "code", "markdown", "csv"}},
		{ID: "mspaint", Name: "画图", Kind: "image", Exe: "mspaint",
			Paths: []string{`%SystemRoot%\system32\mspaint.exe`},
			Kinds: []string{"image"}},
		// Office
		{ID: "winword", Name: "Word", Kind: "office", Exe: "winword",
			Paths: []string{`%ProgramFiles%\Microsoft Office\root\Office16\WINWORD.EXE`, `%ProgramFiles(x86)%\Microsoft Office\root\Office16\WINWORD.EXE`},
			ForExt: []string{".doc", ".docx", ".rtf", ".odt", ".txt", ".md"}},
		{ID: "excel", Name: "Excel", Kind: "office", Exe: "excel",
			Paths: []string{`%ProgramFiles%\Microsoft Office\root\Office16\EXCEL.EXE`, `%ProgramFiles(x86)%\Microsoft Office\root\Office16\EXCEL.EXE`},
			ForExt: []string{".xls", ".xlsx", ".xlsm", ".csv", ".tsv"}},
		{ID: "powerpnt", Name: "PowerPoint", Kind: "office", Exe: "powerpnt",
			Paths: []string{`%ProgramFiles%\Microsoft Office\root\Office16\POWERPNT.EXE`, `%ProgramFiles(x86)%\Microsoft Office\root\Office16\POWERPNT.EXE`},
			ForExt: []string{".ppt", ".pptx"}},
		{ID: "wps", Name: "WPS Office", Kind: "office", Exe: "wps",
			Paths: []string{`%LOCALAPPDATA%\Kingsoft\WPS Office\ksolaunch.exe`, `%ProgramFiles%\Kingsoft\WPS Office\ksolaunch.exe`},
			ForExt: []string{".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".csv", ".txt", ".md"}},
		// PDF
		{ID: "sumatrapdf", Name: "SumatraPDF", Kind: "pdf", Exe: "SumatraPDF",
			Paths:  []string{`%ProgramFiles%\SumatraPDF\SumatraPDF.exe`, `%LOCALAPPDATA%\SumatraPDF\SumatraPDF.exe`},
			ForExt: []string{".pdf"}},
		// 浏览器（看 md / pdf / 图片都常用）
		{ID: "msedge", Name: "Edge", Kind: "browser", Exe: "msedge",
			Paths: []string{`%ProgramFiles(x86)%\Microsoft\Edge\Application\msedge.exe`, `%ProgramFiles%\Microsoft\Edge\Application\msedge.exe`},
			Kinds: []string{"markdown", "text", "code", "image", "legacy"}},
		{ID: "chrome", Name: "Chrome", Kind: "browser", Exe: "chrome",
			Paths: []string{`%ProgramFiles%\Google\Chrome\Application\chrome.exe`, `%ProgramFiles(x86)%\Google\Chrome\Application\chrome.exe`, `%LOCALAPPDATA%\Google\Chrome\Application\chrome.exe`},
			Kinds: []string{"markdown", "text", "code", "image", "legacy"}},
		{ID: "firefox", Name: "Firefox", Kind: "browser", Exe: "firefox",
			Paths: []string{`%ProgramFiles%\Mozilla Firefox\firefox.exe`, `%ProgramFiles(x86)%\Mozilla Firefox\firefox.exe`},
			Kinds: []string{"markdown", "text", "code", "image", "legacy"}},
		// 终端（看日志时方便）
		{ID: "wt", Name: "Windows Terminal", Kind: "terminal", Exe: "wt",
			Paths: []string{`%LOCALAPPDATA%\Microsoft\WindowsApps\wt.exe`},
			Kinds: []string{"text", "code"}},
	}
}