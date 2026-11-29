//go:build windows

package openwith

import (
	"os/exec"
	"strings"
)

// defaultRunQuery 执行 `reg query <key>` 并返回输出行。
//
// 为什么用 reg.exe 而不是 golang.org/x/sys/windows/registry：
// 本项目刻意把 Go 直接依赖维持在 2 个（go-pty / gorilla/websocket），
// 读注册表只为了「列出打开方式」，不值得多一个平台相关依赖。
func defaultRunQuery(key string) []string {
	cmd := exec.Command("reg", "query", key)
	applyPlatformAttr(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
}