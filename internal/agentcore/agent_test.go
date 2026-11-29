package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestAgentToolLoopAndHooks 验证工具循环 + PreToolUse 拒绝 + PostToolUse 附加输出。
func TestAgentToolLoopAndHooks(t *testing.T) {
	turn := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		w.Header().Set("Content-Type", "text/event-stream")
		switch turn {
		case 1:
			sseToolCall(w, "c1", "write_file", `{"path":"x.txt","content":"hello"}`)
		case 2:
			sseToolCall(w, "c2", "run_command", `{"command":"echo blocked"}`)
		default:
			sseText(w, "结束")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	s := settingsFor(t, srv.URL)
	s.Mode = ModeYolo
	s.Hooks = map[string][]Hook{
		"PreToolUse":  {{Matcher: "run_command", Command: "echo no-run && exit 2"}},
		"PostToolUse": {{Matcher: "write_file", Command: "echo post-ok"}},
	}
	rt := NewRuntime(s, dir, AutoApprover{})
	defer rt.Close()
	sess := NewSession(dir, s.Model, s.Mode)
	ag := NewAgent(sess, rt)

	if err := ag.RunTurn(context.Background(), "开始", nil); err != nil {
		t.Fatalf("RunTurn 失败: %v", err)
	}
	msgs := sess.Snapshot()
	// user, assistant(tool1), tool1, assistant(tool2), tool2, assistant(final)
	if len(msgs) != 6 {
		t.Fatalf("消息数不对: %d\n%+v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[2].Content, "post-ok") {
		t.Fatalf("PostToolUse 输出未附加: %q", msgs[2].Content)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.txt")); err != nil {
		t.Fatalf("write_file 未生效: %v", err)
	}
	// run_command 被 hook 拒绝（hook 退出码非 0 → deny）
	if !strings.Contains(msgs[4].Content, "hook") {
		t.Fatalf("PreToolUse 未阻止命令: %q", msgs[4].Content)
	}
}

// TestSubagentIsolation 验证子代理使用独立上下文并只回传结论。
func TestSubagentIsolation(t *testing.T) {
	var seen int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			System  string `json:"system"`
			Message []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		atomic.AddInt32(&seen, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		// 子代理请求里应包含「探索型子代理」的引导
		raw, _ := json.Marshal(body.Message)
		if strings.Contains(string(raw), "探索型子代理") {
			sseText(w, "子代理结论：找到 2 个相关文件")
		} else {
			sseText(w, "主代理结论")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	s := settingsFor(t, srv.URL)
	rt := NewRuntime(s, dir, AutoApprover{AllowAll: false})
	defer rt.Close()

	out, err := rt.spawnSubagent(context.Background(), "看看有哪些文件", "explore")
	if err != nil {
		t.Fatalf("spawnSubagent 失败: %v", err)
	}
	if !strings.Contains(out, "子代理结论") {
		t.Fatalf("子代理结论未回传: %q", out)
	}
	// 子代理不允许再嵌套
	subRT := NewRuntime(s, dir, AutoApprover{})
	defer subRT.Close()
	if _, err := subRT.spawnSubagent(withDepth(context.Background(), 1), "x", "general"); err == nil {
		t.Fatalf("嵌套子代理应被拒绝")
	}
}

// TestBackgroundTasks 验证后台任务启动、读取输出、终止。
func TestBackgroundTasks(t *testing.T) {
	dir := t.TempDir()
	rt := NewRuntime(DefaultSettings(), dir, AutoApprover{})
	defer rt.Close()

	cmd := "echo hello-bg"
	if runtime.GOOS != "windows" {
		cmd = "echo hello-bg"
	}
	id := rt.bg.Start(dir, cmd, rt.shell(), nil)
	if id == "" {
		t.Fatalf("未返回任务 ID")
	}
	out, err := rt.bg.Output(id, true, 0)
	if err != nil {
		t.Fatalf("读取输出失败: %v", err)
	}
	if !strings.Contains(out, "hello-bg") {
		t.Fatalf("输出缺失: %q", out)
	}
	if !strings.Contains(out, "状态=done") {
		t.Fatalf("状态不对: %q", out)
	}
	// 长任务 + 终止
	slow := "ping -n 20 127.0.0.1 > nul"
	if runtime.GOOS != "windows" {
		slow = "sleep 20"
	}
	id2 := rt.bg.Start(dir, slow, rt.shell(), nil)
	time.Sleep(150 * time.Millisecond)
	if _, err := rt.bg.Kill(id2); err != nil {
		t.Fatalf("终止失败: %v", err)
	}
	snap := rt.bg.Snapshot()
	found := false
	for _, it := range snap {
		if it["id"] == id2 && it["status"] == "killed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("任务应为 killed: %+v", snap)
	}
	if _, err := rt.bg.Output("nope", false, 0); err == nil {
		t.Fatalf("不存在的任务应报错")
	}
}

// TestMCPClient 用一个最小 MCP stdio 服务验证握手、tools/list、tools/call。
func TestMCPClient(t *testing.T) {
	if runtime.GOOS == "windows" {
		// 需要 node 才能跑假 MCP 服务；没有则跳过（CI 环境一般有）
		if _, err := execLookPath("node"); err != nil {
			t.Skip("没有 node，跳过 MCP 集成测试")
		}
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "mcp.js")
	writeFile(t, script, `
const rl = require('readline').createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let msg;
  try { msg = JSON.parse(line); } catch { return; }
  const reply = (result) => process.stdout.write(JSON.stringify({jsonrpc:'2.0', id: msg.id, result}) + '\n');
  if (msg.method === 'initialize') return reply({protocolVersion:'2024-11-05', capabilities:{}, serverInfo:{name:'fake',version:'1'}});
  if (msg.method === 'notifications/initialized') return;
  if (msg.method === 'tools/list') return reply({tools:[{name:'echo', description:'回显', inputSchema:{type:'object',properties:{text:{type:'string'}}}}]});
  if (msg.method === 'tools/call') {
    const args = (msg.params && msg.params.arguments) || {};
    return reply({content:[{type:'text', text:'echo:' + (args.text || '')}]});
  }
  reply({});
});
`)

	s := DefaultSettings()
	s.MCPServers = map[string]MCPServer{
		"fake": {Command: "node", Args: []string{script}},
	}
	rt := NewRuntime(s, dir, AutoApprover{})
	defer rt.Close()

	defs := rt.ToolDefs()
	found := ""
	for _, d := range defs {
		if strings.HasPrefix(d.Name, "fake__") {
			found = d.Name
			break
		}
	}
	if found != "fake__echo" {
		t.Fatalf("MCP 工具未并入工具表: %v", toolNames(defs))
	}
	out, err := rt.Execute(context.Background(), ToolCall{Name: found, Args: `{"text":"hi"}`})
	if err != nil {
		t.Fatalf("MCP 调用失败: %v", err)
	}
	if !strings.Contains(out, "echo:hi") {
		t.Fatalf("MCP 返回不对: %q", out)
	}
	status := rt.mcp.Status()
	if len(status) != 1 || status[0]["status"] != "running" {
		t.Fatalf("MCP 状态不对: %+v", status)
	}
}

func toolNames(defs []ToolDef) []string {
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}

func execLookPath(cmd string) (string, error) {
	for _, p := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		for _, ext := range []string{"", ".exe", ".cmd"} {
			full := filepath.Join(p, cmd+ext)
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				return full, nil
			}
		}
	}
	return "", fmt.Errorf("not found: %s", cmd)
}

// TestCLIPrintMode 验证一次性模式与 text/json 输出。
func TestCLIPrintMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseText(w, "答案是 42")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)
	dir := t.TempDir()
	writeFile(t, filepath.Join(home, "settings.json"), fmt.Sprintf(`{
	  "model": "m",
	  "providers": [{"id":"p","protocol":"openai","baseUrl":%q,"apiKey":"sk-test","models":["m"]}]
	}`, srv.URL))

	var buf bytes.Buffer
	c := &CLI{
		Cfg: Config{WorkDir: dir, Prompt: "问一句", OutputFormat: "text", NoColor: true},
		Out: &buf, In: strings.NewReader(""),
	}
	if err := c.Run(); err != nil {
		t.Fatalf("CLI 失败: %v", err)
	}
	if !strings.Contains(buf.String(), "答案是 42") {
		t.Fatalf("输出缺失: %q", buf.String())
	}

	buf.Reset()
	c2 := &CLI{
		Cfg: Config{WorkDir: dir, Prompt: "问一句", OutputFormat: "json", NoColor: true},
		Out: &buf, In: strings.NewReader(""),
	}
	if err := c2.Run(); err != nil {
		t.Fatalf("CLI json 失败: %v", err)
	}
	line := strings.TrimSpace(buf.String())
	var res map[string]any
	if err := json.Unmarshal([]byte(line), &res); err != nil {
		t.Fatalf("json 输出不合法: %v\n%s", err, line)
	}
	if res["status"] != "ok" || !strings.Contains(fmt.Sprint(res["result"]), "42") {
		t.Fatalf("json 字段不对: %+v", res)
	}
	if res["sessionId"] == "" {
		t.Fatalf("缺少 sessionId: %+v", res)
	}
}

