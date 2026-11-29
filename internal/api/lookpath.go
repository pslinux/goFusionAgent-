package api

import "os/exec"

// lookPath 是 exec.LookPath 的包装，便于测试替换。
func lookPath(cmd string) (string, error) {
	if cmd == "" {
		return "", exec.ErrNotFound
	}
	return exec.LookPath(cmd)
}
