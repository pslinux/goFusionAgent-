package agentcore

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/keepalive"
)

// CLI 是终端形态的 Fusion Agent（对齐 `agy` 的 TUI/print 两种用法）。
//
//	fusionagent agent                 交互式
//	fusionagent agent -p "问题"       一次性
//	fusionagent agent -c              续接最近会话
//	fusionagent agent --conversation <id>
//	fusionagent agent --mode plan --model provider/model
//	fusionagent agent --output-format json|stream-json
type CLI struct {
	Cfg          Config
	Session      *Session
	Runtime      *Runtime
	Agent        *Agent
	Out          io.Writer
	In           io.Reader
	PrintMode    bool
	OutputFormat string
	JSONSchema   string
	Verbose      bool

	mu       sync.Mutex
	pending  *approval
	Verbose2 bool
	// logFile / logMu 支撑 --log-file（事件 NDJSON 追加）
	logFile *os.File
	logMu   sync.Mutex
	// streamedText 记录本轮是否已经边流边打印过文本（避免文本模式重复输出）
	streamedText bool
}

// Config 是 CLI 参数集合。
type Config struct {
	Model     string
	Mode      string
	WorkDir   string
	Settings  string
	Prompt    string
	Continue  bool
	ConvID    string
	MaxTurns  int
	Effort    string
	AllowExec bool
	NoColor   bool
	// Verbose 显示工具细节与思考过程
	Verbose bool
	// JSONSchema 保留：结构化输出约束（当前仅记录，用于日志与将来校验）
	JSONSchema string
	// AddDirs 额外允许目录（--add-dir 可重复）
	AddDirs []string
	// Sandbox 覆盖沙箱开关（nil 表示用设置里的值）
	Sandbox *bool
	// Dangerously 跳过全部确认（等价 yolo）
	Dangerously bool
	// OutputFormat text|json|stream-json
	OutputFormat string
	// InputFormat text|stream-json
	InputFormat string
	// PrintTimeout 一次性模式的超时
	PrintTimeout time.Duration
	// NewProject 仅用于兼容 agy 语义：在指定父目录下建新项目目录（这里作为「新会话」）
	SessionID string

	// ---- 以下对齐 agy 1.5.10 的顶层 flag ----

	// Agent 指定本次会话的 Agent id（内置入口只有 fusion；其它 id 会提示）
	Agent string
	// PromptInteractive 带首轮提问进入交互模式（agy: -i / --prompt-interactive）
	PromptInteractive bool
	// DisableSlash 一次性模式下禁用斜杠命令与 skill 展开（agy: --disable-slash-commands）
	DisableSlash bool
	// LogFile 覆盖日志文件路径（agy: --log-file）；事件以 JSONL 追加写入
	LogFile string
	// Project 会话所属项目名（agy: --project）；本地实现为会话标签
	Project string
	// NewProject 为本次会话新建项目/新会话（agy: --new-project）
	NewProject bool
}

// RunCLI 是 `fusionagent agent` 的入口。
func RunCLI(cfg Config) error {
	c := &CLI{Cfg: cfg, Out: os.Stdout, In: os.Stdin}
	return c.Run()
}

