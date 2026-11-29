//go:build windows

package openwith

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// applyPlatformAttr 让子进程不弹控制台窗口。
//
// 为什么必须有：面板是 GUI 形态（无控制台），起 `cmd /c start` 时
// 会闪一个黑窗——用户看到的是「点了一下，屏幕闪了一下，然后没反应」。
func applyPlatformAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// systemApps 读 Windows 的「打开方式」列表。
//
// 两个来源都要读，缺一个就会漏：
//   - HKCU\...\FileExts\<ext>\OpenWithList：「右键 → 打开方式」里显示的那些；
//   - HKCR\Applications\<exe>\shell\open\command：应用自己注册的启动命令。
//
// 只用 `reg query`（系统自带），不引注册表库，保持零新增依赖。
func systemApps(path string) []App {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []App

	// 1) OpenWithList：值是字母键（a/b/c），数据是 exe 名；默认项在键名下。
	out = append(out, regOpenWithList(`HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\`+ext+`\OpenWithList`, seen)...)
	out = append(out, regOpenWithList(`HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\`+ext+`\OpenWithProgids`, seen)...)

	// 2) 已注册应用：拿它的 command 才是真正能启动的东西。
	for _, a := range out {
		if a.Command != "" || a.ID == "" {
			continue
		}
		exe := a.openName // 这里临时存 exe 名，下面解析成命令
		if exe == "" {
			continue
		}
		if cmdLine := regAppCommand(exe); cmdLine != "" {
			if exePath, args := parseCommandLine(cmdLine); exePath != "" {
				a.Command = exePath
				a.Args = args
				a.Available = true
				a.Source = "registry"
			}
		}
		for i := range out {
			if out[i].ID == a.ID {
				out[i] = a
			}
		}
	}
	// 解析不到命令的条目没有意义（点了也起不来），直接丢掉。
	clean := make([]App, 0, len(out))
	for _, a := range out {
		if a.Command != "" && existsFile(a.Command) {
			clean = append(clean, a)
		}
	}
	return clean
}

// regOpenWithList 读一个 OpenWith* 键下的可执行文件名。
func regOpenWithList(key string, seen map[string]bool) []App {
	lines := runQuery(key)
	var out []App
	for _, ln := range lines {
		val, data := splitRegLine(ln)
		if data == "" || strings.EqualFold(val, "MRUList") {
			continue
		}
		name := strings.TrimSpace(data)
		if !strings.EqualFold(filepath.Ext(name), ".exe") {
			continue
		}
		keyLower := strings.ToLower(name)
		if seen[keyLower] {
			continue
		}
		seen[keyLower] = true
		out = append(out, App{
			ID:       slug(name),
			Name:     prettyName(name),
			Kind:     "registry",
			Source:   "registry",
			openName: name,
			Note:     "来自系统「打开方式」",
		})
	}
	return out
}

// regAppCommand 查 HKCR\Applications\<exe>\shell\open\command 的默认值。
func regAppCommand(exe string) string {
	lines := runQuery(`HKCR\Applications\` + exe + `\shell\open\command`)
	for _, ln := range lines {
		if !strings.Contains(ln, "REG_SZ") && !strings.Contains(ln, "REG_EXPAND_SZ") {
			continue
		}
		_, data := splitRegLine(ln)
		if data != "" {
			return data
		}
	}
	return ""
}

// splitRegLine 拆 `    name    REG_SZ    data`；没有名称时（默认值）name 为空。
func splitRegLine(ln string) (name, data string) {
	i := strings.Index(ln, "REG_SZ")
	if i < 0 {
		i = strings.Index(ln, "REG_EXPAND_SZ")
	}
	if i < 0 {
		return "", ""
	}
	data = strings.TrimSpace(ln[i+len("REG_SZ"):])
	if strings.HasPrefix(ln, "    REG_") {
		return "", data
	}
	name = strings.TrimSpace(ln[:i])
	return name, data
}

// parseCommandLine 把 `"C:\x\app.exe" /flag "%1"` 拆成可执行文件与固定参数。
func parseCommandLine(line string) (string, []string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", nil
	}
	var exe string
	rest := ""
	if strings.HasPrefix(line, `"`) {
		if j := strings.Index(line[1:], `"`); j >= 0 {
			exe = line[1 : 1+j]
			rest = strings.TrimSpace(line[j+2:])
		}
	} else if j := strings.IndexAny(line, " \t"); j >= 0 {
		exe = line[:j]
		rest = strings.TrimSpace(line[j+1:])
	} else {
		exe = line
	}
	exe = os.ExpandEnv(strings.TrimSpace(exe))
	var args []string
	for _, f := range strings.Fields(rest) {
		// %1 是「文件占位符」，由我们来传真实路径，不能当成固定参数。
		if strings.Contains(f, "%1") || strings.Contains(f, "%L") || strings.Contains(f, "%l") {
			continue
		}
		args = append(args, f)
	}
	return exe, args
}

// prettyName 把 exe 名转成可读名字（Code.exe → Code）。
func prettyName(exe string) string {
	base := strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
	if base == "" {
		return exe
	}
	return base
}