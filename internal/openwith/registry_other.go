//go:build !windows

package openwith

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// applyPlatformAttr 在类 Unix 上无需额外属性（不弹窗问题不存在）。
func applyPlatformAttr(cmd *exec.Cmd) {}

// defaultRunQuery 在非 Windows 上不读注册表。
func defaultRunQuery(key string) []string { return nil }

// systemApps 在 macOS / Linux 上探测「系统已注册的打开方式」：
//   - macOS：`open -a <名字>` 用应用名启动，列出常见应用；
//   - Linux：`xdg-mime query default <mime>` 的结果（没有就走系统默认）。
//
// 刻意不做全盘扫描：列出「这台机器装了什么」是启动器的职责，
// 我们要的只是「这个文件还能换个谁打开」，条目太多反而难选。
func systemApps(path string) []App {
	if runtime.GOOS != "darwin" {
		return linuxApps(path)
	}
	names := []struct{ id, name string }{
		{"textedit", "TextEdit"},
		{"vscode", "Visual Studio Code"},
		{"cursor", "Cursor"},
		{"typora", "Typora"},
		{"preview", "Preview"},
		{"numbers", "Numbers"},
		{"pages", "Pages"},
	}
	out := make([]App, 0, len(names))
	for _, n := range names {
		out = append(out, App{
			ID: n.id, Name: n.name, Kind: "registry", Source: "registry",
			Available: true, openName: n.name,
		})
	}
	return out
}

// linuxApps 用 xdg-mime 解析该扩展名对应的默认应用。
func linuxApps(path string) []App {
	mime := linuxMime(path)
	desktop := xdgDefault(mime)
	if desktop == "" {
		return nil
	}
	// Linux 上换个程序打开需要桌面项，这里只把「系统默认」那一项标出来；
	// 具体启动仍走 xdg-open（它认 MIME 关联），不猜 .desktop 里的 Exec。
	return []App{{
		ID:        slug(desktop),
		Name:      strings.TrimSuffix(desktop, ".desktop"),
		Kind:      "registry",
		Source:    "registry",
		Available: true,
		Note:      "系统默认关联（" + mime + "）",
	}}
}

func linuxMime(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "text/markdown"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return "image/png"
	case ".pdf":
		return "application/pdf"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	return "text/plain"
}

// xdgDefault 返回某个 mime 的默认 desktop 文件名（没有则空）。
func xdgDefault(mime string) string {
	out, err := exec.Command("xdg-mime", "query", "default", mime).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}