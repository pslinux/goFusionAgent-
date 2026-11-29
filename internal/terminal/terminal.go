package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/aymanbagabas/go-pty"
)

// Message 是服务端推给浏览器的统一消息结构（终端包不感知 WebSocket）
type Message struct {
	Type string `json:"type"`           // output | banner | status | error | overflow
	Data string `json:"data,omitempty"` // 文本内容
	Code int    `json:"code,omitempty"` // 退出码（status）
}

// Spec 描述一次终端会话的启动参数
type Spec struct {
	ID        string
	Dir       string
	AgentID   string
	AgentName string
	Command   string // 空则启动默认 shell
	Args      string
	Model     string
	Provider  string
	Env       []string // 额外环境变量，形如 KEY=VALUE
	Cols      int
	Rows      int
	// KeepAlive 是「会话保持注入」的一行摘要；非空时随横幅一起显示，
	// 让用户一眼看到这次注入了什么、状态文件在哪、是否可续接。
	KeepAlive string
}

// Info 是会话摘要，用于前端恢复 tab
type Info struct {
	ID          string `json:"id"`
	Dir         string `json:"dir"`
	AgentID     string `json:"agentId"`
	AgentName   string `json:"agentName"`
	Model       string `json:"model"`
	Provider    string `json:"provider"`
	CommandLine string `json:"commandLine"`
	Status      string `json:"status"` // running | exited | failed
	ExitCode    int    `json:"exitCode"`
	StartedAt   int64  `json:"startedAt"`
	Cols        int    `json:"cols"`
	Rows        int    `json:"rows"`
}

// Session 代表一个终端 tab 会话（真正的 PTY 进程）
type Session struct {
	ID          string
	Dir         string
	AgentID     string
	AgentName   string
	Model       string
	Provider    string
	CommandLine string
	// warn 记录启动降级原因（如 Agent 未安装而回退 shell），需随横幅一起回放，
	// 否则先连后接的客户端（含刷新恢复）看不到任何提示。
	warn string
	// keepAlive 是会话保持注入的一行摘要（同样随横幅回放）
	keepAlive string

	ptmx pty.Pty
	cmd  *pty.Cmd

	wmu sync.Mutex // 串行化对 PTY 的写入

	mu        sync.Mutex
	ring      *ringBuffer
	subs      map[int]chan Message
	nextSub   int
	status    string
	exitCode  int
	startedAt time.Time
	cols      int
	rows      int
	done      bool

	closeOnce sync.Once
	drainOnce sync.Once
	drained   chan struct{}
}

// Manager 管理多个终端会话（对应多 tab）
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	shell    string
	scroll   int
}

// NewManager 创建会话管理器；shell 为空时按平台选择默认 shell
func NewManager(shell string) *Manager {
	if shell == "" {
		if runtime.GOOS == "windows" {
			shell = "cmd.exe"
		} else {
			shell = "/bin/bash"
		}
	}
	return &Manager{sessions: map[string]*Session{}, shell: shell, scroll: 256 * 1024}
}

// Shell 返回当前默认 shell
func (m *Manager) Shell() string { return m.shell }

// Get 取一个会话
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return s, ok
}

// List 返回活动会话摘要（按启动时间排序由前端处理）
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.Info())
	}
	return out
}

// Create 新建一个终端会话；若同 ID 已存在则直接返回已有会话
func (m *Manager) Create(spec Spec) (*Session, bool, error) {
	if spec.ID == "" {
		return nil, false, errors.New("terminal id 不能为空")
	}
	m.mu.Lock()
	if s, ok := m.sessions[spec.ID]; ok {
		m.mu.Unlock()
		return s, false, nil
	}
	m.mu.Unlock()

	dir := spec.Dir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, false, fmt.Errorf("目录不存在或不是目录: %s", dir)
	}

	name, args, line, warn := buildCommand(m.shell, spec.Command, spec.Args)

	ptmx, err := pty.New()
	if err != nil {
		return nil, false, fmt.Errorf("创建伪终端失败（%v），Windows 需 Win10 1809+；Unix 需 /dev/ptmx", err)
	}

	cmd := ptmx.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = mergeEnv(os.Environ(), spec.Env)

	if err := cmd.Start(); err != nil {
		_ = ptmx.Close()
		return nil, false, fmt.Errorf("启动命令失败（%s）: %v", line, err)
	}

	cols, rows := spec.Cols, spec.Rows
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 32
	}
	_ = ptmx.Resize(cols, rows)

	s := &Session{
		ID:          spec.ID,
		Dir:         dir,
		AgentID:     spec.AgentID,
		AgentName:   spec.AgentName,
		Model:       spec.Model,
		Provider:    spec.Provider,
		CommandLine: line,
		ptmx:        ptmx,
		cmd:         cmd,
		warn:        warn,
		keepAlive:   spec.KeepAlive,
		ring:        newRingBuffer(m.scroll),
		subs:        map[int]chan Message{},
		status:      "running",
		startedAt:   time.Now(),
		cols:        cols,
		rows:        rows,
		drained:     make(chan struct{}),
	}

	m.mu.Lock()
	// 并发保护：避免两次创建同名会话
	if exist, ok := m.sessions[spec.ID]; ok {
		m.mu.Unlock()
		_ = ptmx.Close()
		_ = cmd.Process.Kill()
		return exist, false, nil
	}
	m.sessions[spec.ID] = s
	m.mu.Unlock()

	// 横幅已包含降级提示（见 Banner），此处不再重复拼接
	s.broadcast(Message{Type: "banner", Data: s.Banner()})

	go s.readLoop()
	go s.waitLoop()
	return s, true, nil
}