// TestCLIStreamInput 验证 --input-format stream-json（每行一条消息）。
func TestCLIStreamInput(t *testing.T) {
	var prompts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			if m.Role == "user" {
				prompts = append(prompts, string(m.Content))
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sseText(w, "ok")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)
	writeFile(t, filepath.Join(home, "settings.json"), fmt.Sprintf(`{
	  "model": "m",
	  "providers": [{"id":"p","protocol":"openai","baseUrl":%q,"apiKey":"sk-test","models":["m"]}]
	}`, srv.URL))

	input := "第一条\n{\"prompt\":\"第二条\"}\n"
	var buf bytes.Buffer
	c := &CLI{
		Cfg: Config{WorkDir: t.TempDir(), InputFormat: "stream-json", OutputFormat: "json", NoColor: true},
		Out: &buf, In: strings.NewReader(input),
	}
	if err := c.Run(); err != nil {
		t.Fatalf("CLI 失败: %v", err)
	}
	out := buf.String()
	if strings.Count(out, `"type":"result"`) != 2 {
		t.Fatalf("应输出 2 条结果，实际：%s", out)
	}
	joined := strings.Join(prompts, "|")
	if !strings.Contains(joined, "第一条") || !strings.Contains(joined, "第二条") {
		t.Fatalf("输入解析不对: %s", joined)
	}
}