// Run 执行一次 CLI 生命周期。
func (c *CLI) Run() error {
	workDir := c.Cfg.WorkDir
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	abs, err := filepath.Abs(workDir)
	if err == nil {
		workDir = abs
	}

	settings, layers, err := LoadSettingsWithPanel(workDir, c.Cfg.Settings)
	if err != nil {
		return err
	}
	// 命令行覆盖
	if c.Cfg.Model != "" {
		settings.Model = c.Cfg.Model
	}
	if c.Cfg.Mode != "" {
		if m, ok := ValidMode(c.Cfg.Mode); ok {
			settings.Mode = m
		} else {
			return fmt.Errorf("未知模式：%s（可选 default / accept-edits / auto / plan / yolo）", c.Cfg.Mode)
		}
	}
	if c.Cfg.Dangerously {
		settings.Mode = ModeYolo
	}
	if c.Cfg.Effort != "" {
		settings.Effort = c.Cfg.Effort
	}
	if c.Cfg.MaxTurns > 0 {
		settings.MaxTurns = c.Cfg.MaxTurns
	}
	for _, d := range c.Cfg.AddDirs {
		if a, err := filepath.Abs(d); err == nil {
			settings.ExtraDirs = append(settings.ExtraDirs, a)
		}
	}
	if c.Cfg.Sandbox != nil {
		settings.Sandbox = *c.Cfg.Sandbox
	}
	if settings.Model == "" && len(settings.Providers) > 0 && len(settings.Providers[0].Models) > 0 {
		settings.Model = settings.Providers[0].Models[0]
	}

	// 会话：续接 or 新建
	store := DefaultSessionStore()
	var sess *Session
	// `-c <id>` 的纠正必须在选会话之前做：Go 的 flag 包遇到第一个非 flag
	// 参数就停止解析，于是 `agent -c s-xxx -p "问题"` 里 `-c` 只是布尔真，
	// "s-xxx -p 问题" 整个落进了位置参数（最终变成 prompt）。
	// 用户看到的是模型在反问「你是不是想执行命令」——很难自查。
	if c.Cfg.Continue && c.Cfg.ConvID == "" && strings.TrimSpace(c.Cfg.Prompt) != "" {
		if id, rest, hint := normalizeConvID(c.Cfg.Prompt); id != "" && id != strings.TrimSpace(c.Cfg.Prompt) {
			if hint != "" {
				fmt.Fprintf(c.Out, "⚠️  %s\n", hint)
			}
			c.Cfg.ConvID = id
			c.Cfg.Prompt = rest
			c.Cfg.Continue = false
		}
	}
	switch {
	case c.Cfg.ConvID != "":
		// 防呆：`-c <id>` 是常见误用。Go 的 flag 在遇到第一个非 flag 参数时就
		// 停止解析，于是 `agent -c s-xxx -p "问题"` 会把 "s-xxx -p 问题" 整个
		// 当成提问内容——用户看到模型在反问「你是不是想执行命令」，很难自查。
		// 这里把「像会话 ID」的参数直接认下来，并给出明确提示。
		id, rest, hint := normalizeConvID(c.Cfg.ConvID)
		if hint != "" {
			fmt.Fprintf(c.Out, "⚠️  %s\n", hint)
		}
		c.Cfg.Prompt = firstNonEmptyPrompt(c.Cfg.Prompt, rest)
		s, err := store.Load(id)
		if err != nil {
			return fmt.Errorf("找不到会话 %s：%w", id, err)
		}
		sess = s
	case c.Cfg.Continue:
		if c.Cfg.NewProject {
			break // --new-project 与 -c 同时给时，以新建为准
		}
		if id, ok := store.Latest(workDir); ok {
			if s, err := store.Load(id); err == nil {
				sess = s
			}
		}
	}
	if sess == nil {
		sess = NewSession(workDir, settings.Model, settings.Mode)
	} else {
		// 续接时保留原会话的模型/模式，除非命令行显式指定
		if c.Cfg.Model == "" {
			settings.Model = sess.Model
		}
		if c.Cfg.Mode == "" {
			settings.Mode = sess.Mode
		}
	}
	store.Attach(sess)
	sess.Model = settings.Model
	sess.Mode = settings.Mode

	// 会话保持：直接在 CLI 里跑（不经过面板）时也要注入。
	//
	// 面板启动终端时会先注入并设置 FUSION_KEEPALIVE=1，此时这里什么都不做
	// （幂等，重复写也不破坏用户正文）。用户自己敲 `fusionagent agent` 时
	// 环境变量为空，则按设置里的开关补一次——否则「同一份协议」只在面板里生效，
	// 换个入口就丢，长任务照样断。
	c.ensureKeepAlive(workDir)
	// --project：本地实现为会话标签（agy 的 project 对应云侧项目，这里只做归档）
	if p := strings.TrimSpace(c.Cfg.Project); p != "" {
		if !containsFold(sess.Tags, p) {
			sess.Tags = append(sess.Tags, p)
		}
	}

	approver := Approver(c.newTerminalApprover())
	if c.Cfg.Prompt != "" || c.Cfg.InputFormat == "stream-json" {
		// 一次性模式：无人确认时按模式自动判定（不允许静默执行危险操作）
		approver = AutoApprover{AllowAll: settings.Mode == ModeYolo}
	}
	rt := NewRuntime(settings, workDir, approver)
	defer rt.Close()
	rt.Emit = c.emitEvent

	ag := NewAgent(sess, rt)
	ag.Emit = c.emitEvent
	// --disable-slash-commands：print 模式禁用斜杠与 @文件 展开
	ag.DisableSlash = c.Cfg.DisableSlash
	c.Session, c.Runtime, c.Agent = sess, rt, ag

	// --log-file：把事件流以 NDJSON 追加写入，便于事后排查（agy 同名能力）
	if c.Cfg.LogFile != "" {
		if closeFn, err := c.openEventLog(c.Cfg.LogFile); err != nil {
			fmt.Fprintf(c.Out, "⚠️  日志文件不可写（%s）：%v\n", c.Cfg.LogFile, err)
		} else {
			defer closeFn()
		}
	}

	if c.Verbose && len(layers) > 0 {
		fmt.Fprintf(c.Out, "设置来源：%s\n", strings.Join(layers, " → "))
	}

	// stream-json 输入：逐行 NDJSON，每行一条用户消息
	if c.Cfg.InputFormat == "stream-json" {
		return c.runStreamInput()
	}
	// -i / --prompt-interactive：先跑一轮提问，再留在 REPL 里
	if c.Cfg.PromptInteractive && c.Cfg.Prompt != "" {
		if err := c.runPrint(); err != nil {
			fmt.Fprintf(c.Out, "⚠️  %s\n", err.Error())
		}
		return c.repl()
	}
	if c.Cfg.Prompt != "" {
		return c.runPrint()
	}
	return c.repl()
}

