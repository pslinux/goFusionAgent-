package agentcore

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

func getenv(k string) string { return os.Getenv(k) }

func readFileString(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func writeFileString(p, s string) error { return os.WriteFile(p, []byte(s), 0o644) }

// BackgroundTask 是一个后台运行的命令。
type BackgroundTask struct {
	ID        string `json:"id"`
	Command   string `json:"command"`
	Status    string `json:"status"` // running | done | failed | killed
	ExitCode  int    `json:"exitCode"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt,omitempty"`
	Pid       int    `json:"pid,omitempty"`

	lines []string
	err   error
	done  chan struct{}
}

// BackgroundTasks 管理会话内的后台任务（dev server / 长测试等）。
type BackgroundTasks struct {
	mu    sync.Mutex
	seq   int
	items map[string]*BackgroundTask
	order []string
}

// NewBackgroundTasks 构造管理器。
func NewBackgroundTasks() *BackgroundTasks {
	return &BackgroundTasks{items: map[string]*BackgroundTask{}}
}

// Start 启动一个后台命令，返回任务 ID。
func (b *BackgroundTasks) Start(workDir, command, shell string, emit Emitter) string {
	b.mu.Lock()
	b.seq++
	id := fmt.Sprintf("bg-%d", b.seq)
	task := &BackgroundTask{
		ID:        id,
		Command:   command,
		Status:    "running",
		StartedAt: Now(),
		done:      make(chan struct{}),
	}
	b.items[id] = task
	b.order = append(b.order, id)
	b.mu.Unlock()

	var cmd = shellCommand(shell, command)
	cmd.Dir = workDir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		b.finish(task, -1, err)
		return id
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		b.finish(task, -1, err)
		return id
	}
	if err := cmd.Start(); err != nil {
		b.finish(task, -1, err)
		return id
	}
	b.mu.Lock()
	task.Pid = cmd.Process.Pid
	b.mu.Unlock()
	if emit != nil {
		emit(Event{Type: "text", Text: fmt.Sprintf("\n[后台任务 %s 已启动] %s\n", id, command)})
	}

	read := func(s *bufio.Scanner) {
		s.Buffer(make([]byte, 0, 32*1024), 1<<20)
		for s.Scan() {
			line := s.Text()
			b.mu.Lock()
			task.lines = append(task.lines, line)
			if len(task.lines) > 5000 {
				task.lines = task.lines[len(task.lines)-5000:]
			}
			b.mu.Unlock()
			if emit != nil {
				emit(Event{Type: "text", Text: "  │ " + line + "\n"})
			}
		}
	}
	done := make(chan struct{}, 2)
	go func() { read(bufio.NewScanner(stdout)); done <- struct{}{} }()
	go func() { read(bufio.NewScanner(stderr)); done <- struct{}{} }()
	go func() {
		<-done
		<-done
		err := cmd.Wait()
		code := 0
		if err != nil {
			code = -1
			if ee, ok := err.(interface{ ExitCode() int }); ok {
				code = ee.ExitCode()
			}
		}
		b.finish(task, code, err)
		if emit != nil {
			emit(Event{Type: "text", Text: fmt.Sprintf("\n[后台任务 %s 已结束，退出码 %d]\n", id, code)})
		}
	}()
	return id
}

func (b *BackgroundTasks) finish(t *BackgroundTask, code int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t.Status != "running" {
		return
	}
	t.ExitCode = code
	if code == 0 {
		t.Status = "done"
	} else if t.Status == "killed" {
		// 保持 killed
	} else {
		t.Status = "failed"
	}
	t.err = err
	t.EndedAt = Now()
	close(t.done)
}

// Render 返回任务清单文本（给模型）。
func (b *BackgroundTasks) Render() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.order) == 0 {
		return "（没有后台任务）"
	}
	var sb strings.Builder
	for _, id := range b.order {
		t := b.items[id]
		if t == nil {
			continue
		}
		fmt.Fprintf(&sb, "%s  %-8s pid=%-6d %s\n", t.ID, t.Status, t.Pid, oneLine(t.Command, 100))
	}
	return sb.String()
}

// Snapshot 返回任务列表（面板用）。
func (b *BackgroundTasks) Snapshot() []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []map[string]any{}
	for _, id := range b.order {
		t := b.items[id]
		if t == nil {
			continue
		}
		tail := t.lines
		if len(tail) > 20 {
			tail = tail[len(tail)-20:]
		}
		out = append(out, map[string]any{
			"id": t.ID, "command": t.Command, "status": t.Status, "exitCode": t.ExitCode,
			"pid": t.Pid, "startedAt": t.StartedAt, "endedAt": t.EndedAt,
			"tail": strings.Join(tail, "\n"),
		})
	}
	return out
}

// Output 读取任务输出；wait=true 时会等任务结束（最多 5 分钟）。
func (b *BackgroundTasks) Output(id string, wait bool, lines int) (string, error) {
	b.mu.Lock()
	t := b.items[strings.TrimSpace(id)]
	b.mu.Unlock()
	if t == nil {
		return "", fmt.Errorf("任务不存在：%s", id)
	}
	if wait {
		select {
		case <-t.done:
		case <-time.After(5 * time.Minute):
			b.mu.Lock()
			snap := strings.Join(t.lines, "\n")
			b.mu.Unlock()
			return snap + "\n…（等待超过 5 分钟，任务仍在运行）", nil
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := t.lines
	if lines > 0 && len(out) > lines {
		out = out[len(out)-lines:]
	}
	text := strings.Join(out, "\n")
	if strings.TrimSpace(text) == "" {
		text = "（暂无输出）"
	}
	return fmt.Sprintf("任务 %s 状态=%s 退出码=%d\n%s", t.ID, t.Status, t.ExitCode, text), nil
}

// Kill 终止任务。
func (b *BackgroundTasks) Kill(id string) (string, error) {
	b.mu.Lock()
	t := b.items[strings.TrimSpace(id)]
	b.mu.Unlock()
	if t == nil {
		return "", fmt.Errorf("任务不存在：%s", id)
	}
	if t.Status != "running" {
		return fmt.Sprintf("任务 %s 已结束（%s）", t.ID, t.Status), nil
	}
	if err := killPid(t.Pid); err != nil {
		return "", err
	}
	b.mu.Lock()
	t.Status = "killed"
	b.mu.Unlock()
	return fmt.Sprintf("已终止任务 %s（pid=%d）", t.ID, t.Pid), nil
}

// CloseAll 结束所有任务（退出时调用）。
func (b *BackgroundTasks) CloseAll() {
	b.mu.Lock()
	ids := append([]string{}, b.order...)
	b.mu.Unlock()
	for _, id := range ids {
		_, _ = b.Kill(id)
	}
}

func killPid(pid int) error {
	if pid <= 0 {
		return nil
	}
	if runtime.GOOS == "windows" {
		return shellCommand("cmd", fmt.Sprintf("taskkill /F /T /PID %d", pid)).Run()
	}
	return shellCommand("/bin/sh", fmt.Sprintf("kill -TERM -%d 2>/dev/null || kill -9 %d", pid, pid)).Run()
}
