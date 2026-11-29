package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/keepalive"
)

// Agent 驱动「一轮对话 → 多次工具调用 → 结论」的循环。
type Agent struct {
	Client  *Client
	Session *Session
	Runtime *Runtime
	// Emit 流式事件（文本/思考/工具/用量）
	Emit Emitter
	// OnTool 在工具执行前后回调，便于面板渲染工具卡片
	OnTool func(phase string, call ToolCall, result string, err error)

	// DisableSlash 为 true 时不做斜杠命令与 @文件 展开（对齐 agy --disable-slash-commands）。
	// 一次性/CI 场景下必须能拿到「原样输入」，否则以 / 开头的提示词会被当成命令吃掉。
	DisableSlash bool

	// pending 是待执行的子代理结果（用于并行）
	subMu sync.Mutex
	subs  []*subagentRun
}

// NewAgent 组装一次会话。
func NewAgent(sess *Session, rt *Runtime) *Agent {
	return &Agent{Client: NewClient(), Session: sess, Runtime: rt}
}

// subagentRun 是一个子代理执行记录。
type subagentRun struct {
	ID     string
	Prompt string
	Kind   string
	Status string
	Result string
	Err    string
	Start  string
	End    string
}

// MaxTurns 默认上限。
func maxTurns(s *Settings) int {
	if s != nil && s.MaxTurns > 0 {
		return s.MaxTurns
	}
	return 100
}

// RunTurn 执行一轮：用户输入 → 模型 → 工具 → 模型 … 直到没有工具调用。
func (a *Agent) RunTurn(ctx context.Context, userInput string, images []string) error {
	rt := a.Runtime
	sess := a.Session
	s := rt.Settings

	// 会话开始 hook（只跑一次）
	a.hookOnce("SessionStart", "")

	// @文件引用 与 /命令 展开
	expanded, err := a.expandInput(userInput)
	if err != nil {
		return err
	}
	if strings.TrimSpace(expanded) == "" && len(images) == 0 {
		return nil
	}

	sess.Append(Message{Role: "user", Content: expanded, Images: images})
	sess.AutoTitle()

	maxT := maxTurns(s)
	for turn := 0; turn < maxT; turn++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		// 自动压缩：估算上下文是否接近上限
		if s.AutoCompact && a.shouldCompact() {
			msg := sess.Compact(s.SessionLimit, "auto")
			a.emitText("\n\n[上下文压缩] " + msg + "\n\n")
		}

		req := ChatRequest{
			Model:          sess.Model,
			Messages:       sess.Snapshot(),
			System:         a.systemPrompt(),
			Tools:          rt.ToolDefs(),
			MaxTokens:      s.MaxTokens,
			Temperature:    s.Temperature,
			ThinkingBudget: thinkingBudget(s),
		}
		msg, pt, ct, err := a.Client.Complete(ctx, s, req, a.Emit)
		if err != nil {
			return err
		}
		sess.Append(msg)
		sess.MarkTurn(pt, ct)

		if len(msg.ToolCalls) == 0 {
			a.hookOnce("SessionEnd", "")
			return nil
		}
		// 执行工具（同一批内并行；有写操作时按顺序以保持因果）
		results := a.execToolCalls(ctx, msg.ToolCalls)
		for i, tc := range msg.ToolCalls {
			sess.Append(Message{
				Role: "tool", ToolCallID: tc.ID, Name: tc.Name, Content: results[i],
			})
		}
	}
	return fmt.Errorf("已达到最大轮次 %d，自动停止（可用 /max-turns 调整）", maxT)
}

// execToolCalls 顺序执行（工具之间常有依赖：先写文件再跑测试）。
// 只读工具会并行加速。
func (a *Agent) execToolCalls(ctx context.Context, calls []ToolCall) []string {
	out := make([]string, len(calls))
	allReadOnly := true
	for _, c := range calls {
		switch c.Name {
		// update_steps 走顺序执行：它改的是共享的步骤清单，
		// 与其它工具并行会让 N/M 出现回退（先完成的被后完成的覆盖）。
		case "read_file", "list_dir", "glob", "grep", "todo_read", "step_read", "skill_list", "skill_view", "task_list", "task_output":
		default:
			allReadOnly = false
		}
	}
	if allReadOnly && len(calls) > 1 {
		var wg sync.WaitGroup
		for i, c := range calls {
			wg.Add(1)
			go func(i int, c ToolCall) {
				defer wg.Done()
				out[i] = a.runOneTool(ctx, c)
			}(i, c)
		}
		wg.Wait()
		return out
	}
	for i, c := range calls {
		out[i] = a.runOneTool(ctx, c)
	}
	return out
}