// ensureKeepAlive 保证 CLI 直跑时也有会话保持协议（面板注入过则跳过）。
//
// 判定顺序：
//  1. 已注入（FUSION_KEEPALIVE=1）→ 什么都不做，避免覆盖面板刚刚写好的文件；
//  2. 未注入但工作目录里已有 STATE.md → 只在系统提示里带上它（续接能力不丢）；
//  3. 都没有 → 按设置里的开关补一次注入（默认开启）。
func (c *CLI) ensureKeepAlive(workDir string) {
	if keepalive.EnabledFromEnv() {
		return
	}
	enabled := true
	if c.Runtime != nil && c.Runtime.Settings != nil {
		// 设置里没显式关闭时按开启处理（与面板默认一致）
		enabled = !c.Runtime.Settings.KeepAliveDisabled
	}
	res, err := keepalive.Prepare(keepalive.Options{
		Enabled:      enabled,
		WorkDir:      workDir,
		PanelVersion: PanelVersion(),
		AgentID:      "fusion",
		AgentName:    "Fusion Agent",
		Model:        c.Cfg.Model,
	})
	if err != nil {
		return
	}
	for _, kv := range res.Env {
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if err := os.Setenv(key, val); err != nil {
			continue
		}
	}
	if c.Verbose {
		fmt.Fprintf(c.Out, "%s\n", res.Header())
	}
}

// openEventLog 打开事件日志（NDJSON 追加），返回关闭函数。
//
// 事件日志与 --output-format 无关：终端里仍按人读的格式显示，
// 文件里固定是机器可读的一行一个 JSON——两者互不干扰。
func (c *CLI) openEventLog(path string) (func(), error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o700)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	c.logMu.Lock()
	c.logFile = f
	c.logMu.Unlock()
	return func() {
		c.logMu.Lock()
		if c.logFile != nil {
			_ = c.logFile.Close()
			c.logFile = nil
		}
		c.logMu.Unlock()
	}, nil
}

// writeEventLog 把事件写进 --log-file（未开启时是空操作）。
func (c *CLI) writeEventLog(e Event) {
	c.logMu.Lock()
	f := c.logFile
	c.logMu.Unlock()
	if f == nil {
		return
	}
	rec := map[string]any{
		"at":    time.Now().Format(time.RFC3339Nano),
		"type":  e.Type,
		"text":  e.Text,
		"tool":  e.Tool,
		"usage": map[string]int{"prompt": e.PromptTokens, "completion": e.CompletionTokens},
		"error": e.Message,
	}
	b, err := jsonMarshal(rec)
	if err != nil {
		return
	}
	c.logMu.Lock()
	_, _ = f.Write(append(b, '\n'))
	c.logMu.Unlock()
}