// TestCLIReplCommands 验证 REPL 内斜杠命令（在不发模型请求的前提下）。
func TestCLIReplCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)
	writeFile(t, filepath.Join(home, "settings.json"), `{
	  "model": "m",
	  "providers": [{"id":"p","protocol":"openai","baseUrl":"http://127.0.0.1:1","apiKey":"k","models":["m","m2"]}]
	}`)

	var buf bytes.Buffer
	input := strings.Join([]string{
		"/model",
		"/mode plan",
		"/mode",
		"/todo",
		"/status",
		"/config",
		"/skills",
		"/mcp",
		"/tasks",
		"/sandbox on",
		"/sandbox",
		"/effort high",
		"/max-turns 5",
		"/checkpoint 起点",
		"/rewind",
		"/help",
		"/exit",
	}, "\n") + "\n"

	c := &CLI{
		Cfg: Config{WorkDir: t.TempDir(), NoColor: true},
		Out: &buf, In: strings.NewReader(input),
	}
	if err := c.Run(); err != nil {
		t.Fatalf("REPL 失败: %v", err)
	}
	out := buf.String()
	checks := []string{
		"当前模型：m", "模式已切换为 plan", "（清单为空）", "会话：", "\"model\": \"m\"",
		"skills", "/mode", "沙箱已设为 true", "沙箱当前为 true", "maxTurns=5", "检查点", "帮助",
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Fatalf("REPL 输出缺少 %q\n---\n%s", want, out)
		}
	}
	// 不应因为 /exit 之后的空输入报错
	if strings.Contains(out, "⚠️") {
		t.Fatalf("不应有错误输出:\n%s", out)
	}
}

