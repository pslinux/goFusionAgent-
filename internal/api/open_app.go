package api

import (
	"fmt"
	"os/exec"
	"runtime"
)

// openCommand 返回「用系统默认应用打开该文件」的命令。
//
// 每个平台只用最标准的入口，且**绝不拼接 shell**：
//   - Windows：`cmd /c start "" <path>`（start 是 shell 内建，必须经 cmd；
//     空标题参数是必须的，否则带引号的路径会被当成窗口标题）
//   - macOS：`open <path>`
//   - Linux：`xdg-open <path>`
//
// 为什么不允许自定义命令：那等于给面板开一个「能执行任意程序」的接口。
// 文件预览只需要「打开」，不需要「用谁打开」。
func openCommand(path string) (*exec.Cmd, error) {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("cmd", "/c", "start", "", path), nil
	case "darwin":
		return exec.Command("open", path), nil
	default:
		if _, err := exec.LookPath("xdg-open"); err != nil {
			return nil, fmt.Errorf("当前系统没有 xdg-open，无法自动打开；文件路径：%s", path)
		}
		return exec.Command("xdg-open", path), nil
	}
}