// normalizeConvID 处理 `-c <id>` 这类误用。
//
// 返回：修正后的会话 ID、应并入提问的剩余文本、给用户的提示。
// 只有第一个参数「长得像会话 ID」（s- 前缀 + 十六进制，或纯 ID 且能加载）
// 时才纠正，避免把用户真实提问的第一个词当成 ID。
func normalizeConvID(raw string) (id, rest, hint string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", ""
	}
	first, tail, _ := strings.Cut(trimmed, " ")
	first = strings.TrimSpace(first)
	if !looksLikeSessionID(first) {
		// 不像 ID：原样当作 ID 去加载，错误信息会说明找不到
		return trimmed, "", ""
	}
	tail = strings.TrimSpace(tail)
	if tail == "" {
		// 只有 ID 本身 —— 这正是正确用法，不该打扰用户
		return first, "", ""
	}
	// 常见误用 `-c <id> -p "问题"`：位置参数里连 "-p" 本身都被粘进来了。
	// 把它剥掉，否则提问会变成字面量 "-p 问题"，模型会去猜这是什么命令。
	for _, p := range []string{"-p", "--print", "--prompt"} {
		if tail == p {
			tail = ""
			break
		}
		if strings.HasPrefix(tail, p+" ") {
			tail = strings.TrimSpace(strings.TrimPrefix(tail, p))
			break
		}
	}
	return first, tail,
		"`-c` / `--conversation` 后面不要紧跟会话 ID。已按 `--conversation " + first + "` 处理。"
}

// looksLikeSessionID 判断是否像内置会话 ID（s- 前缀 + 12 位十六进制）。
func looksLikeSessionID(s string) bool {
	if !strings.HasPrefix(s, "s-") || len(s) < 6 {
		return false
	}
	for _, r := range s[2:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// firstNonEmptyPrompt 合并「误粘到 -c 后面的剩余文本」与显式 -p。
// 显式 -p 优先：用户明确写的内容不该被启发式结果覆盖。
func firstNonEmptyPrompt(explicit, sticky string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	return strings.TrimSpace(sticky)
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// runPrint 一次性模式（-p / --print）。
func (c *CLI) runPrint() error {
	ctx := context.Background()
	if c.Cfg.PrintTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Cfg.PrintTimeout)
		defer cancel()
	}
	start := time.Now()
	c.streamedText = false
	c.beginStream()
	err := c.Agent.RunTurn(ctx, c.Cfg.Prompt, nil)
	c.endStream()
	if err != nil {
		c.writeResult("error", "", err.Error(), time.Since(start))
		return err
	}
	// 输出最后一条助手消息
	text := ""
	for _, m := range c.Session.Snapshot() {
		if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			text = m.Content
		}
	}
	c.writeResult("ok", text, "", time.Since(start))
	return nil
}

func (c *CLI) runStreamInput() error {
	sc := bufio.NewScanner(c.In)
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		text := line
		var wrapped struct {
			Prompt string `json:"prompt"`
			Type   string `json:"type"`
		}
		if strings.HasPrefix(line, "{") && parseJSON(line, &wrapped) == nil && wrapped.Prompt != "" {
			text = wrapped.Prompt
		}
		c.beginStream()
		err := c.Agent.RunTurn(context.Background(), text, nil)
		c.endStream()
		if err != nil {
			c.writeResult("error", "", err.Error(), 0)
			continue
		}
		out := ""
		for _, m := range c.Session.Snapshot() {
			if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
				out = m.Content
			}
		}
		c.writeResult("ok", out, "", 0)
	}
	return sc.Err()
}

