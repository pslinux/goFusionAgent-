package agentcore

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Decision 是权限判定结果。
type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionAsk   Decision = "ask"
	DecisionDeny  Decision = "deny"
)

// ApprovalRequest 是一次需要用户确认的操作。
type ApprovalRequest struct {
	Tool    string `json:"tool"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Diff    string `json:"diff,omitempty"`
	Risk    string `json:"risk"` // low | medium | high
	RuleHit string `json:"ruleHit,omitempty"`
}

// Approver 由宿主实现：终端里读 stdin，面板里发 WebSocket 并等待。
//
// 返回 (allow, remember, error)。remember=true 表示「本次会话内同类操作不再问」。
type Approver interface {
	Approve(req ApprovalRequest) (allow bool, remember bool, err error)
}

// AutoApprover 用于 -p / 服务端无人值守：全部拒绝，避免静默执行危险操作。
type AutoApprover struct{ AllowAll bool }

func (a AutoApprover) Approve(req ApprovalRequest) (bool, bool, error) {
	return a.AllowAll, false, nil
}

// Runtime 是一次会话的运行时环境（工具执行、权限、后台任务）。
type Runtime struct {
	Settings *Settings
	WorkDir  string
	Session  *Session

	Approver Approver
	// Emit 用于把工具进度推给前端/终端
	Emit func(Event)

	mu          sync.Mutex
	remembered  map[string]bool
	bg          *BackgroundTasks
	todos       []Todo
	steps       []Step
	skills      *SkillSet
	mcp         *MCPManager
	hookRunner  *HookRunner
	lastCommand string
	allowDanger bool
	// allowAll 是**本会话**的「全部同意」：勾选后不再逐个弹确认。
	//
	// 为什么不复用 remembered：remembered 的键是「工具 + 目录/命令首词」，
	// 换一个文件、换一条命令就要再问一次——这正是用户抱怨「还是要挨个确认」的原因。
	//
	// 与 allowDanger 的分工（沿用 D-279）：即使 allowAll 打开，
	// 高危命令（rm -rf /、format、curl|sh…）仍然会问，除非同时开 allowAllDanger。
	// 想「一次都不问」需要两个开关都打开，界面上是两颗按钮。
	allowAll       bool
	allowAllDanger bool
}

// NewRuntime 构造运行时。
func NewRuntime(s *Settings, workDir string, approver Approver) *Runtime {
	if s == nil {
		s = DefaultSettings()
	}
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	abs, err := filepath.Abs(workDir)
	if err == nil {
		workDir = abs
	}
	rt := &Runtime{
		Settings:    s,
		WorkDir:     workDir,
		Approver:    approver,
		remembered:  map[string]bool{},
		allowDanger: s.AllowDestructive,
	}
	rt.bg = NewBackgroundTasks()
	rt.skills = LoadSkills(workDir, s)
	rt.mcp = NewMCPManager(s)
	rt.hookRunner = &HookRunner{rt: rt}
	return rt
}

// Close 释放后台任务与 MCP 连接。
func (rt *Runtime) Close() {
	if rt.bg != nil {
		rt.bg.CloseAll()
	}
	if rt.mcp != nil {
		rt.mcp.Close()
	}
}

// ---------- 权限 ----------

var destructivePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+(-[a-z]*r[a-z]*f[a-z]*|-[a-z]*f[a-z]*r[a-z]*)\s+(/|~|\$HOME|\*)\s*$`),
	regexp.MustCompile(`(?i)\bmkfs(\.\w+)?\b`),
	regexp.MustCompile(`(?i)\bdd\s+.*\bof=/dev/`),
	regexp.MustCompile(`(?i)\b(format|diskpart)\b.*\b[a-z]:`),
	regexp.MustCompile(`(?i)\bdel\s+/[fsq].*\b[a-z]:\\?\s*$`),
	regexp.MustCompile(`(?i)\bremove-item\b.*-recurse.*\b[a-z]:\\?\s*$`),
	regexp.MustCompile(`(?i)\b(shutdown|reboot|halt|poweroff)\b`),
	regexp.MustCompile(`(?i):\(\)\s*\{\s*:\|:&\s*\};:`), // fork bomb
	regexp.MustCompile(`(?i)\bchmod\s+-R\s+777\s+/\s*$`),
	regexp.MustCompile(`(?i)\bgit\s+push\s+.*--force`),
	regexp.MustCompile(`(?i)\bcurl\b[^|]*\|\s*(ba)?sh\b`),
	regexp.MustCompile(`(?i)\biwr\b[^|]*\|\s*iex\b`),
}