func (a *Agent) runOneTool(ctx context.Context, call ToolCall) string {
	// Pre hook：可拒绝
	if pre := a.Runtime.hookRunner.Run("PreToolUse", call.Name, parseArgs(call.Args)); pre.Deny {
		res := "已被 hook 阻止：" + pre.Reason
		a.notifyTool("done", call, res, nil)
		return res
	}
	if a.OnTool != nil {
		a.OnTool("start", call, "", nil)
	}
	res, err := a.Runtime.Execute(ctx, call)
	// Post hook：输出附加
	if post := a.Runtime.hookRunner.Run("PostToolUse", call.Name, parseArgs(call.Args)); post.Output != "" {
		if err != nil {
			res = err.Error() + "\n" + post.Output
			err = nil
		} else {
			res += "\n" + post.Output
		}
	}
	if err != nil {
		res = "错误：" + err.Error()
		a.notifyTool("done", call, res, err)
		return res
	}
	a.notifyTool("done", call, res, nil)
	// 步骤清单变化后立刻推一帧，界面不必等下一轮模型回复才更新 N/M。
	if call.Name == "update_steps" || call.Name == "step_read" {
		if a.Emit != nil {
			if v := a.Runtime.StepProgress(); v.Total > 0 {
				a.Emit(Event{Type: "steps", Steps: &v})
			}
		}
	}
	return res
}