// writeResult 按 output-format 输出最终结果。
func (c *CLI) writeResult(status, text, errMsg string, d time.Duration) {
	format := c.Cfg.OutputFormat
	if format == "" {
		format = "text"
	}
	switch format {
	case "json", "stream-json":
		obj := map[string]any{
			"type": "result", "status": status, "result": text,
			"sessionId": c.Session.ID, "model": c.Session.Model, "mode": c.Session.Mode,
			"turns": c.Session.Turns, "promptTokens": c.Session.PromptTokens,
			"completionTokens": c.Session.CompletionTokens,
			"durationMs":       d.Milliseconds(),
		}
		if errMsg != "" {
			obj["error"] = errMsg
		}
		b, _ := jsonMarshal(obj)
		fmt.Fprintln(c.Out, string(b))
	default:
		if errMsg != "" {
			fmt.Fprintln(c.Out, "错误："+errMsg)
			return
		}
		// 文本模式下回答已经边流边打印；这里再打印会重复一遍
		// （实测出现「CLI-OK…CLI-OK…」粘在一起）。只有「一个字都没流出」时才补打。
		if !c.streamedText && strings.TrimSpace(text) != "" {
			fmt.Fprintln(c.Out, text)
		}
	}
}

// repl 交互式循环。
func (c *CLI) repl() error {
	c.printHeader()
	sc := bufio.NewScanner(c.In)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for {
		c.printPrompt()
		if !sc.Scan() {
			return nil
		}
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// 多行：以 \ 结尾继续读
		for strings.HasSuffix(trimmed, "\\") {
			c.printContinuation()
			if !sc.Scan() {
				break
			}
			next := sc.Text()
			trimmed = strings.TrimSuffix(trimmed, "\\") + "\n" + next
			trimmed = strings.TrimSpace(trimmed)
		}

		// 以 ! 开头：直接执行 shell（对齐 agy 的 bash 直通）
		if strings.HasPrefix(trimmed, "!") {
			cmd := strings.TrimSpace(strings.TrimPrefix(trimmed, "!"))
			out, err := c.Runtime.runForeground(context.Background(), cmd, 120)
			fmt.Fprintln(c.Out, out)
			if err != nil {
				fmt.Fprintln(c.Out, "错误："+err.Error())
			}
			continue
		}

		if strings.HasPrefix(trimmed, "/") {
			handled, out, err := c.Agent.HandleSlash(trimmed)
			if err != nil {
				fmt.Fprintln(c.Out, "⚠️  "+err.Error())
				continue
			}
			if handled {
				if out == "__EXIT__" {
					c.printFooter()
					return nil
				}
				if out != "" {
					fmt.Fprintln(c.Out, out)
				}
				continue
			}
			fmt.Fprintln(c.Out, "未知命令（/help 查看）")
			continue
		}

		c.beginStream()
		c.streamedText = false
		err := c.Agent.RunTurn(context.Background(), trimmed, nil)
		c.endStream()
		if err != nil {
			fmt.Fprintln(c.Out, "⚠️  "+err.Error())
		}
		c.printStatusLine()
	}
}

func (c *CLI) printHeader() {
	model := c.Session.Model
	// 横幅不用 emoji：这是 CLI 的第一眼观感，要和面板的单色线性图标风格一致。
	// 用「终端里常见的安全字符」而不是 svg（CLI 无法渲染 svg）：
	//   ▸ 是 Unicode 几何形状（U+25B8），不是彩色 emoji，任何等宽字体都能显示。
	fmt.Fprintf(c.Out, "\n▸ Fusion Agent · 已吸收 Antigravity CLI 1.5.10 能力（无需 Google 登录）\n")
	fmt.Fprintf(c.Out, "   模型 %s · 模式 %s · 目录 %s\n", model, c.Runtime.Settings.Mode, c.Runtime.WorkDir)
	if c.Session.Len() > 0 {
		fmt.Fprintf(c.Out, "   已续接会话 %s（%s，%d 条消息）\n", c.Session.ID, c.Session.Title, c.Session.Len())
	} else {
		fmt.Fprintf(c.Out, "   会话 %s\n", c.Session.ID)
	}
	if len(c.Runtime.Settings.Providers) == 0 {
		fmt.Fprintf(c.Out, "   ! 还没有配置模型提供方：/config 查看\n")
		if c.Runtime.Settings.PanelError != "" {
			fmt.Fprintf(c.Out, "      面板网关拉取失败：%s\n", c.Runtime.Settings.PanelError)
			fmt.Fprintf(c.Out, "      在面板终端里运行会自动注入令牌；手工运行请设 FUSION_TOKEN。\n")
		} else {
			fmt.Fprintf(c.Out, "      在面板「模型网关」里启用一个提供方，或编辑 ~/.fusion/settings.json 的 providers。\n")
		}
	}
	fmt.Fprintf(c.Out, "   输入 /help 看命令；@文件 引用文件；!命令 直接执行 shell；Shift+Tab 对应的模式切换用 /mode\n\n")
}

