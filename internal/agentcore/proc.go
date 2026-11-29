package agentcore

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// shellCommandCtx 按平台构造一个带超时/取消的 shell 命令。
//
// 为什么统一走 exec.CommandContext：Go 1.20+ 对「手工设置 Cancel 但不是
// CommandContext 创建」的 Cmd 会直接拒绝 Start（exec: command with a non-nil
// Cancel was not created with CommandContext）。早期用 Cancel 手写超时，
// 结果 hook 全部静默失败（PostToolUse 输出永远附加不上），这里改成正规做法。
func shellCommandCtx(ctx context.Context, shell, command string) *exec.Cmd {
	sh := strings.TrimSpace(shell)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		switch {
		case sh == "" || strings.EqualFold(sh, "cmd") || strings.EqualFold(sh, "cmd.exe"):
			cmd = exec.CommandContext(ctx, "cmd", "/c", command)
		case strings.Contains(strings.ToLower(sh), "powershell") || strings.Contains(strings.ToLower(sh), "pwsh"):
			cmd = exec.CommandContext(ctx, sh, "-NoProfile", "-Command", command)
		default:
			cmd = exec.CommandContext(ctx, sh, "-c", command)
		}
	} else {
		if sh == "" {
			sh = "/bin/sh"
		}
		cmd = exec.CommandContext(ctx, sh, "-c", command)
	}
	// 进程被杀后，管道读取最多再等 2 秒，避免 Wait 永久挂住
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// shellCommand 是不带超时的便捷封装。
func shellCommand(shell, command string) *exec.Cmd {
	return shellCommandCtx(context.Background(), shell, command)
}