func (a *Agent) notifyTool(phase string, call ToolCall, res string, err error) {
	if a.OnTool != nil {
		a.OnTool(phase, call, res, err)
	}
	if a.Emit != nil {
		a.Emit(Event{Type: "tool_result", Tool: &call, Text: trimOutput(res, 4000), Message: errString(err)})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func parseArgs(raw string) map[string]any {
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return map[string]any{}
	}
	return m
}

func (a *Agent) emitText(t string) {
	if a.Emit != nil {
		a.Emit(Event{Type: "text", Text: t})
	}
}

func (a *Agent) hookOnce(event, tool string) {
	a.Runtime.hookRunner.Run(event, "session", map[string]any{"event": event})
}

// thinkingBudget 把 effort 映射到思考预算（吸收 agy 的 --effort / thinkingConfig）。
func thinkingBudget(s *Settings) int {
	if s == nil {
		return 0
	}
	if s.ThinkingBudget > 0 {
		return s.ThinkingBudget
	}
	switch strings.ToLower(strings.TrimSpace(s.Effort)) {
	case "low":
		return 1024
	case "medium":
		return 4096
	case "high":
		return 8192
	case "xhigh":
		return 16384
	case "max":
		return 32768
	}
	return 0
}

// shouldCompact 估算上下文占用：按字符数近似 token（中文约 1 字 1 token，
// 英文约 4 字符 1 token，统一按 3 字符 1 token 保守估计）。
//
// 阈值两种口径（对齐 agy 1.5.15 的 `/context` 行为）：
//   - compactAt 显式值（"700000" / "800K" / "0.5M" / "80%"）优先；
//   - 否则用 compactThreshold 比例 × 默认上下文窗口。
func (a *Agent) shouldCompact() bool {
	s := a.Runtime.Settings
	msgs := a.Session.Snapshot()
	chars := 0
	for _, m := range msgs {
		chars += len(m.Content) + len(m.Args())
	}
	if tokens, ok := ParseCompactAt(s.CompactAt); ok && tokens > 0 {
		return chars > int(float64(tokens)*3) // 3 字符 ≈ 1 token
	}
	// 默认阈值：接近 120k token 压缩（可用 compactThreshold 调整比例）
	if s.CompactThreshold <= 0 {
		s.CompactThreshold = 0.75
	}
	limitChars := int(float64(400000) * s.CompactThreshold)
	return chars > limitChars
}

// ParseCompactAt 解析压缩阈值表达式。
//
// 支持三种写法（与 agy 的 AGY_CLI_AUTO_COMPACT_OVERRIDE 同构）：
//
//	"700000" → 700000 token
//	"800K" / "0.5M" → 800_000 / 500_000 token
//	"80%" → 按 DefaultContextWindow 的百分比
//
// 空串返回 ok=false（调用方退回比例口径），非法输入同样返回 false，
// 让上层继续用默认值 —— 不因为一个错字就让自动压缩失效。
func ParseCompactAt(v string) (int, bool) {
	raw := strings.TrimSpace(strings.ToLower(v))
	if raw == "" {
		return 0, false
	}
	mult := 1.0
	switch {
	case strings.HasSuffix(raw, "%"):
		f, err := strconv.ParseFloat(strings.TrimSuffix(raw, "%"), 64)
		if err != nil || f <= 0 {
			return 0, false
		}
		return int(float64(DefaultContextWindow) * f / 100), true
	case strings.HasSuffix(raw, "k"):
		mult, raw = 1000, strings.TrimSuffix(raw, "k")
	case strings.HasSuffix(raw, "m"):
		mult, raw = 1_000_000, strings.TrimSuffix(raw, "m")
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || f <= 0 {
		return 0, false
	}
	return int(f * mult), true
}

// DefaultContextWindow 是没有显式阈值时使用的上下文窗口（token）。
//
// 取值 400_000/3：与旧逻辑 400k 字符 ≈ 133k token 对齐，
// 只把「字符」换成「token」这一层表述，行为不变。
const DefaultContextWindow = 133_000

// Args 返回消息里工具参数的字符数（用于估算）。
func (m Message) Args() string {
	var sb strings.Builder
	for _, tc := range m.ToolCalls {
		sb.WriteString(tc.Args)
	}
	return sb.String()
}

// ---------- 输入展开：@文件 与 /命令 ----------

func (a *Agent) expandInput(input string) (string, error) {
	if a.DisableSlash {
		// 原样下发：--disable-slash-commands 的语义就是「别替我解析」
		return input, nil
	}
	text := input
	if strings.HasPrefix(strings.TrimSpace(text), "/") {
		handled, out, err := a.handleSlash(text)
		if err != nil {
			return "", err
		}
		if handled {
			return out, nil
		}
	}
	return a.expandAtRefs(text), nil
}

// expandAtRefs 把 @path 变成「文件内容附录」，避免模型凭猜测读文件。
func (a *Agent) expandAtRefs(text string) string {
	fields := strings.Fields(text)
	var refs []string
	for _, f := range fields {
		if strings.HasPrefix(f, "@") && len(f) > 1 {
			refs = append(refs, strings.Trim(f[1:], `"'`))
		}
	}
	if len(refs) == 0 {
		return text
	}
	var sb strings.Builder
	sb.WriteString(text)
	sb.WriteString("\n\n<REFERENCED_FILES>\n")
	for _, r := range refs {
		content, err := a.Runtime.ReadFile(r, 0, 0)
		if err != nil {
			fmt.Fprintf(&sb, "### %s\n（无法读取：%v）\n\n", r, err)
			continue
		}
		fmt.Fprintf(&sb, "### %s\n```\n%s\n```\n\n", r, trimOutput(content, 30000))
	}
	sb.WriteString("</REFERENCED_FILES>")
	return sb.String()
}

// ---------- 系统提示 ----------

func (a *Agent) systemPrompt() string {
	rt := a.Runtime
	s := rt.Settings
	var sb strings.Builder
	sb.WriteString(`你是 Fusion Agent，运行在「融合Agent」多 Agent 控制面板内的编程助手。
你的能力对齐 Antigravity CLI，但完全不依赖 Google 账号：所有模型请求都走用户配置的提供方（任意 OpenAI / Anthropic / Gemini 兼容上游）。

`)
	fmt.Fprintf(&sb, "工作目录：%s\n操作系统：%s/%s\n当前模型：%s\n执行模式：%s\n",
		rt.WorkDir, runtime.GOOS, runtime.GOARCH, a.Session.Model, s.Mode)
	if string(s.Mode) == string(ModePlan) {
		sb.WriteString("注意：当前是「计划模式」，只能读文件与搜索，不能写文件或执行命令。请先给出方案与涉及文件。\n")
	}

	sb.WriteString(`
行为准则：
1. 先看再改：改动前用 read_file / grep / glob 确认现状，不要凭记忆猜文件内容。
2. 改动最小化：只改与任务相关的部分，保留用户其它配置与代码风格。
3. 编辑用 edit_file / multi_edit 做精确替换（old_string 要唯一），整文件重写只在新建或确实整体重写时用 write_file。
4. 长任务先列清单：用 todo_write 写清楚步骤，做完一步更新一步，避免中途迷路。
   多步任务同时用 update_steps 维护「本轮执行步骤」（带稳定 key、只改状态）——
   界面与状态行靠它显示 N/M 进度；todo_write 是给用户看的待办，两者不要混用。
   需要多个独立子任务并行时，用 run_workflow 一次声明（id / prompt / dependsOn），
   不要在主上下文里连续派生五六个 task_agent 再自己拼结论。
5. 长命令（dev server、watch、大测试）用 run_command 的 run_in_background，再用 task_output 读输出。
6. 需要独立调研或并行探索时用 task_agent 派子代理，不要在主上下文里堆砌大量无关输出。
7. 结论先行：回答用中文，先给结论再给细节；代码用 Markdown 代码块。
8. 不要假装成功：工具失败要如实说明原因，并给出下一步可执行建议；不要用「已修复」掩盖未验证的结果。
9. 无法确定时先问一句，不要猜测后大改。
`)
	if string(s.Mode) == string(ModeYolo) {
		sb.WriteString("（当前为全放行模式：没有人工确认，请格外谨慎，不要执行不可逆操作。）\n")
	}

	if dir := loadProjectGuide(rt.WorkDir); dir != "" {
		sb.WriteString("\n<PROJECT_GUIDE>\n")
		sb.WriteString(trimOutput(dir, 8000))
		sb.WriteString("\n</PROJECT_GUIDE>\n")
	}

	// 会话保持协议：面板打开终端时会注入（FUSION_KEEPALIVE=1）。
	// 通过环境变量读取而不是硬编码，好处是「面板关掉开关后立刻失效」，
	// 且协议内容只在 keepalive 包里演进一份，不会两处漂移。
	if keepalive.EnabledFromEnv() {
		sb.WriteString("\n")
		sb.WriteString(keepalive.PromptFromEnv())
		if st := keepalive.StateFromEnv(); st != "" {
			sb.WriteString("\n状态文件（开工前先读，按「下一步」继续，不要重头开始）：" + st + "\n")
		}
	}

	// 用户提示词规则（面板顶部入口）。放在会话保持之后：它更具体，
	// 冲突时应该覆盖上面的通用纪律。
	if rules := RulesFromEnv(rt.Settings); rules != "" {
		sb.WriteString("\n<USER_RULES>\n")
		sb.WriteString(trimOutput(rules, 12000))
		sb.WriteString("\n</USER_RULES>\n")
		sb.WriteString("以上 <USER_RULES> 是用户为本项目设定的规则，优先级高于你先前的默认习惯；与之冲突时按用户规则执行。\n")
	}

	if skills := rt.skills.Names(); len(skills) > 0 {
		sb.WriteString("\n可用 skills（需要时用 skill_view 读取全文再执行）：")
		sb.WriteString(strings.Join(skills, "、"))
		sb.WriteString("\n")
	}
	return sb.String()
}

// loadProjectGuide 读取项目里约定俗成的说明文件（对齐 agy 对 AGENTS.md 的处理）。
func loadProjectGuide(workDir string) string {
	cands := []string{"AGENTS.md", "CLAUDE.md", ".fusion/FUSION.md", ".fusion/instructions.md", "README.md"}
	for _, c := range cands {
		p := filepath.Join(workDir, c)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() > 64*1024 {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		text := string(b)
		if c == "README.md" {
			text = trimOutput(text, 4000)
		}
		return "来源：" + c + "\n" + text
	}
	return ""
}

// ---------- 子代理 ----------

// spawnSubagent 派生一个子代理执行独立子任务。
//
// 子代理拥有独立的上下文与工具集（只读为主），完成后只把结论回传主会话，
// 这样主上下文不会被大量探索细节污染（对齐 agy 的 subagents）。
func (rt *Runtime) spawnSubagent(ctx context.Context, prompt, kind string) (string, error) {
	p := strings.TrimSpace(prompt)
	if p == "" {
		return "", fmt.Errorf("prompt 不能为空")
	}
	if kind == "" {
		kind = "general"
	}
	// 子代理不允许无限嵌套
	if depth, _ := ctx.Value(subagentDepthKey{}).(int); depth >= 1 {
		return "", fmt.Errorf("子代理运行中不能再派生子代理（最多一层）")
	}
	subSettings := rt.Settings.Clone()
	subSettings.Mode = ModeAuto
	// 子代理不重复跑会话级 hook，避免副作用叠加
	subSettings.Hooks = map[string][]Hook{}
	subRT := NewRuntime(subSettings, rt.WorkDir, AutoApprover{AllowAll: false})
	subRT.skills = rt.skills
	subRT.mcp = rt.mcp
	subRT.allowDanger = false
	defer subRT.bg.CloseAll()

	maxT := 20
	if kind == "explore" {
		maxT = 12
	}
	subSettings.MaxTurns = maxT

	sess := NewSession(rt.WorkDir, rt.Settings.Model, subSettings.Mode)
	sess.System = ""
	sub := NewAgent(sess, subRT)
	sub.Emit = func(e Event) {
		if rt.Emit != nil && e.Type == "tool" {
			rt.Emit(Event{Type: "text", Text: "\n  ↳ 子代理调用 " + e.Tool.Name + "\n"})
		}
	}

	guidance := map[string]string{
		"explore": "你是探索型子代理：只做只读调查（读文件、搜索、看目录），输出「事实清单 + 关键文件路径 + 相关代码片段位置」。不要改任何文件。",
		"review":  "你是评审型子代理：只读代码，输出「问题清单（按严重度）+ 具体文件:行 + 建议」。不要改任何文件。",
		"general": "你是通用子代理：完成交给你的子任务，必要时读写文件，最后给出结论与所改文件清单。",
	}[kind]

	subCtx, cancel := context.WithTimeout(withDepth(ctx, 1), 10*time.Minute)
	defer cancel()
	// 注意：必须把引导随 prompt 一起交给 RunTurn。
	// 早期实现是「先 Append 一条 user 消息，再 RunTurn(ctx, "")」，
	// 而 RunTurn 对空输入会立即返回（视为无需处理），子代理因此从不请求模型，
	// 表现为「子代理没有给出结论」——写测试时抓到。
	err := sub.RunTurn(subCtx, guidance+"\n\n任务：\n"+p, nil)
	out := ""
	for _, m := range sess.Snapshot() {
		if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			out = m.Content // 取最后一条助手结论
		}
	}
	if err != nil {
		if out != "" {
			return "（子代理中途出错：" + err.Error() + "）\n\n" + out, nil
		}
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		out = "（子代理没有给出结论）"
	}
	return out, nil
}

type subagentDepthKey struct{}

func withDepth(ctx context.Context, d int) context.Context {
	return context.WithValue(ctx, subagentDepthKey{}, d)
}

// ---------- 会话内命令（斜杠命令） ----------

// SlashCommand 描述一个斜杠命令（供 /help 与面板补全）。
type SlashCommand struct {
	Name string `json:"name"`
	Args string `json:"args"`
	Desc string `json:"desc"`
	// Aliases 是同义命令名（如 /codesearch ↔ /cs ↔ /search）。
	//
	// 为什么单独一个字段而不是在表里重复三行：重复行会让自动补全出现三个
	// 看起来一样的条目，用户不知道该选哪个；而且改名时容易漏改其中一行。
	// 别名只参与「匹配」，展示时仍以 Name 为主。
	Aliases []string `json:"aliases,omitempty"`
}

// SlashCommands 返回全部命令（对齐 agy 的 / 命令集合）。
func SlashCommands() []SlashCommand {
	return []SlashCommand{
		{Name: "/help", Args: "", Desc: "显示帮助"},
		{Name: "/model", Args: "[名称]", Desc: "查看或切换模型（不带参数时列出全部可选模型）"},
		{Name: "/mode", Args: "[模式]", Desc: "切换执行模式：default/accept-edits/auto/plan/yolo"},
		{Name: "/dir", Args: "[路径]", Desc: "查看或切换工作目录"},
		{Name: "/add-dir", Args: "<路径>", Desc: "把工作目录之外的目录加入允许范围"},
		{Name: "/session", Args: "list|new|resume|rename|delete|export|fork", Desc: "会话管理"},
		{Name: "/sessions", Args: "", Desc: "列出历史会话"},
		{Name: "/compact", Args: "[保留条数]", Desc: "压缩上下文（折叠较早对话为摘要）"},
		{Name: "/checkpoint", Args: "[标签]", Desc: "打一个可回退的检查点"},
		{Name: "/rewind", Args: "[序号]", Desc: "回退到某个检查点"},
		{Name: "/clear", Args: "", Desc: "清空当前会话上下文"},
		{Name: "/todo", Args: "", Desc: "查看任务清单"},
		{Name: "/skills", Args: "", Desc: "列出可用 skills"},
		{Name: "/mcp", Args: "", Desc: "查看 MCP 服务状态"},
		{Name: "/tasks", Args: "", Desc: "查看后台任务"},
		{Name: "/kill", Args: "<id>", Desc: "终止后台任务"},
		{Name: "/config", Args: "", Desc: "查看当前生效设置"},
		{Name: "/effort", Args: "[low|medium|high|xhigh|max]", Desc: "设置推理强度（映射到思考预算）"},
		{Name: "/max-turns", Args: "[N]", Desc: "设置单轮最多工具调用轮次"},
		{Name: "/sandbox", Args: "[on|off]", Desc: "开关沙箱（禁止读 ~/.config / AppData 等凭据目录）"},
		{Name: "/allow", Args: "[规则]", Desc: "查看或添加允许规则（如 write_file:src/*）"},
		{Name: "/deny", Args: "[规则]", Desc: "查看或添加禁止规则"},
		{Name: "/status", Args: "", Desc: "显示会话与用量统计"},
		{Name: "/export", Args: "[md|json]", Desc: "导出当前会话"},
		{Name: "/repair", Args: "<agentId>", Desc: "让面板修复某个外部 Agent（需面板在运行）"},
		{Name: "/exit", Args: "", Desc: "退出"},

		// ---- 对齐 agy 1.5.10（不依赖 Google 账号/云服务）----
		{Name: "/new", Args: "[标题]", Desc: "新建会话（不保留当前上下文）"},
		{Name: "/resume", Args: "<id|前缀>", Desc: "按 ID 或唯一前缀续接会话"},
		{Name: "/fork", Args: "[标题]", Desc: "从当前会话分叉，两路独立继续"},
		{Name: "/name", Args: "[新名字]", Desc: "查看或修改会话名（/title 同义）", Aliases: []string{"/title"}},
		{Name: "/usage", Args: "", Desc: "会话用量：轮次、token、压缩次数"},
		{Name: "/context", Args: "", Desc: "上下文构成：消息分布、涉及文件、压缩状态"},
		{Name: "/diff", Args: "[路径]", Desc: "查看工作区未提交改动（git diff + 未跟踪文件）"},
		{Name: "/copy", Args: "", Desc: "取最后一条回答并尝试复制到剪贴板"},
		{Name: "/permissions", Args: "allow|deny|rm|mode <值>", Desc: "查看/编辑权限规则"},
		{Name: "/hooks", Args: "", Desc: "查看已配置的 hooks"},
		{Name: "/settings", Args: "[键 值]", Desc: "查看/快速修改可调设置"},
		{Name: "/search", Args: "[-F] <查询> [f:<glob>]", Desc: "在代码库中搜索（/codesearch、/cs 同义）", Aliases: []string{"/codesearch", "/cs"}},
		{Name: "/open", Args: "<文件>", Desc: "用 $EDITOR / $VISUAL 打开文件"},
		{Name: "/home", Args: "", Desc: "显示用户级目录（~/.fusion）"},
		{Name: "/changelog", Args: "", Desc: "查看变更记录"},
		{Name: "/agents", Args: "", Desc: "查看当前 Agent 与子代理状态"},
		{Name: "/plugin", Args: "list|install|...", Desc: "插件管理"},
		{Name: "/thinking", Args: "[on|off]", Desc: "实时显示/隐藏模型思考过程"},
		{Name: "/steps", Args: "[clear]", Desc: "查看本轮执行步骤与进度（N/M）"},
	}
}

// HandleSlash 对外暴露的命令处理（面板也能调用）。
func (a *Agent) HandleSlash(line string) (handled bool, output string, err error) {
	return a.handleSlash(line)
}

func (a *Agent) handleSlash(line string) (bool, string, error) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "/") {
		return false, "", nil
	}
	name, rest, _ := strings.Cut(line, " ")
	rest = strings.TrimSpace(rest)
	s := a.Runtime.Settings
	sess := a.Session

	// 扩展命令（对齐 agy 1.5.10 且不依赖 Google 服务）：/new /resume /fork
	// /name /usage /context /diff /copy /permissions /hooks /settings
	// /search /open /home /changelog /agents /plugin
	//
	// 放在主 switch 之前：这些是新增命令，不会与已有分支冲突；
	// 未命中的一律返回 false 继续走下面的老路径。
	if out, ok := a.slashExtra(name, rest); ok {
		return true, out, nil
	}

	switch name {
	case "/help", "/h", "/?":
		var sb strings.Builder
		sb.WriteString("命令：\n")
		for _, c := range SlashCommands() {
			fmt.Fprintf(&sb, "  %-12s %-42s %s\n", c.Name, c.Args, c.Desc)
		}
		sb.WriteString("\n其他输入直接发给模型；行首 @文件 会附带文件内容；行首 ! 直接执行 shell。\n")
		return true, sb.String(), nil

	case "/model":
		if rest != "" {
			if _, _, ok := s.ResolveModel(rest); !ok {
				return true, "", fmt.Errorf("没有可用的提供方，无法切换模型")
			}
			sess.Model = rest
			return true, "模型已切换为 " + rest, nil
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "当前模型：%s\n可选模型：\n", sess.Model)
		for _, m := range s.ModelList() {
			mark := " "
			if m == sess.Model {
				mark = "*"
			}
			fmt.Fprintf(&sb, " %s %s\n", mark, m)
		}
		return true, sb.String(), nil

	case "/mode":
		if rest == "" {
			return true, fmt.Sprintf("当前模式：%s\n可选：default / accept-edits / auto / plan / yolo", s.Mode), nil
		}
		m, ok := ValidMode(rest)
		if !ok {
			return true, "", fmt.Errorf("未知模式：%s（可选 default / accept-edits / auto / plan / yolo）", rest)
		}
		s.Mode = m
		sess.Mode = m
		return true, "模式已切换为 " + string(m), nil

	case "/dir":
		if rest == "" {
			return true, "当前目录：" + a.Runtime.WorkDir, nil
		}
		full, err := filepath.Abs(rest)
		if err != nil {
			return true, "", err
		}
		st, err := os.Stat(full)
		if err != nil || !st.IsDir() {
			return true, "", fmt.Errorf("不是有效目录：%s", full)
		}
		a.Runtime.WorkDir = full
		sess.WorkDir = full
		return true, "工作目录已切换为 " + full, nil

	case "/add-dir":
		if rest == "" {
			return true, "用法：/add-dir <绝对路径>（当前额外目录：" + strings.Join(s.ExtraDirs, ", ") + "）", nil
		}
		full, err := filepath.Abs(rest)
		if err != nil {
			return true, "", err
		}
		if st, err := os.Stat(full); err != nil || !st.IsDir() {
			return true, "", fmt.Errorf("不是有效目录：%s", full)
		}
		s.ExtraDirs = append(s.ExtraDirs, full)
		return true, "已加入允许目录：" + full, nil

	case "/session", "/sessions":
		return true, a.sessionCommand(rest), nil

	case "/compact":
		keep := s.SessionLimit
		if rest != "" {
			if n, err := parseInt(rest); err == nil && n > 0 {
				keep = n
			}
		}
		return true, sess.Compact(keep, "manual"), nil

	case "/checkpoint":
		label := rest
		if label == "" {
			label = "手动检查点 " + time.Now().Format("15:04:05")
		}
		sess.Checkpoint(label)
		return true, "已打检查点：" + label, nil

	case "/rewind":
		idx := len(sess.Checkpoints) - 1
		if rest != "" {
			if n, err := parseInt(rest); err == nil {
				idx = n - 1
			}
		}
		msg, err := sess.Rewind(idx)
		if err != nil {
			return true, "", err
		}
		return true, msg, nil

	case "/clear":
		sess.mu.Lock()
		sess.Messages = nil
		sess.mu.Unlock()
		return true, "已清空当前会话上下文（会话 ID 保留：" + sess.ID + "）", nil

	case "/todo":
		return true, a.Runtime.renderTodos(), nil

	case "/skills":
		return true, a.Runtime.skills.Render(), nil

	case "/mcp":
		items := a.Runtime.mcp.Status()
		if len(items) == 0 {
			return true, "（没有配置 MCP 服务。可在 ~/.fusion/settings.json 的 mcpServers 里添加）", nil
		}
		var sb strings.Builder
		for _, it := range items {
			fmt.Fprintf(&sb, "- %v：%v（工具 %v）%v\n", it["name"], it["status"], it["tools"], it["error"])
		}
		return true, sb.String(), nil

	case "/tasks":
		return true, a.Runtime.bg.Render(), nil

	case "/kill":
		if rest == "" {
			return true, "用法：/kill <任务ID>", nil
		}
		msg, err := a.Runtime.bg.Kill(rest)
		if err != nil {
			return true, "", err
		}
		return true, msg, nil

	case "/config":
		b, _ := json.MarshalIndent(s, "", "  ")
		return true, string(b), nil

	case "/effort":
		if rest == "" {
			return true, fmt.Sprintf("当前 effort=%s（思考预算 %d）", s.Effort, thinkingBudget(s)), nil
		}
		switch strings.ToLower(rest) {
		case "low", "medium", "high", "xhigh", "max", "off", "none":
			s.Effort = strings.ToLower(rest)
			return true, fmt.Sprintf("effort=%s（思考预算 %d）", s.Effort, thinkingBudget(s)), nil
		}
		return true, "", fmt.Errorf("用法：/effort low|medium|high|xhigh|max|off")

	case "/max-turns":
		if rest == "" {
			return true, fmt.Sprintf("当前 maxTurns=%d", maxTurns(s)), nil
		}
		n, err := parseInt(rest)
		if err != nil || n < 1 || n > 1000 {
			return true, "", fmt.Errorf("需要 1-1000 的整数")
		}
		s.MaxTurns = n
		return true, fmt.Sprintf("maxTurns=%d", n), nil

	case "/sandbox":
		switch strings.ToLower(rest) {
		case "on", "true", "1":
			s.Sandbox = true
		case "off", "false", "0":
			s.Sandbox = false
		case "":
			return true, fmt.Sprintf("沙箱当前为 %v（on 时禁止读 ~/.config、AppData\\Roaming、.git-credentials）", s.Sandbox), nil
		default:
			return true, "", fmt.Errorf("用法：/sandbox on|off")
		}
		return true, fmt.Sprintf("沙箱已设为 %v", s.Sandbox), nil

	case "/allow", "/deny":
		list := &s.Allow
		if name == "/deny" {
			list = &s.Deny
		}
		if rest == "" {
			if len(*list) == 0 {
				return true, name + " 规则为空", nil
			}
			return true, strings.Join(*list, "\n"), nil
		}
		*list = append(*list, rest)
		return true, "已添加规则：" + rest, nil

	case "/status":
		var sb strings.Builder
		fmt.Fprintf(&sb, "会话：%s（%s）\n模型：%s\n模式：%s\n目录：%s\n消息：%d 条\n轮次：%d\nToken：入 %d / 出 %d\n检查点：%d 个\n后台任务：%d 个\n",
			sess.Title, sess.ID, sess.Model, s.Mode, a.Runtime.WorkDir, sess.Len(), sess.Turns,
			sess.PromptTokens, sess.CompletionTokens, len(sess.Checkpoints), len(a.Runtime.bg.Snapshot()))
		if len(sess.Compactions) > 0 {
			fmt.Fprintf(&sb, "最近压缩：%s\n", sess.Compactions[len(sess.Compactions)-1].At)
		}
		return true, sb.String(), nil

	case "/export":
		if strings.EqualFold(rest, "json") {
			return true, sess.ExportJSON(), nil
		}
		md := sess.ExportMarkdown()
		if a.Runtime.Settings != nil {
			dir := filepath.Join(a.Runtime.WorkDir, ".fusion", "exports")
			if err := os.MkdirAll(dir, 0o755); err == nil {
				p := filepath.Join(dir, sess.ID+".md")
				_ = os.WriteFile(p, []byte(md), 0o644)
				return true, "已导出到 " + p + "\n\n" + md, nil
			}
		}
		return true, md, nil

	case "/repair":
		if rest == "" {
			return true, "用法：/repair <agentId>", nil
		}
		msg, err := a.callRepair(rest)
		if err != nil {
			return true, "", err
		}
		return true, msg, nil

	case "/exit", "/quit", "/q":
		return true, "__EXIT__", nil
	}
	return false, "", nil
}