// Close 结束并移除会话
func (m *Manager) Close(id string) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if ok {
		s.Kill()
	}
}

// CloseAll 关闭所有会话（进程退出时清理）
func (m *Manager) CloseAll() {
	m.mu.Lock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.sessions = map[string]*Session{}
	m.mu.Unlock()
	for _, s := range list {
		s.Kill()
	}
}

// readLoop 持续读取 PTY 输出并广播
func (s *Session) readLoop() {
	defer s.drainOnce.Do(func() { close(s.drained) })
	buf := make([]byte, 32*1024)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			s.broadcast(Message{Type: "output", Data: string(buf[:n])})
		}
		if err != nil {
			return
		}
	}
}

// waitLoop 等待进程退出，排空输出后广播退出状态
func (s *Session) waitLoop() {
	err := s.cmd.Wait()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}

	// 进程退出时 PTY 里可能还有未读输出，先给它一点时间读完
	select {
	case <-s.drained:
	case <-time.After(600 * time.Millisecond):
	}

	s.mu.Lock()
	s.status = "exited"
	s.exitCode = code
	s.done = true
	s.mu.Unlock()

	s.broadcast(Message{Type: "status", Data: "exited", Code: code})
	s.closePty()
}

// closePty 幂等关闭伪终端，避免重复释放句柄导致进程崩溃
func (s *Session) closePty() {
	s.closeOnce.Do(func() {
		if s.ptmx != nil {
			_ = s.ptmx.Close()
		}
	})
}

// Info 生成会话摘要
func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Info{
		ID:          s.ID,
		Dir:         s.Dir,
		AgentID:     s.AgentID,
		AgentName:   s.AgentName,
		Model:       s.Model,
		Provider:    s.Provider,
		CommandLine: s.CommandLine,
		Status:      s.status,
		ExitCode:    s.exitCode,
		StartedAt:   s.startedAt.UnixMilli(),
		Cols:        s.cols,
		Rows:        s.rows,
	}
}

// Banner 返回会话横幅
func (s *Session) Banner() string {
	agent := s.AgentName
	if agent == "" {
		agent = "Shell"
	}
	b := fmt.Sprintf("== 融合Agent 终端 | 目录: %s | Agent: %s | 模型: %s | 命令: %s ==",
		s.Dir, agent, s.Model, s.CommandLine)
	// 会话保持注入结果也必须进横幅：重连/刷新后要能看到「到底注入了没有」，
	// 否则用户只能靠翻 .fusion 目录猜。
	if s.keepAlive != "" {
		b += "\r\n" + s.keepAlive
	}
	if s.warn != "" {
		// 回放横幅时必须带上降级提示，否则重连/刷新后用户看不到「Agent 未安装」
		b += "\r\n⚠ " + s.warn
	}
	return b
}

// Output 返回当前会话的累积输出（环形缓冲内容的副本）。
//
// 用途：面板右侧「预览」需要把终端内容渲染成 md/txt 并支持导出，
// 必须能拿到「至今为止的完整输出」，而不是等进程结束。
// 返回的是副本，调用方可以随意处理，不会影响 PTY 写入。
func (s *Session) Output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ring == nil {
		return ""
	}
	return string(s.ring.Bytes())
}

// Subscribe 订阅输出流：返回订阅 ID、当前历史回放与后续消息通道
func (s *Session) Subscribe() (int, []Message, <-chan Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan Message, 1024)
	id := s.nextSub
	s.nextSub++
	s.subs[id] = ch

	backlog := make([]Message, 0, 2)
	backlog = append(backlog, Message{Type: "banner", Data: s.Banner()})
	if data := s.ring.Bytes(); len(data) > 0 {
		backlog = append(backlog, Message{Type: "output", Data: string(data)})
	}
	backlog = append(backlog, Message{Type: "status", Data: s.status, Code: s.exitCode})
	return id, backlog, ch
}

