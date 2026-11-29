package terminal

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestBuildCommandWrapsCmdShim 验证 npm 风格 .cmd shim 会被 cmd.exe /c 包装
func TestBuildCommandWrapsCmdShim(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅 Windows 存在 .cmd shim")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fakeagent.cmd")
	if err := os.WriteFile(script, []byte("@echo off\r\necho shim-ok\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	name, args, _, warn := buildCommand("cmd.exe", "fakeagent", "")
	if warn != "" {
		t.Fatalf("unexpected warning: %s", warn)
	}
	if !strings.EqualFold(filepath.Base(name), "cmd.exe") {
		t.Fatalf("shim should run through cmd.exe, got %s", name)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(strings.ToLower(joined), "/c") || !strings.Contains(strings.ToLower(joined), "fakeagent.cmd") {
		t.Fatalf("unexpected args: %v", args)
	}

	// 真正通过 PTY 跑一遍，确认 shim 能启动并输出
	m := NewManager("cmd.exe")
	defer m.CloseAll()
	sess, _, err := m.Create(Spec{ID: "shim", Dir: dir, Command: "fakeagent"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	subID, _, stream := sess.Subscribe()
	defer sess.Unsubscribe(subID)

	var out strings.Builder
	deadline := time.After(15 * time.Second)
	for {
		select {
		case msg := <-stream:
			if msg.Type == "output" {
				out.WriteString(msg.Data)
				if strings.Contains(out.String(), "shim-ok") {
					return
				}
			}
			if msg.Type == "status" && msg.Data == "exited" {
				if !strings.Contains(out.String(), "shim-ok") {
					t.Fatalf("shim produced no output: %q", out.String())
				}
				return
			}
		case <-deadline:
			t.Fatalf("timeout, output=%q", out.String())
		}
	}
}