// IsDestructive 判断命令是否属于「不可自动放行」的高危操作。
func IsDestructive(command string) bool {
	for _, re := range destructivePatterns {
		if re.MatchString(command) {
			return true
		}
	}
	return false
}

// readOnlyCommands 是 auto 模式下可直接放行的只读命令前缀。
var readOnlyCommands = []string{
	"ls", "dir", "pwd", "cd", "cat", "type", "head", "tail", "wc", "find", "grep", "rg",
	"git status", "git log", "git diff", "git show", "git branch", "git remote", "git blame",
	"go version", "go env", "go list", "go vet", "go build", "go test", "gofmt -l",
	"node --version", "npm --version", "npm ls", "pnpm --version", "yarn --version",
	"python --version", "pip list", "echo", "whoami", "hostname", "date", "uname",
	"docker ps", "docker images", "kubectl get", "which", "where", "file", "stat",
	"tree", "du", "df", "sort", "uniq", "diff", "sed -n", "awk", "jq",
}

func isReadOnlyCommand(cmd string) bool {
	c := strings.TrimSpace(strings.ToLower(cmd))
	// 管道/重定向/命令串联一律不算只读
	if strings.ContainsAny(c, "|><;&") || strings.Contains(c, "`") || strings.Contains(c, "$(") {
		return false
	}
	for _, p := range readOnlyCommands {
		if c == p {
			return true
		}
		if strings.HasPrefix(c, p+" ") {
			return true
		}
	}
	return false
}

// Decide 结合模式、规则表判定某个工具调用是否放行。
func (rt *Runtime) Decide(tool string, args map[string]any) (Decision, string) {
	// 1) 显式 deny 规则最高优先
	if hit, rule := rt.matchRules(rt.Settings.Deny, tool, args); hit {
		return DecisionDeny, "命中禁止规则：" + rule
	}
	// 1b) 计划模式是「只读契约」，优先级高于「别问我」：
	//     用户开了全部同意，不等于允许在计划模式里改文件（那是改功能语义，不是少问一句）。
	if rt.Settings.Mode == ModePlan && !isReadOnlyTool(tool) {
		return DecisionDeny, "计划模式只读：不允许修改文件或执行命令（可 /mode accept-edits 切换）"
	}
	dangerous := isDangerousCall(tool, args)
	// 2) 危险命令：除已显式允许高危，否则一律确认
	if dangerous && !rt.allowDanger && !rt.DangerAllowed() {
		return DecisionAsk, "高危命令（可能造成不可恢复的破坏）"
	}
	// 2b) 本会话「全部同意」：常规操作直接放行；打开高危放行时连高危也放行。
	//
	// 放在 allow/ask 规则之前，是因为它是用户刚刚在界面上点下的显式意图，
	// 比配置里的规则更「当下」；但仍排在 deny 与计划模式之后——
	// 「全部同意」不等于「允许擦盘」，也不等于「放弃只读模型」。
	if rt.AllAllowed() && (!dangerous || rt.DangerAllowed()) {
		return DecisionAllow, "本会话已全部同意"
	}
	// 3) allow 规则
	if hit, rule := rt.matchRules(rt.Settings.Allow, tool, args); hit {
		return DecisionAllow, "命中允许规则：" + rule
	}
	// 4) ask 规则
	if hit, rule := rt.matchRules(rt.Settings.Ask, tool, args); hit {
		return DecisionAsk, "命中确认规则：" + rule
	}
	// 5) 会话内「本次都允许」记忆
	rt.mu.Lock()
	remembered := rt.remembered[rt.rememberKey(tool, args)]
	rt.mu.Unlock()
	if remembered {
		return DecisionAllow, "本次会话已允许"
	}

	// 6) 工具与模式
	readOnlyTool := isReadOnlyTool(tool)
	if readOnlyTool {
		return DecisionAllow, "只读工具"
	}
	switch rt.Settings.Mode {
	case ModePlan:
		return DecisionDeny, "计划模式只读：不允许修改文件或执行命令（可 /mode accept-edits 切换）"
	case ModeYolo:
		return DecisionAllow, "全放行模式"
	case ModeAcceptEdits:
		if tool == "write_file" || tool == "edit_file" || tool == "multi_edit" {
			return DecisionAllow, "接受编辑模式"
		}
		return DecisionAsk, "接受编辑模式下命令仍需确认"
	case ModeAuto:
		// 吸收 agy 1.5.14 / 1.5.16：Auto 模式不再「一律拒绝越界访问」。
		//   - 读工作区外的文件：直接放行（1.5.14 起 agy 就是这么做的）；
		//   - 写/改工作区外的文件：只有在「版本库内」或「纯新增内容」时放行
		//     （1.5.16 起），覆盖既有行、隐藏路径、VCS 元数据仍然要问。
		// 为什么要跟着改：用户抱怨「Auto 模式下读个配置也要点确认」，
		// 而把越界读也交给 Auto 判定，正是 agy 后来修掉的那个坑。
		if mayAutoOutside(rt, tool, args) {
			return DecisionAllow, "自动模式：工作区外的读取或纯新增写入"
		}
		if tool == "run_command" {
			if isReadOnlyCommand(strArg(args, "command")) {
				return DecisionAllow, "自动模式：只读命令"
			}
			return DecisionAsk, "自动模式：写操作命令需确认"
		}
		if tool == "write_file" || tool == "edit_file" || tool == "multi_edit" {
			// 工作区内的编辑：Auto 模式一直自动放行。
			// 越界的编辑必须交给 mayAutoOutside 判上面的两条口径 ——
			// 否则这个「一律放行」分支会把刚加上的越界保护整个吃掉
			// （实测：Auto 模式覆盖工作区外非版本库文件被静默放行）。
			if out, _ := rt.resolveOutside(strArg(args, "path")); out != "" {
				return DecisionAsk, "自动模式：工作区外的覆盖/编辑需确认（新建或在版本库内才自动放行）"
			}
			return DecisionAllow, "自动模式：文件编辑自动放行"
		}
		return DecisionAsk, "需要确认"
	default:
		return DecisionAsk, "默认模式：每次改动都需确认"
	}
}