// TestCLIShellPassthrough 验证 `!命令` 直通 shell。
func TestCLIShellPassthrough(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FUSION_HOME", home)
	writeFile(t, filepath.Join(home, "settings.json"), `{"model":"m","providers":[{"id":"p","protocol":"openai","baseUrl":"http://127.0.0.1:1","models":["m"]}]}`)

	var buf bytes.Buffer
	c := &CLI{
		Cfg: Config{WorkDir: t.TempDir(), NoColor: true},
		Out: &buf, In: strings.NewReader("!echo shell-ok\n/exit\n"),
	}
	if err := c.Run(); err != nil {
		t.Fatalf("失败: %v", err)
	}
	if !strings.Contains(buf.String(), "shell-ok") {
		t.Fatalf("shell 直通失败:\n%s", buf.String())
	}
}

// TestAtFileReference 验证 @文件 附带内容。
func TestAtFileReference(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "ref.txt"), "引用内容XYZ")
	s := DefaultSettings()
	rt := NewRuntime(s, dir, AutoApprover{})
	defer rt.Close()
	sess := NewSession(dir, "m", ModeDefault)
	ag := NewAgent(sess, rt)

	out, err := ag.expandInput("看一下 @ref.txt 写了什么")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "引用内容XYZ") || !strings.Contains(out, "<REFERENCED_FILES>") {
		t.Fatalf("@文件 未展开: %s", out)
	}
	// 不存在的文件要明确说明，而不是静默
	out, _ = ag.expandInput("@nope.txt")
	if !strings.Contains(out, "无法读取") {
		t.Fatalf("缺失文件应提示: %s", out)
	}
}

// TestAutoCompactTrigger 验证超长上下文会自动压缩。
func TestAutoCompactTrigger(t *testing.T) {
	dir := t.TempDir()
	s := DefaultSettings()
	s.AutoCompact = true
	s.CompactThreshold = 0.000001 // 强制触发
	s.SessionLimit = 4
	rt := NewRuntime(s, dir, AutoApprover{})
	defer rt.Close()
	sess := NewSession(dir, "m", ModeDefault)
	for i := 0; i < 20; i++ {
		sess.Append(Message{Role: "user", Content: strings.Repeat("x", 500)})
	}
	ag := NewAgent(sess, rt)
	if !ag.shouldCompact() {
		t.Fatalf("应触发自动压缩")
	}
	msg := sess.Compact(4, "auto")
	if sess.Len() >= 20 {
		t.Fatalf("压缩未生效: %d（%s）", sess.Len(), msg)
	}
}

// TestThinkingBudgetMapping 验证 effort → thinking budget。
func TestThinkingBudgetMapping(t *testing.T) {
	cases := map[string]int{"low": 1024, "medium": 4096, "high": 8192, "xhigh": 16384, "max": 32768, "": 0, "off": 0}
	for effort, want := range cases {
		s := DefaultSettings()
		s.Effort = effort
		if got := thinkingBudget(s); got != want {
			t.Fatalf("effort=%q → %d，期望 %d", effort, got, want)
		}
	}
	s := DefaultSettings()
	s.ThinkingBudget = 999
	if thinkingBudget(s) != 999 {
		t.Fatalf("显式 thinkingBudget 应优先")
	}
}