// Unsubscribe 取消订阅
func (s *Session) Unsubscribe(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.subs, id)
}

// Write 向会话写入输入
func (s *Session) Write(data string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.ptmx.Write([]byte(data))
	return err
}

// Resize 调整 PTY 窗口大小
func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	s.cols, s.rows = cols, rows
	s.mu.Unlock()
	return s.ptmx.Resize(cols, rows)
}

// Kill 强制结束会话进程
func (s *Session) Kill() {
	s.mu.Lock()
	cmd := s.cmd
	s.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	s.closePty()
}

// Running 返回会话是否仍在运行
func (s *Session) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status == "running"
}

func (s *Session) broadcast(msg Message) {
	if msg.Type == "output" {
		s.mu.Lock()
		s.ring.Write([]byte(msg.Data))
		s.mu.Unlock()
	}
	s.mu.Lock()
	subs := make([]chan Message, 0, len(s.subs))
	for _, ch := range s.subs {
		subs = append(subs, ch)
	}
	s.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- msg:
		default:
			// 慢消费者：丢弃本帧并可提示前端重连以获取回放
		}
	}
}

// ---------- 命令解析 ----------

// buildCommand 解析 Agent 启动命令；返回 (可执行文件绝对路径, 参数, 展示用命令行, 警告)
func buildCommand(shell, command, extraArgs string) (string, []string, string, string) {
	command = strings.TrimSpace(command)
	extraArgs = strings.TrimSpace(extraArgs)
	if command == "" {
		return resolveExe(shell), nil, shell, ""
	}

	tokens := splitArgs(strings.TrimSpace(command + " " + extraArgs))
	if len(tokens) == 0 {
		return resolveExe(shell), nil, shell, ""
	}
	exe := tokens[0]
	args := tokens[1:]
	line := strings.TrimSpace(strings.Join(tokens, " "))

	path, err := exec.LookPath(exe)
	if err != nil {
		// 命令未安装：回退到 shell，并给出明确提示，避免白屏
		return resolveExe(shell), nil, line, fmt.Sprintf("未找到命令 %q，已回退到 %s。请先安装该 Agent 并加入 PATH。", exe, filepath.Base(shell))
	}

	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".cmd" || ext == ".bat" {
			// npm 等安装的 .cmd/.bat shim 必须经 cmd.exe 启动
			cmdExe := resolveExe("cmd.exe")
			return cmdExe, append([]string{"/d", "/s", "/c", quoteWin(path)}, args...), line, ""
		}
		return path, args, line, ""
	}
	return path, args, line, ""
}

// resolveExe 把可执行文件名解析成绝对路径（找不到时原样返回，交给上层报错）
func resolveExe(name string) string {
	if name == "" {
		return name
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return name
}

// splitArgs 词法拆分：支持单/双引号，反斜杠转义仅在双引号内生效
func splitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	escaped := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case escaped:
			// 只把 \" 和 \\ 当作转义；其余情况保留反斜杠（Windows 路径必需）
			if r != '"' && r != '\\' {
				cur.WriteRune('\\')
			}
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote == '"':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

func quoteWin(p string) string {
	if strings.ContainsAny(p, " \t") && !strings.HasPrefix(p, "\"") {
		return "\"" + p + "\""
	}
	return p
}

// mergeEnv 合并环境变量，后者覆盖前者同名项
func mergeEnv(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	idx := make(map[string]int, len(base))
	out := append([]string{}, base...)
	for i, kv := range out {
		if eq := strings.Index(kv, "="); eq > 0 {
			idx[strings.ToUpper(kv[:eq])] = i
		}
	}
	for _, kv := range extra {
		eq := strings.Index(kv, "=")
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(kv[:eq])
		if i, ok := idx[key]; ok {
			out[i] = kv
		} else {
			idx[key] = len(out)
			out = append(out, kv)
		}
	}
	return out
}

// ---------- 环形缓冲 ----------

type ringBuffer struct {
	buf []byte
	max int
}

func newRingBuffer(max int) *ringBuffer {
	if max <= 0 {
		max = 64 * 1024
	}
	return &ringBuffer{max: max}
}

func (r *ringBuffer) Write(p []byte) {
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.max {
		r.buf = r.buf[len(r.buf)-r.max:]
	}
}

func (r *ringBuffer) Bytes() []byte {
	out := make([]byte, len(r.buf))
	copy(out, r.buf)
	return out
}