// Grant 记录「本次会话允许同类操作」。
func (rt *Runtime) Grant(tool string, args map[string]any) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.remembered[rt.rememberKey(tool, args)] = true
}

// ---------- 「全部同意」（本会话范围） ----------

// AllowAll 返回「全部同意」是否已打开。
func (rt *Runtime) AllowAll() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.allowAll
}

// Alias 保持调用点可读性：Decide 里读的是同一个标志。
func (rt *Runtime) AllAllowed() bool { return rt.AllowAll() }

// DangerAllowed 返回「连高危命令也放行」是否已打开。
func (rt *Runtime) DangerAllowed() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.allowAllDanger
}

// SetAllowAll 打开/关闭本会话的「全部同意」。
//
// danger=true 表示同时放行高危命令。两条约束：
//   - 关掉 allowAll 时必须一起关掉 danger（避免「以为关了就安全」的错觉，
//     而高危其实还开着）；
//   - danger 只能在 allowAll 打开时才有意义（单独开它没有语义）。
//
// 这两个开关都是**内存态**：换会话 / 重启即失效。它们是「这次别烦我」，
// 不是持久策略——持久策略在「安全设置 → Agent 权限」里（config.permissions）。
func (rt *Runtime) SetAllowAll(on bool, danger bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.allowAll = on
	rt.allowAllDanger = on && danger
}

// PermissionState 是前端用来渲染「全部同意」按钮的状态。
type PermissionState struct {
	AllowAll       bool   `json:"allowAll"`
	AllowAllDanger bool   `json:"allowAllDanger"`
	// FullySilent：常规与高危都不再问。
	FullySilent bool   `json:"fullySilent"`
	Warning     string `json:"warning,omitempty"`
	Mode        string `json:"mode"`
}

// PermissionState 返回当前会话的放行状态（含「仍未静默」的原因）。
func (rt *Runtime) PermissionState() PermissionState {
	rt.mu.Lock()
	allowAll, danger := rt.allowAll, rt.allowAllDanger
	mode := string(rt.Settings.Mode)
	rt.mu.Unlock()
	st := PermissionState{AllowAll: allowAll, AllowAllDanger: danger, Mode: mode}
	st.FullySilent = allowAll && (danger || rt.allowDanger)
	switch {
	case !allowAll:
		// 还没开：不提「高危」，那是另一件事，先说清现在要确认
		st.Warning = ""
	case !st.FullySilent:
		st.Warning = "已全部同意常规操作；高危命令（如 rm -rf /）仍会询问。要连它一起放行，请再点「连高危也放行」。"
	}
	return st
}

// isDangerousCall 判断一次调用是否属于「即使全部同意也要拦一下」的高危操作。
func isDangerousCall(tool string, args map[string]any) bool {
	switch tool {
	case "run_command", "bash":
		return IsDestructive(strArg(args, "command"))
	}
	return false
}