func (c *CLI) printFooter() {
	fmt.Fprintf(c.Out, "\n会话已保存：%s（续接用 fusionagent agent -c）\n", c.Session.ID)
}

func (c *CLI) printPrompt() {
	mode := c.Runtime.Settings.Mode
	// 模式标记只用几何字符（不是彩色 emoji）：
	//   ›   默认（每次改动确认）
	//   ±›  接受编辑
	//   »›  自动
	//   ?›  计划（只读）
	//   !›  完全放行
	// 为什么不用 ⚡📋🔥：它们是彩色 emoji，在部分终端里宽度不定，
	// 会让提示符左右跳；且与面板的单色风格不一致。
	mark := map[Mode]string{
		ModeDefault:     "›",
		ModeAcceptEdits: "±›",
		ModeAuto:        "»›",
		ModePlan:        "?›",
		ModeYolo:        "!›",
	}[mode]
	if mark == "" {
		mark = "›"
	}
	fmt.Fprintf(c.Out, "\n%s ", mark)
}

func (c *CLI) printContinuation() { fmt.Fprintf(c.Out, "… ") }

func (c *CLI) printStatusLine() {
	// statusline 脚本（对齐 agy 的 statusline 扩展）：stdout 直接显示
	if cmd := strings.TrimSpace(c.Runtime.Settings.StatusLine.Command); cmd != "" {
		out, err := runCapture(c.Runtime.WorkDir, cmd, 5*time.Second)
		if err == nil && strings.TrimSpace(out) != "" {
			fmt.Fprintln(c.Out, "   "+oneLine(out, 200))
			return
		}
	}
	todos := c.Runtime.Todos()
	done := 0
	for _, t := range todos {
		if t.Status == "done" {
			done++
		}
	}
	extra := ""
	if len(todos) > 0 {
		extra = fmt.Sprintf(" · 清单 %d/%d", done, len(todos))
	}
	// 步骤清单（update_steps）：与清单分开显示，因为它才是「本轮进度」。
	// 全部结束就不再占位（agy 1.5.16 的行为：跑完自动隐藏）。
	if v := c.Runtime.StepProgress(); v.Total > 0 && !v.AllDone {
		extra += " · " + v.Label
	}
	fmt.Fprintf(c.Out, "   [%s · %s%s · 入 %d / 出 %d]\n",
		c.Session.Model, c.Runtime.Settings.Mode, extra, c.Session.PromptTokens, c.Session.CompletionTokens)
}

// ---------- 流式输出 ----------

func (c *CLI) beginStream() {
	// 预留：流式输出前可清掉临时状态行
}

func (c *CLI) endStream() {}

