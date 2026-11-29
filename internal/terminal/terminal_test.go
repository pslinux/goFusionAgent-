package terminal

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// echoCommand 返回当前平台可用的「执行一条命令并退出」的命令与参数。
// 注意：WSL 的 PATH 里也有 cmd.exe（互操作），不能用 exec.LookPath 判断平台，
// 否则 Linux 上会跑起 Windows 的 cmd.exe，PTY 行为与真实 Unix 终端不一致。
func echoCommand(text string) (string, string) {
	if runtime.GOOS == "windows" {
		return "cmd.exe", "/c echo " + text
	}
	return "/bin/sh", `-c "echo ` + text + `"`
}

func TestSplitArgs(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`claude --resume`, []string{"claude", "--resume"}},
		{`claude   --model  "gpt 4o"`, []string{"claude", "--model", "gpt 4o"}},
		{`codex '--flag=a b'`, []string{"codex", "--flag=a b"}},
		{`echo "a\"b"`, []string{"echo", `a"b`}},
		{`a\ b`, []string{`a\`, "b"}},
		{`"C:\Program Files\Claude\claude.exe" --x`, []string{`C:\Program Files\Claude\claude.exe`, "--x"}},
		{``, nil},
	}
	for _, c := range cases {
		got := splitArgs(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("splitArgs(%q)=%v want %v", c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("splitArgs(%q)[%d]=%q want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

func TestBuildCommandEmptyUsesShell(t *testing.T) {
	shell := "cmd.exe"
	if runtime.GOOS != "windows" {
		shell = "/bin/bash"
	}
	name, args, line, warn := buildCommand(shell, "", "")
	if !strings.EqualFold(filepath.Base(name), filepath.Base(shell)) || len(args) != 0 || warn != "" || line != shell {
		t.Fatalf("unexpected: name=%q args=%v line=%q warn=%q", name, args, line, warn)
	}
}

func TestBuildCommandMissingFallsBackToShell(t *testing.T) {
	shell := "cmd.exe"
	if runtime.GOOS != "windows" {
		shell = "/bin/bash"
	}
	name, _, _, warn := buildCommand(shell, "definitely-not-a-real-cli-xyz", "--help")
	if !strings.EqualFold(filepath.Base(name), filepath.Base(shell)) {
		t.Fatalf("expected fallback to shell, got %q", name)
	}
	if warn == "" || !strings.Contains(warn, "未找到命令") {
		t.Fatalf("expected warning, got %q", warn)
	}
}

func TestBuildCommandPassesArgs(t *testing.T) {
	name, args, line, warn := buildCommand("cmd.exe", "cmd.exe", "/c echo hi")
	if warn != "" {
		t.Fatalf("unexpected warning: %s", warn)
	}
	if !strings.HasSuffix(strings.ToLower(name), "cmd.exe") {
		t.Fatalf("unexpected executable: %s", name)
	}
	if len(args) != 3 || args[0] != "/c" {
		t.Fatalf("unexpected args: %v", args)
	}
	if !strings.Contains(line, "echo") {
		t.Fatalf("unexpected line: %s", line)
	}
}

func TestMergeEnv(t *testing.T) {
	base := []string{"A=1", "B=2"}
	got := mergeEnv(base, []string{"b=3", "C=4", "bad"})
	joined := strings.Join(got, ",")
	if !strings.Contains(joined, "b=3") || strings.Contains(joined, "B=2") {
		t.Fatalf("case-insensitive override failed: %v", got)
	}
	if !strings.Contains(joined, "C=4") {
		t.Fatalf("append failed: %v", got)
	}
	if strings.Contains(joined, "bad") {
		t.Fatalf("invalid entry should be ignored: %v", got)
	}
	if len(base) != 2 {
		t.Fatalf("base env mutated: %v", base)
	}
}

func TestRingBufferTrims(t *testing.T) {
	r := newRingBuffer(4)
	r.Write([]byte("abc"))
	r.Write([]byte("def"))
	if got := string(r.Bytes()); got != "cdef" {
		t.Fatalf("ring trim = %q want cdef", got)
	}
}

func TestCreateRejectsMissingDir(t *testing.T) {
	m := NewManager("")
	defer m.CloseAll()
	if _, _, err := m.Create(Spec{ID: "t1", Dir: `Z:\definitely\missing\dir`}); err == nil {
		t.Fatal("expected error for missing dir")
	}
}

func TestSessionLifecycle(t *testing.T) {
	m := NewManager("")
	defer m.CloseAll()

	command, args := echoCommand("fusion-hello")

	sess, created, err := m.Create(Spec{ID: "life", Dir: ".", Command: command, Args: args})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !created {
		t.Fatal("expected new session")
	}

	subID, backlog, stream := sess.Subscribe()
	defer sess.Unsubscribe(subID)
	if len(backlog) == 0 {
		t.Fatal("expected backlog messages")
	}

	// 注意：不要在这里用 cmd.exe 之类会发起交互查询的命令，
	// 否则在没有真实终端的 PTY 上可能阻塞（如 Windows 互操作层的 \x1b[6n）。
	var out strings.Builder
	deadline := time.After(10 * time.Second)
	exited := false
	for !exited {
		select {
		case msg := <-stream:
			if msg.Type == "output" {
				out.WriteString(msg.Data)
			}
			if msg.Type == "status" && msg.Data == "exited" {
				exited = true
			}
		case <-deadline:
			t.Fatalf("timeout waiting for exit, output=%q", out.String())
		}
	}
	if !strings.Contains(out.String(), "fusion-hello") {
		t.Fatalf("missing output: %q", out.String())
	}
	if sess.Running() {
		t.Fatal("session should be exited")
	}
	info := sess.Info()
	if info.Status != "exited" || info.CommandLine == "" {
		t.Fatalf("unexpected info: %+v", info)
	}

	// 同一 ID 复用会话，不应重复创建
	again, createdAgain, err := m.Create(Spec{ID: "life", Dir: "."})
	if err != nil || createdAgain || again != sess {
		t.Fatalf("expected reuse: err=%v created=%v", err, createdAgain)
	}

	list := m.List()
	if len(list) != 1 || list[0].ID != "life" {
		t.Fatalf("unexpected list: %+v", list)
	}

	m.Close("life")
	if _, ok := m.Get("life"); ok {
		t.Fatal("session should be removed after Close")
	}
}

func TestResizeAndWriteAfterExit(t *testing.T) {
	m := NewManager("")
	defer m.CloseAll()
	command, args := echoCommand("resize-check")
	sess, _, err := m.Create(Spec{ID: "rz", Dir: ".", Command: command, Args: args, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := sess.Resize(100, 40); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if err := sess.Resize(0, 0); err != nil {
		t.Fatalf("invalid resize should be ignored: %v", err)
	}
	info := sess.Info()
	if info.Cols != 100 || info.Rows != 40 {
		t.Fatalf("resize not recorded: %+v", info)
	}
}