func (rt *Runtime) rememberKey(tool string, args map[string]any) string {
	switch tool {
	case "run_command":
		return tool + "::" + firstWord(strArg(args, "command"))
	case "write_file", "edit_file", "multi_edit":
		p := strArg(args, "path")
		if dir := filepath.Dir(p); dir != "" && dir != "." {
			return tool + "::" + dir
		}
		return tool
	}
	return tool
}

// mayAutoOutside 判断一次调用是否属于「Auto 模式可以静默放行的越界操作」。
//
// 吸收 agy 1.5.14（读放行）与 1.5.16（库内或纯新增的写放行）后的口径：
//   - 读类工具 + 目标在工作区外 → 放行（不再逐个确认）
//   - write_file / edit_file / multi_edit + 目标在工作区外：
//     仅在「版本库内」或「纯新增」时放行；覆盖既有行仍然要问
//   - 敏感路径（沙箱黑名单：~/.config、AppData\Roaming、.git-credentials）
//     无论读写都不放行 —— 这是安全边界，不是效率问题
//
// 只判「路径合法性」，不执行任何写操作：真正的写入仍走 ResolvePath 的越界检查，
// 所以这里的放行不会变成越狱。
func mayAutoOutside(rt *Runtime, tool string, args map[string]any) bool {
	if rt == nil || rt.Settings == nil {
		return false
	}
	if tool != "read_file" && tool != "list_dir" && tool != "glob" && tool != "grep" &&
		tool != "write_file" && tool != "edit_file" && tool != "multi_edit" {
		return false
	}
	p := strArg(args, "path")
	if strings.TrimSpace(p) == "" {
		return false
	}
	full, err := rt.resolveOutside(p)
	if err != nil || full == "" {
		return false // 工作区内由原有分支处理；解析失败交给下面照常询问
	}
	if blockedBySandbox(full) {
		return false
	}
	switch tool {
	case "read_file", "list_dir", "glob", "grep":
		return true
	case "write_file":
		// 纯新增：目标不存在，或 append=true
		if boolArg(args, "append", false) {
			return true
		}
		if _, statErr := os.Stat(full); statErr != nil {
			return true
		}
		return inVersionControl(full)
	case "edit_file", "multi_edit":
		return inVersionControl(full)
	}
	return false
}

// resolveOutside 把路径解析成绝对路径，且**只**在它落在工作区（含 extraDirs）之外时返回。
//
// 为什么需要它：ResolvePath 对越界会直接报错，而 Auto 模式要判的恰恰是
// 「越界了、但可以放行」这种情况。这里复用同一套绝对化与 ~ 展开逻辑，
// 避免两套路径解析规则漂移（本项目在 v3.6.1 已经因为「两处路径比较」栽过一次）。
func (rt *Runtime) resolveOutside(p string) (string, error) {
	raw := strings.TrimSpace(p)
	if raw == "" {
		return "", nil
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, _ := os.UserHomeDir()
		raw = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(raw, "~"), string(os.PathSeparator)))
	}
	full := raw
	if !filepath.IsAbs(full) {
		full = filepath.Join(rt.WorkDir, full)
	}
	full = filepath.Clean(full)
	allowed := append([]string{rt.WorkDir}, rt.Settings.ExtraDirs...)
	for _, a := range allowed {
		if a != "" && within(full, a) {
			return "", nil // 工作区内：不是本函数的职责
		}
	}
	return full, nil
}