// emitEvent 把事件渲染到终端。
//
// 当 output-format 是 json / stream-json 时，事件本身也以 NDJSON 输出
// （对齐 agy 的 --output-format stream-json）：否则流式文本会和最终 JSON
// 混在一起，调用方无法解析。
func (c *CLI) emitEvent(e Event) {
	c.writeEventLog(e)
	if f := c.Cfg.OutputFormat; f == "stream-json" {
		switch e.Type {
		case "text", "thinking", "tool", "tool_result", "steps", "error", "retry", "usage", "done":
			b, _ := jsonMarshal(e)
			fmt.Fprintln(c.Out, string(b))
		}
		return
	}
	// json 模式：只输出最终一条结果（不打印流式文本），保证 stdout 可被 json.Unmarshal
	if c.Cfg.OutputFormat == "json" {
		return
	}
	switch e.Type {
	case "text":
		c.streamedText = true
		fmt.Fprint(c.Out, e.Text)
	case "thinking":
		// 对齐 agy 1.5.14 的 /thinking：showThinking 打开时实时流式输出，
		// 否则只在 --verbose 下显示（不带颜色时也不刷屏）。
		if c.Runtime != nil && c.Runtime.Settings != nil && c.Runtime.Settings.ShowThinking {
			fmt.Fprint(c.Out, dim(e.Text))
		} else if c.Verbose {
			fmt.Fprint(c.Out, dim(e.Text))
		}
	case "steps":
		// 步骤清单变化：在状态行位置刷一行，不打断正在流式的正文。
		if e.Steps != nil && e.Steps.Total > 0 && c.Verbose {
			fmt.Fprintf(c.Out, "\n  ☑ %s\n", e.Steps.Label)
		}
	case "tool":
		fmt.Fprintf(c.Out, "\n  ⚙ %s %s\n", e.Tool.Name, oneLine(e.Tool.Args, 160))
	case "tool_result":
		if c.Verbose {
			fmt.Fprintf(c.Out, "     ↳ %s\n", oneLine(e.Text, 300))
		}
	case "retry":
		fmt.Fprintf(c.Out, "\n  ⟳ 第 %d 次重试（%s）\n", e.Attempt, oneLine(e.Message, 160))
	case "error":
		fmt.Fprintf(c.Out, "\n  ⚠️  %s\n", e.Message)
	}
}

func dim(s string) string {
	if s == "" {
		return s
	}
	return "\x1b[2m" + s + "\x1b[0m"
}

// ---------- 终端确认 ----------

type approval struct {
	req      ApprovalRequest
	response chan bool
}

// terminalApprover 在终端里用 Y/n/a 询问用户。
type terminalApprover struct {
	c *CLI
}

func (c *CLI) newTerminalApprover() *terminalApprover { return &terminalApprover{c: c} }

func (t *terminalApprover) Approve(req ApprovalRequest) (bool, bool, error) {
	c := t.c
	if c.Cfg.NoColor {
		// 无颜色（管道）时无法交互 → 只有低风险才放行
		if req.Risk == "low" {
			return true, false, nil
		}
		return false, false, fmt.Errorf("非交互环境且需要确认（%s）：请用 --dangerously-skip-permissions 或 /mode 调整", req.Title)
	}
	fmt.Fprintf(c.Out, "\n┌─ 需要确认 ─────────────────────────────────────────\n")
	fmt.Fprintf(c.Out, "│ %s\n", req.Title)
	if req.Detail != "" {
		for _, line := range strings.Split(req.Detail, "\n") {
			fmt.Fprintf(c.Out, "│ %s\n", line)
		}
	}
	if req.RuleHit != "" {
		fmt.Fprintf(c.Out, "│ 原因：%s（风险 %s）\n", req.RuleHit, req.Risk)
	}
	if req.Diff != "" {
		fmt.Fprintf(c.Out, "├─ 变更预览 ─\n")
		for _, line := range strings.Split(trimOutput(req.Diff, 3000), "\n") {
			fmt.Fprintf(c.Out, "│ %s\n", line)
		}
	}
	fmt.Fprintf(c.Out, "└─ 允许？[y] 允许一次  [a] 本次会话都允许  [d] 拒绝（默认）：")
	sc := bufio.NewScanner(c.In)
	if !sc.Scan() {
		return false, false, fmt.Errorf("没有读到输入，视为拒绝")
	}
	ans := strings.ToLower(strings.TrimSpace(sc.Text()))
	switch ans {
	case "y", "yes":
		return true, false, nil
	case "a", "all", "always":
		return true, true, nil
	default:
		return false, false, nil
	}
}

// ---------- 小工具 ----------

func runCapture(dir, command string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := shellCommandCtx(ctx, "", command)
	cmd.Dir = dir
	b, err := cmd.Output()
	return string(b), err
}

var jsonMarshal = func(v any) ([]byte, error) { return jsonMarshalImpl(v) }

func parseJSON(s string, v any) error { return jsonUnmarshalImpl(s, v) }