func (a *Agent) sessionCommand(rest string) string {
	sess := a.Session
	parts := strings.Fields(rest)
	sub := ""
	if len(parts) > 0 {
		sub = parts[0]
	}
	arg := strings.TrimSpace(strings.TrimPrefix(rest, sub))
	switch sub {
	case "list", "":
		items, err := a.store().List()
		if err != nil {
			return "读取会话失败：" + err.Error()
		}
		if len(items) == 0 {
			return "（还没有历史会话）"
		}
		var sb strings.Builder
		for _, it := range items {
			mark := " "
			if it.ID == sess.ID {
				mark = "*"
			}
			fmt.Fprintf(&sb, "%s %-16s %-30s %d 条  %s\n", mark, it.ID, firstLine(it.Title, 28), it.Messages, it.UpdatedAt)
		}
		return sb.String()
	case "new":
		ns := NewSession(sess.WorkDir, sess.Model, sess.Mode)
		a.store().Attach(ns)
		_ = a.store().Save(ns)
		sess.Adopt(ns)
		return "已新建会话：" + ns.ID
	case "resume", "use":
		if arg == "" {
			return "用法：/session resume <id>"
		}
		loaded, err := a.store().Load(arg)
		if err != nil {
			return "会话不存在：" + arg
		}
		a.store().Attach(loaded)
		sess.Adopt(loaded)
		return "已切到会话：" + loaded.ID + "（" + loaded.Title + "）"
	case "rename":
		if arg == "" {
			return "用法：/session rename <新标题>"
		}
		sess.SetTitle(arg)
		return "标题已改为：" + arg
	case "delete":
		if arg == "" {
			return "用法：/session delete <id>"
		}
		if err := a.store().Delete(arg); err != nil {
			return "删除失败：" + err.Error()
		}
		return "已删除会话：" + arg
	case "fork":
		f := sess.Fork()
		a.store().Attach(f)
		_ = a.store().Save(f)
		sess.Adopt(f)
		return "已分叉为新会话：" + f.ID
	case "export":
		return sess.ExportMarkdown()
	}
	return "未知子命令：" + sub + "（可用 list/new/resume/rename/delete/fork/export）"
}

func (a *Agent) store() *SessionStore {
	return DefaultSessionStore()
}

func parseInt(s string) (int, error) {
	var n int
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

// Checkpoints 返回检查点列表（面板用）。
func (a *Agent) Checkpoints() []Checkpoint {
	a.Session.mu.Lock()
	defer a.Session.mu.Unlock()
	out := make([]Checkpoint, len(a.Session.Checkpoints))
	copy(out, a.Session.Checkpoints)
	return out
}

// SortedExtraDirs 返回去重排序后的额外目录（诊断展示用）。
func SortedExtraDirs(s *Settings) []string {
	out := append([]string{}, s.ExtraDirs...)
	sort.Strings(out)
	return out
}