// inVersionControl 判断路径是否位于某个版本库工作树内。
//
// 只看目录链上有没有 `.git` / `.jj` / `.hg`，不做 IO 密集的 `git rev-parse`：
// 这个判断在每次写文件时都会跑，起子进程会让 Auto 模式慢到没人愿意用。
func inVersionControl(full string) bool {
	dir := filepath.Dir(full)
	for i := 0; i < 64; i++ {
		for _, meta := range []string{".git", ".jj", ".hg"} {
			if st, err := os.Stat(filepath.Join(dir, meta)); err == nil && st.IsDir() {
				return true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	return false
}

func firstWord(s string) string {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// matchRules 匹配形如 "run_command:npm test" / "write_file:*" / "bash:git push*" 的规则。
func (rt *Runtime) matchRules(rules []string, tool string, args map[string]any) (bool, string) {
	if len(rules) == 0 {
		return false, ""
	}
	subject := ""
	if tool == "run_command" {
		subject = strArg(args, "command")
	} else if tool == "write_file" || tool == "edit_file" || tool == "multi_edit" {
		subject = strArg(args, "path")
	}
	for _, raw := range rules {
		r := strings.TrimSpace(raw)
		if r == "" || strings.HasPrefix(r, "#") {
			continue
		}
		name, pat, hasPat := strings.Cut(r, ":")
		name = strings.TrimSpace(name)
		if !strings.EqualFold(name, tool) {
			continue
		}
		if !hasPat || strings.TrimSpace(pat) == "" || strings.TrimSpace(pat) == "*" {
			return true, r
		}
		pat = strings.TrimSpace(pat)
		// 路径规则做前缀匹配，命令规则做子串/通配匹配
		if tool == "write_file" || tool == "edit_file" || tool == "multi_edit" {
			if strings.HasPrefix(filepath.ToSlash(subject), filepath.ToSlash(strings.TrimSuffix(pat, "*"))) {
				return true, r
			}
			continue
		}
		if ok, _ := filepath.Match(strings.ToLower(pat), strings.ToLower(subject)); ok {
			return true, r
		}
		if strings.Contains(strings.ToLower(subject), strings.ToLower(strings.TrimSuffix(pat, "*"))) {
			return true, r
		}
	}
	return false, ""
}

func isReadOnlyTool(tool string) bool {
	switch tool {
	case "read_file", "list_dir", "glob", "grep", "todo_read", "skill_list", "skill_view",
		"task_list", "task_output", "web_fetch", "web_search", "session_list":
		return true
	}
	return false
}

// Guard 在执行前做权限确认；返回 nil 表示可以继续。
func (rt *Runtime) Guard(tool string, args map[string]any, req ApprovalRequest) error {
	decision, reason := rt.Decide(tool, args)
	switch decision {
	case DecisionAllow:
		return nil
	case DecisionDeny:
		return fmt.Errorf("操作被拒绝：%s", reason)
	}
	req.Tool = tool
	if req.Risk == "" {
		req.Risk = "medium"
	}
	if req.RuleHit == "" {
		req.RuleHit = reason
	}
	if rt.Approver == nil {
		return fmt.Errorf("该操作需要确认，但当前没有可用的确认通道（%s）", reason)
	}
	allow, remember, err := rt.Approver.Approve(req)
	if err != nil {
		return err
	}
	if !allow {
		return fmt.Errorf("用户拒绝了该操作")
	}
	if remember {
		rt.Grant(tool, args)
	}
	return nil
}

// ---------- Todo ----------

// Todo 是一条任务清单项。
type Todo struct {
	ID     int    `json:"id"`
	Text   string `json:"text"`
	Status string `json:"status"` // pending | in_progress | done
}

func (rt *Runtime) setTodos(items []Todo) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for i := range items {
		items[i].ID = i + 1
		if items[i].Status == "" {
			items[i].Status = "pending"
		}
	}
	rt.todos = items
}

// Todos 返回当前清单副本。
func (rt *Runtime) Todos() []Todo {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]Todo, len(rt.todos))
	copy(out, rt.todos)
	return out
}

func (rt *Runtime) renderTodos() string {
	items := rt.Todos()
	if len(items) == 0 {
		return "（清单为空）"
	}
	mark := map[string]string{"pending": "[ ]", "in_progress": "[~]", "done": "[x]"}
	var sb strings.Builder
	for _, t := range items {
		m := mark[t.Status]
		if m == "" {
			m = "[ ]"
		}
		fmt.Fprintf(&sb, "%s %d. %s\n", m, t.ID, t.Text)
	}
	return sb.String()
}

// Now2 供调试显示。
func (rt *Runtime) Now2() string { return time.Now().Format("15:04:05") }

// SkillNames 返回已发现的技能名（面板侧栏用）。
func (rt *Runtime) SkillNames() []string {
	if rt.skills == nil {
		return nil
	}
	return rt.skills.Names()
}

// MCPStatus 返回 MCP 服务状态（面板侧栏用）。
func (rt *Runtime) MCPStatus() []map[string]any {
	if rt.mcp == nil {
		return nil
	}
	return rt.mcp.Status()
}

// Tasks 返回后台任务快照（面板侧栏用）。
func (rt *Runtime) Tasks() []map[string]any {
	if rt.bg == nil {
		return nil
	}
	return rt.bg.Snapshot()
}

// WorkDirOf 返回会话工作目录（面板展示）。
func (rt *Runtime) WorkDirOf() string { return rt.WorkDir }

// SettingsSummary 给状态栏用的一行摘要。
func (rt *Runtime) SettingsSummary() string {
	return fmt.Sprintf("模型=%s 模式=%s 目录=%s", rt.Settings.Model, rt.Settings.Mode, rt.WorkDir)
}
