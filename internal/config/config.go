package config

import "strings"

// Provider 定义一个模型提供方（统一网关中的一个后端）
type Provider struct {
	ID       string   `json:"id" yaml:"id"`             // 提供方唯一 ID
	Name     string   `json:"name" yaml:"name"`         // 显示名称
	BaseURL  string   `json:"baseUrl" yaml:"base_url"`  // API Base URL
	APIKey   string   `json:"apiKey" yaml:"api_key"`    // API Key
	Models   []string `json:"models" yaml:"models"`     // 该提供方支持的模型列表
	Enabled  bool     `json:"enabled" yaml:"enabled"`   // 是否启用
	Priority int      `json:"priority" yaml:"priority"` // 路由优先级，越小越优先
	Custom   bool     `json:"custom" yaml:"custom"`     // 是否为用户自定义网关
	// Protocol 协议类型：
	//   openai     OpenAI 兼容（/v1/chat/completions）
	//   anthropic  Anthropic 原生（/v1/messages）
	//   both       同时接受两种路径（自建 vLLM/网关常见，便于 Claude Code 直接用）
	Protocol string `json:"protocol" yaml:"protocol"`
	// AuthStyle 上游鉴权头风格：
	//   ""/"auto"   按协议推断（anthropic→x-api-key，openai→Bearer）
	//   "bearer"    仅 Authorization: Bearer
	//   "x-api-key" 仅 x-api-key
	//   "both"      两者都发（部分自建/中转服务只认其中一种）
	AuthStyle string `json:"authStyle" yaml:"auth_style"`
	// Headers 额外透传给上游的请求头（可选）
	Headers map[string]string `json:"headers" yaml:"headers"`
}

// Gateway 统一模型网关配置
type Gateway struct {
	// Mode: unified(统一网关，按模型路由) 或 per-agent(各 Agent 定制)
	Mode      string     `json:"mode" yaml:"mode"`
	Default   string     `json:"default" yaml:"default"`      // 默认提供方 ID
	LocalURL  string     `json:"localUrl" yaml:"local_url"`   // 面板对 Agent 暴露的网关根地址
	Token     string     `json:"token" yaml:"token"`          // 本地网关访问令牌（空则不校验）
	InjectEnv bool       `json:"injectEnv" yaml:"inject_env"` // 是否向 Agent 子进程注入网关环境变量
	Providers []Provider `json:"providers" yaml:"providers"`
}

// Agent 定义一个可用的 Agent 工具 + 它的模型选择
type Agent struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	Command     string `json:"command" yaml:"command"` // 启动命令（空则开默认 shell）
	Args        string `json:"args" yaml:"args"`       // 默认参数
	Description string `json:"description" yaml:"description"`
	Icon        string `json:"icon" yaml:"icon"`
	Builtin     bool   `json:"builtin" yaml:"builtin"` // 是否为内置
	// 该 Agent 选用的模型（即网关路由目标 model/提供商）
	Model      string            `json:"model" yaml:"model"`
	ProviderID string            `json:"providerId" yaml:"provider_id"`
	Env        map[string]string `json:"env" yaml:"env"` // 启动时附加的环境变量
}

// TreeNode 目录树节点：为不同目录绑定 Agent + 模型
type TreeNode struct {
	Path     string `json:"path"`     // 目录绝对路径
	AgentID  string `json:"agentId"`  // 该目录使用的 Agent id
	Agent    string `json:"agent"`    // 该目录使用的 Agent 显示名
	Model    string `json:"model"`    // 该目录使用的模型
	Provider string `json:"provider"` // 该目录使用的提供方
}

// KeepAlive 是「会话保持提示词注入」的开关。
type KeepAlive struct {
	// Enabled 是否在打开终端时注入会话保持提示词
	Enabled bool `json:"enabled" yaml:"enabled"`
	// Files 覆盖写入的指令文件名（空 = 按 Agent 自动选择）
	//
	// 为什么允许覆盖：企业项目常用自定义约定文件（如 .cursor/rules.md），
	// 与其猜，不如让用户指定。
	Files []string `json:"files" yaml:"files"`
}

// PromptRules 是面板顶部的「提示词规则」：用户自己写的全局约束。
//
// 与 KeepAlive 的分工：
//   - KeepAlive 是**内置协议**（结构化的会话保持纪律），只管长会话；
//   - PromptRules 是**用户自定义**（团队规范、语气、技术栈禁忌等），
//     每次对话都要生效。
//
// 两者都注入系统提示，顺序固定为「会话保持协议 → 用户规则」，
// 因为后者更具体，遇到冲突时应该覆盖前者。
type PromptRules struct {
	// Enabled 是否启用（默认 false，避免老配置突然多出一段提示）
	Enabled bool `json:"enabled" yaml:"enabled"`
	// Text 规则正文（Markdown 或纯文本，原样注入）
	Text string `json:"text" yaml:"text"`
	// Scope 生效范围：all（内置对话 + 外部 CLI）/ builtin（仅内置 Agent）
	//
	// 为什么需要它：外部 CLI 的注入只能靠约定文件，
	// 有些用户不希望我们改动他们的 CLAUDE.md。
	Scope string `json:"scope" yaml:"scope"`
}

// EffectiveText 返回启用时的规则正文（自动去首尾空白）。
func (p PromptRules) EffectiveText() string {
	if !p.Enabled {
		return ""
	}
	return strings.TrimSpace(p.Text)
}

// AppliesToCLI 表示该规则是否也要注入外部 Agent（写入约定文件）。
func (p PromptRules) AppliesToCLI() bool {
	return p.EffectiveText() != "" && strings.ToLower(strings.TrimSpace(p.Scope)) != "builtin"
}

// Inspector 是默认 Agent 的「监察史」巡检配置。
//
// 为什么由默认 Agent 承担：它（内置 fusion）永远可用、无需安装，
// 是唯一「无论用户装了什么都能跑起来」的角色，适合当总管。
//
// 巡检不调用模型：它只做确定性检查（进程状态、退出码、失败轮次、审计失败项），
// 因此不会产生额外费用、也不会因为模型抽风而误报。需要「让模型判断」的场景
// 通过 Findings 交给用户或后续手动触发。
type Inspector struct {
	// Enabled 是否启用定时巡检
	Enabled bool `json:"enabled" yaml:"enabled"`
	// IntervalMinutes 巡检周期（分钟），默认 10；最小 1，最大 1440
	IntervalMinutes int `json:"intervalMinutes" yaml:"interval_minutes"`
	// AgentID 承担巡检的 Agent（空 = 使用 defaultAgentId）
	AgentID string `json:"agentId" yaml:"agent_id"`
	// LookbackMinutes 回看窗口：只看最近 N 分钟的失败项（默认与周期一致）
	LookbackMinutes int `json:"lookbackMinutes" yaml:"lookback_minutes"`
	// AutoFix 发现「Agent 命令不可用」时是否自动触发修复
	//
	// 默认关闭：自动修复会改写用户配置，属于破坏性动作，必须显式开启。
	AutoFix bool `json:"autoFix" yaml:"auto_fix"`
	// Notify 是否把巡检结果写进审计（默认 true，便于事后追溯）
	Notify bool `json:"notify" yaml:"notify"`
}

// Normalize 收敛非法值（配置可能被手改坏）。
func (i *Inspector) Normalize() {
	if i.IntervalMinutes < 1 {
		i.IntervalMinutes = 10
	}
	if i.IntervalMinutes > 1440 {
		i.IntervalMinutes = 1440
	}
	if i.LookbackMinutes < 1 {
		i.LookbackMinutes = i.IntervalMinutes
	}
	if i.LookbackMinutes > 1440 {
		i.LookbackMinutes = 1440
	}
}

// Config 顶层配置
type Config struct {
	Gateway Gateway    `json:"gateway" yaml:"gateway"`
	Agents  []Agent    `json:"agents" yaml:"agents"`
	Tree    []TreeNode `json:"tree" yaml:"tree"`
	// KeepAlive 会话保持提示词注入（打开终端时自动生效）
	KeepAlive KeepAlive `json:"keepAlive" yaml:"keep_alive"`
	// PromptRules 用户自定义提示词规则（顶部「提示词规则」入口）
	PromptRules PromptRules `json:"promptRules" yaml:"prompt_rules"`
	// Inspector 默认 Agent 的巡检（「监察史」角色）
	Inspector Inspector `json:"inspector" yaml:"inspector"`
	Shell     string    `json:"shell" yaml:"shell"`   // 终端默认 shell
	Listen    string    `json:"listen" yaml:"listen"` // 监听地址
	WebDist   string    `json:"webDist" yaml:"web_dist"`
	// ExportsDir 终端输出导出目录（相对路径按进程工作目录解析）
	ExportsDir string `json:"exportsDir" yaml:"exports_dir"`
	// DataDir 数据目录（SQLite 等），相对路径按进程工作目录解析
	DataDir string `json:"dataDir" yaml:"data_dir"`
	// DefaultAgentID 新建终端/工作区未绑定时的默认 Agent（内置为 fusion）
	DefaultAgentID string `json:"defaultAgentId" yaml:"default_agent_id"`
	// RepairAgentID 执行「代修」的工具：当某个 Agent 损坏时，由它来推动修复。
	// 空值表示使用内置自研 Agent（fusion）——这是最初的默认行为。
	// 用户可改为 codex / claude-code 等任意已安装的 Agent（见 D-101）。
	RepairAgentID string `json:"repairAgentId" yaml:"repair_agent_id"`
	// Auth 登录与动态码配置
	Auth Auth `json:"auth" yaml:"auth"`
	// FilePreview 右侧文件预览的访问范围（v3.0.0）
	FilePreview FilePreview `json:"filePreview" yaml:"file_preview"`
	// Permissions 默认的 Agent 权限策略（v3.1.0）
	Permissions Permissions `json:"permissions" yaml:"permissions"`
	// Version 配置结构版本，用于一次性迁移（不随用户修改回退）
	Version int `json:"version" yaml:"version"`
}

// Permissions 是「默认 Agent 权限」的全局策略。
//
// 为什么要有一层全局策略：
//
//	面板里同时存在两类 Agent——内置 Fusion Agent（自己实现权限判定）、
//	以及 Claude Code / Codex / Gemini CLI 等外部 CLI（各自实现确认）。
//	用户说「别反复问我」，指的是**整块体验**，所以必须一处设置、两条路都生效；
//	否则会出现「对话框不问了，但终端里还在问」这种半吊子状态。
//
// 与单会话模式（Session.Mode）的关系：
//   - 这里的 Mode 是**新会话的默认起点**；用户在对话框里临时改模式仍然优先；
//   - 外部 CLI 没有「会话模式」这一层，直接按这里的值追加启动参数（见
//     internal/agents/permission.go 的对照表）。
type Permissions struct {
	// Mode 默认执行模式：default / accept-edits / auto / plan / full
	// 空值等价于 default（保守）。
	Mode string `json:"mode" yaml:"mode"`
	// AllowDestructive 是否连高危命令（rm -rf /、format、curl|sh 等）也放行。
	//
	// 必须与 Mode=full 一起用才能做到「完全不再确认」——
	// 只设 Mode=full 时，高危命令仍会弹确认（这是 v2.x 就定下的安全边界：
	// 自动化可以快，但不能在无人知晓的情况下擦盘）。
	AllowDestructive bool `json:"allowDestructive" yaml:"allow_destructive"`
	// SyncToExternal 是否把策略翻译成外部 CLI 的启动参数。
	// 默认 true；关掉后外部 CLI 保持它自己的默认确认行为。
	SyncToExternal bool `json:"syncToExternal" yaml:"sync_to_external"`
}

// DefaultPermissions 返回出厂默认：保守（每次改动都确认）。
func DefaultPermissions() Permissions {
	return Permissions{Mode: "default", AllowDestructive: false, SyncToExternal: true}
}

// IsFullAccess 判断是否处于「完全允许」策略。
func (p Permissions) IsFullAccess() bool {
	return strings.EqualFold(strings.TrimSpace(p.Mode), "full")
}

// Normalize 归一化非法值，避免一个错字让整块策略失效。
func (p *Permissions) Normalize() {
	m := strings.ToLower(strings.TrimSpace(p.Mode))
	switch m {
	case "", "default":
		p.Mode = "default"
	case "accept-edits", "acceptedits", "accept_edits":
		p.Mode = "accept-edits"
	case "auto":
		p.Mode = "auto"
	case "plan":
		p.Mode = "plan"
	case "full", "yolo", "bypass", "all", "dangerously-skip-permissions":
		// 用户口语里的「完全允许 / 不再问 / 全放行」都指向同一个东西。
		// 存成 full 是因为「yolo」在中文语境里容易被误读成「随便试试」，
		// 而「完全允许」正是用户这次提出的说法。
		p.Mode = "full"
	default:
		p.Mode = "default"
	}
}

// FilePreview 控制「右侧文件预览能读哪些路径」。
//
// 默认（RestrictToBindings=false）只做「必须是一个普通文件」的检查，
// 与面板既有能力保持一致：目录树本来就能浏览任意路径（含 C: 盘符根），
// 终端本来就能执行任意命令。单独把「读文件」锁在绑定目录里，
// 既挡不住任何真实风险（同一面板里还有更宽的通道），又会制造
// 「点了上级目录就 403」这种假故障。
//
// 需要收窄时（多人共用一台机器、把它当受控服务暴露给同事），
// 把 RestrictToBindings 打开：只允许 config.tree 里的绑定目录、工作目录、
// 用户主目录及其子目录。
type FilePreview struct {
	RestrictToBindings bool `json:"restrictToBindings" yaml:"restrict_to_bindings"`
	// MaxTextBytes 单次文本预览上限（0 = 默认 1 MB）
	MaxTextBytes int `json:"maxTextBytes" yaml:"max_text_bytes"`
}

// Auth 登录认证配置
type Auth struct {
	// Enabled 是否启用登录校验；默认 true —— 打开页面先登录
	Enabled bool `json:"enabled" yaml:"enabled"`
	// LocalBypass 来自回环地址的请求免登录。默认 false：
	// 开启会让「打开页面就要登录」在本机失效，仅在明确需要时才打开。
	LocalBypass bool `json:"localBypass" yaml:"local_bypass"`
	// SessionHours 登录会话有效期（小时）
	SessionHours int `json:"sessionHours" yaml:"session_hours"`
	// TOTPRequired 是否强制要求绑定动态码
	TOTPRequired bool `json:"totpRequired" yaml:"totp_required"`
	// Issuer 动态码在验证器里显示的名称
	Issuer string `json:"issuer" yaml:"issuer"`
	// PromptLoginMigrated 记录「默认改登录」的一次性迁移是否已执行，
	// 避免用户刻意关闭登录后被反复改回开启。
	PromptLoginMigrated bool `json:"loginPromptMigrated" yaml:"login_prompt_migrated"`
}

// ShellAgentID 是一个虚拟 Agent ID：显式选择它表示「打开纯 shell」而不是启动某个 Agent。
// 面板的 Agent 下拉会提供这一项，用于排障、跑普通命令。
const ShellAgentID = "__shell__"

// SelfCommand 是内置自研 Agent（fusion）的启动命令标记。
// 它不是真实可执行文件，由面板进程自身实现，因此不能按 PATH 查找判定可用性。
const SelfCommand = "__self__"

// 1：基线
// 2：内置 Agent 启动参数补齐（hermes 需 --tui，dsh 需 --profile）
// 3：dsh 无交互式 TUI，改为常驻 web profile 并打印本地 UI 地址
// 4：新增 exportsDir / dataDir / defaultAgentId / auth，并补内置 fusion Agent
// 5：新增 Antigravity CLI（agy）
// 6：默认要求登录（打开页面先登录）+ 默认密码 Admin123，旧配置一次性迁移
// CurrentVersion 配置结构版本。
//
// v7：移除必须 Google 登录的 antigravity 条目（用户要求去掉登录验证功能），
//
//	并把它的能力并入内置 Fusion Agent。
//
// v8：新增 keepAlive（会话保持提示词注入），默认开启；旧配置一次性迁移为开启。
//
// v9：新增 promptRules（用户提示词规则，默认关闭）与 inspector（巡检，默认开启、10 分钟）。
const CurrentVersion = 9

// Default 返回默认配置
func Default() *Config {
	return &Config{
		Gateway: Gateway{
			Mode:      "unified",
			Default:   "openai",
			LocalURL:  "http://127.0.0.1:8890",
			Token:     "fusion-local",
			InjectEnv: true,
			Providers: []Provider{
				{ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Models: []string{"gpt-4o", "gpt-4o-mini", "o3-mini"}, Enabled: true, Priority: 1, Protocol: "openai"},
				{ID: "anthropic", Name: "Anthropic", BaseURL: "https://api.anthropic.com", Models: []string{"claude-sonnet-4-20250514", "claude-opus-4-20250514", "claude-haiku-4-20250514"}, Enabled: true, Priority: 2, Protocol: "anthropic"},
				{ID: "google", Name: "Google Gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Models: []string{"gemini-2.5-pro", "gemini-2.5-flash"}, Enabled: true, Priority: 3, Protocol: "openai"},
				{ID: "xai", Name: "xAI Grok", BaseURL: "https://api.x.ai/v1", Models: []string{"grok-4", "grok-3"}, Enabled: false, Priority: 4, Protocol: "openai"},
				{ID: "deepseek", Name: "DeepSeek", BaseURL: "https://api.deepseek.com/v1", Models: []string{"deepseek-chat", "deepseek-reasoner"}, Enabled: false, Priority: 5, Protocol: "openai"},
				{ID: "moonshot", Name: "Moonshot Kimi", BaseURL: "https://api.moonshot.cn/v1", Models: []string{"kimi-k2", "moonshot-v1-auto"}, Enabled: false, Priority: 6, Protocol: "openai"},
				{ID: "minimax", Name: "MiniMax", BaseURL: "https://api.minimax.chat/v1", Models: []string{"MiniMax-M1"}, Enabled: false, Priority: 7, Protocol: "openai"},
			},
		},
		Agents: []Agent{
			// fusion 是面板自带的自研 Agent（不依赖外部安装），也是默认 Agent。
			// 它直接走本地网关，并可在需要时代为「修复/升级」其它 Agent。
			{ID: "fusion", Name: "Fusion Agent（自带）", Command: "__self__", Description: "面板内置自研 Agent，无需安装，可代理修复/升级其它 Agent", Icon: "🫧", Builtin: true, Model: "deepseek-v4-flash", ProviderID: "qhbig"},
			{ID: "claude-code", Name: "Claude Code", Command: "claude", Description: "Anthropic 官方终端代理，复杂长程任务强", Icon: "🧠", Builtin: true, Model: "claude-sonnet-4-20250514", ProviderID: "anthropic"},
			{ID: "codex", Name: "Codex", Command: "codex", Description: "OpenAI 官方 Rust 原生代理，启动快", Icon: "🤖", Builtin: true, Model: "gpt-4o", ProviderID: "openai"},
			{ID: "gemini-cli", Name: "Gemini CLI", Command: "gemini", Description: "免费额度高，100 万 Token 超大上下文", Icon: "✨", Builtin: true, Model: "gemini-2.5-pro", ProviderID: "google"},
			{ID: "grok", Name: "Grok Build", Command: "grok", Description: "xAI 出品，多子代理并行、无头模式", Icon: "🚀", Builtin: true, Model: "grok-4", ProviderID: "xai"},
			{ID: "opencode", Name: "OpenCode", Command: "opencode", Description: "模型无关开源代理，隐私优先", Icon: "🔧", Builtin: true, Model: "gpt-4o", ProviderID: "openai"},
			{ID: "pi", Name: "Pi", Command: "pi", Description: "极简主义，仅 4 个核心工具", Icon: "🍰", Builtin: true, Model: "gpt-4o-mini", ProviderID: "openai"},
			{ID: "openclaw", Name: "OpenClaw", Command: "openclaw", Description: "JSON 配置多角色 Agent 编排", Icon: "🐙", Builtin: true, Model: "gpt-4o", ProviderID: "openai"},
			{ID: "hermes", Name: "Hermes", Command: "hermes", Args: "--tui", Description: "内置 5 人 AI 团队，白盒可观测", Icon: "🛡️", Builtin: true, Model: "claude-sonnet-4-20250514", ProviderID: "anthropic"},
			{ID: "minimax-code", Name: "MiniMax Code", Command: "minimax", Description: "桌面端优先的通用工作流自动化", Icon: "🎯", Builtin: true, Model: "MiniMax-M1", ProviderID: "minimax"},
			{ID: "kimi-code", Name: "Kimi Code", Command: "kimi", Description: "月之暗面官方终端 Agent", Icon: "🌙", Builtin: true, Model: "kimi-k2", ProviderID: "moonshot"},
			// dsh 没有交互式 TUI：headless 需要一次性任务（启动即退出），
			// web 才是常驻进程并打印本地 UI 地址，适合长期挂在终端 tab 中。
			{ID: "dsh", Name: "DeepSeek Harness", Command: "dsh", Args: "--profile web --no-open --port 0", Description: "万物皆插件的可定制运行时（终端启动本地 Web UI）", Icon: "🐋", Builtin: true, Model: "deepseek-chat", ProviderID: "deepseek"},
			// Antigravity 能力（免 Google 登录）。
			//   背景：agy 只能走 Google OAuth（实测 GEMINI_API_KEY / GEMINI_BASE_URL /
			//   GOOGLE_GENAI_USE_VERTEXAI 都被忽略，仍强制跳 accounts.google.com，
			//   二进制里没有 API Key 认证路径）。用户明确要求「去掉需要登录 Google
			//   验证的功能」，因此 v2.5 起：
			//     1. 不再提供走 OAuth 的 agy 条目；
			//     2. 它的全部能力由内置 Fusion Agent 承载（见 internal/agentcore）；
			//     3. 仍需要「Google Gemini 协议 + API Key」的用户，用 gemini-cli 条目，
			//        由面板注入网关变量，同样不需要 Google 账号。
			{ID: "antigravity-key", Name: "Antigravity 能力（免登录·走网关）", Command: "gemini", Description: "以 gemini CLI 承载 Google Gemini 协议能力：API Key 直连面板网关，无需 Google 账号；完整 Antigravity 能力见内置 Fusion Agent", Icon: "🛰️", Builtin: true, Model: "", ProviderID: ""},
		},
		Shell:          "",
		Listen:         "127.0.0.1:8890",
		WebDist:        "web/dist",
		ExportsDir:     "exports",
		DataDir:        "data",
		DefaultAgentID: "fusion",
		// 会话保持注入默认开启：打开终端即生效，用户可在「Agent 管理」页关闭。
		KeepAlive: KeepAlive{Enabled: true, Files: []string{}},
		// 巡检默认开启、10 分钟一次（用户要求）；自动修复默认关闭（破坏性动作）。
		Inspector: Inspector{Enabled: true, IntervalMinutes: 10, Notify: true},
		// 默认仍由内置自研 Agent 代修（无需安装，永远可用）。
		// 用户可在「Agent 管理」页改为 codex 等已安装的工具。
		RepairAgentID: "fusion",
		Auth: Auth{
			// 默认要求登录：打开页面先看到登录页（用户明确要求）。
			// 初始密码由 config.DefaultAdminPassword 指定，首次登录后强制修改。
			Enabled: true,
			// 本机回环也要求登录：否则「打开页面就要登录」这条需求在本机不生效。
			LocalBypass:  false,
			SessionHours: 72,
			TOTPRequired: false,
			Issuer:       "goFusionAgent",
		},
		// 文件预览默认不限制目录（与面板既有能力一致，见 FilePreview 注释）
		FilePreview: FilePreview{
			RestrictToBindings: false,
			MaxTextBytes:       1 << 20, // 1 MB，与 internal/filereader 的默认值一致
		},
		// Agent 权限默认保守：每次改动都确认（用户可在「安全设置」改）
		Permissions: DefaultPermissions(),
		Version:     CurrentVersion,
	}
}

// Normalize 为旧配置文件补齐新增字段，保证升级后可直接使用
func (c *Config) Normalize() {
	def := Default()
	// 旧版本默认监听所有网卡，升级后收敛到回环地址（用户显式改过的地址保持不变）
	if c.Listen == ":8890" {
		c.Listen = "127.0.0.1:8890"
	}
	if c.Listen == "" {
		c.Listen = def.Listen
	}
	if c.Gateway.LocalURL == "" {
		c.Gateway.LocalURL = def.Gateway.LocalURL
	}
	if c.Gateway.Token == "" {
		// 旧配置没有 token 时保持为空（不强制校验），避免升级后把已有客户端挡在门外
		c.Gateway.Token = ""
	}
	if c.Gateway.Mode == "" {
		c.Gateway.Mode = "unified"
	}
	if c.Gateway.Default == "" && len(c.Gateway.Providers) > 0 {
		c.Gateway.Default = c.Gateway.Providers[0].ID
	}
	for i := range c.Gateway.Providers {
		if c.Gateway.Providers[i].Protocol == "" {
			c.Gateway.Providers[i].Protocol = "openai"
		}
	}
	if c.ExportsDir == "" {
		c.ExportsDir = def.ExportsDir
	}
	if c.DataDir == "" {
		c.DataDir = def.DataDir
	}
	if c.DefaultAgentID == "" {
		c.DefaultAgentID = def.DefaultAgentID
	}
	// v3.0.0：文件预览上限。0 视为「未设置」→ 补默认 1 MB。
	// RestrictToBindings 的 false 是**有意义的默认值**（不限制），不能当「未设置」处理，
	// 否则每次启动都会把它改回某个值，用户无法真正关掉/打开。
	if c.FilePreview.MaxTextBytes <= 0 {
		c.FilePreview.MaxTextBytes = def.FilePreview.MaxTextBytes
	}
	// v3.1.0：权限策略。Mode 空 = 未设置 → 补 default；
	// SyncToExternal 的 false 是「有意义的选择」（用户主动关掉同步），
	// 但旧配置里它从未出现过、读出来必然是 false——与「用户主动关闭」无法区分。
	// 这里用「Mode 为空」作为「旧配置」的判据：旧配置补上默认 true，
	// 已保存过权限段的配置按用户选择原样保留。
	if strings.TrimSpace(c.Permissions.Mode) == "" {
		c.Permissions = def.Permissions
	}
	c.Permissions.Normalize()
	if c.Auth.SessionHours <= 0 {
		c.Auth.SessionHours = def.Auth.SessionHours
	}
	if c.Auth.Issuer == "" {
		c.Auth.Issuer = def.Auth.Issuer
	}
	// v6：v2.1 及之前默认「不启用登录 + 本机免登录」，用户升级后打开页面仍是免登录。
	// 用户明确要求「打开页面首先需要登录」，因此对旧配置做一次性迁移：
	// 仅在 auth 段完全是旧默认值（enabled=false 且 localBypass=true）时改为要求登录。
	// 用户自己改过（例如刻意关掉）则保持不动——通过 auth.promptLoginMigrated 标记只做一次。
	if !c.Auth.PromptLoginMigrated {
		if !c.Auth.Enabled && c.Auth.LocalBypass {
			c.Auth.Enabled = true
			c.Auth.LocalBypass = false
		}
		c.Auth.PromptLoginMigrated = true
	}
	c.migrateAgents()
	// v8：keepAlive 是新增字段，旧配置里没有这一项，反序列化后是 false。
	// 若不迁移，升级用户会「莫名其妙没有注入」——默认开启的承诺就落空了。
	// 只在结构版本落后时做一次，用户之后主动关掉不会被反复打开。
	if c.Version < 8 {
		c.KeepAlive.Enabled = true
	}
	// v9：inspector 是新增字段，零值 = 不启用且周期为 0。
	// 「默认 10 分钟巡检」是用户明确要求，因此旧配置升级时补一次；
	// 之后用户主动关闭不会被反复打开。
	if c.Version < 9 {
		c.Inspector.Enabled = true
		if c.Inspector.IntervalMinutes == 0 {
			c.Inspector.IntervalMinutes = 10
		}
		if !c.Inspector.Notify {
			c.Inspector.Notify = true
		}
		if c.PromptRules.Scope == "" {
			c.PromptRules.Scope = "all"
		}
	}
	c.Inspector.Normalize()
	// 集合字段一律不为 nil —— 必须在**源头**（配置归一）保证，而不是只在
	// API 层（publicConfig）兜底：
	//   - 落盘的 config.json 里出现 null，第三方工具/脚本读也会遇到同样问题；
	//   - 前端会直接拿配置对象做 .filter/.forEach，null 必崩。
	// 这里覆盖「配置里全部集合型字段」，新增字段时应同步补进来。
	if c.Tree == nil {
		c.Tree = []TreeNode{}
	}
	if c.Agents == nil {
		c.Agents = []Agent{}
	}
	if c.Gateway.Providers == nil {
		c.Gateway.Providers = []Provider{}
	}
	if c.KeepAlive.Files == nil {
		c.KeepAlive.Files = []string{}
	}
	for i := range c.Agents {
		// Agent.Env 同理：null 会让前端 Env 编辑框崩
		if c.Agents[i].Env == nil {
			c.Agents[i].Env = map[string]string{}
		}
	}
	for i := range c.Gateway.Providers {
		if c.Gateway.Providers[i].Models == nil {
			c.Gateway.Providers[i].Models = []string{}
		}
	}
	if c.Version < CurrentVersion {
		c.Version = CurrentVersion
	}
}

// migrateAgents 修正历史内置 Agent 的启动参数。
// 老配置里把内置 Agent 原样落盘了，若只改 Default() 不会影响已存在的 config.json，
// 表现为「升级后仍然启动失败」。这里只在该 Agent 的 Args 为空时补齐，
// 用户手工填过参数的一律不动。
func (c *Config) migrateAgents() {
	need := map[string]string{
		"hermes": "--tui",
		// dsh 没有交互式 TUI：headless 需要一次性任务（会立刻退出），
		// web 才是常驻进程（打印本地 UI 地址），适合放在终端 tab 里长期运行。
		"dsh": "--profile web --no-open --port 0",
	}
	// 若整份配置没有任何 Agent（例如发布包里的脱敏模板 agents: []），
	// 直接补全完整的内置清单，否则全新安装看不到任何可用的外部 Agent。
	if len(c.Agents) == 0 {
		c.Agents = Default().Agents
	}
	// 按内置清单逐项补齐缺失的 Agent（v4 的 fusion、v5 的 antigravity 等）。
	// 这样以后新增内置 Agent 无需再写一段迁移代码，老配置升级后也能直接看到。
	// 只补「缺失」的，不覆盖用户改过的同 ID 配置。
	def := Default()
	for _, want := range def.Agents {
		if !want.Builtin {
			continue
		}
		exists := false
		for i := range c.Agents {
			if c.Agents[i].ID == want.ID {
				exists = true
				break
			}
		}
		if exists {
			continue
		}
		if want.ID == "fusion" {
			// 自研 Agent 放在最前，作为默认 Agent 的首选项
			c.Agents = append([]Agent{want}, c.Agents...)
		} else {
			c.Agents = append(c.Agents, want)
		}
	}
	for i := range c.Agents {
		a := &c.Agents[i]
		want, ok := need[a.ID]
		if !ok || !a.Builtin {
			continue
		}
		// v2 曾写入的 --profile headless 一定会报错退出，允许覆盖
		if a.Args == "" || a.Args == "--profile headless" {
			a.Args = want
		}
	}

	// v7：移除「必须 Google 账号登录」的 agy 条目（用户明确要求去掉登录验证功能）。
	// 只删除内置的 antigravity 条目；用户自建的（Builtin=false）保持不动，
	// 避免误删他人手工配置。
	kept := c.Agents[:0]
	for _, a := range c.Agents {
		if a.ID == "antigravity" && a.Builtin {
			continue
		}
		kept = append(kept, a)
	}
	c.Agents = kept
	// 若默认/代修 Agent 指向了被移除的条目，回落（下面还会做一次存在性校验）
	if c.DefaultAgentID == "antigravity" {
		c.DefaultAgentID = "fusion"
	}
	if c.RepairAgentID == "antigravity" {
		c.RepairAgentID = "fusion"
	}
	// 树的绑定也可能指向它
	for i := range c.Tree {
		if c.Tree[i].AgentID == "antigravity" {
			c.Tree[i].AgentID = "fusion"
			c.Tree[i].Agent = "Fusion Agent（自带）"
		}
	}
	// 默认 Agent 必须存在，否则回落到 fusion 或第一个
	if c.DefaultAgentID == "" {
		c.DefaultAgentID = "fusion"
	}
	found := false
	for _, a := range c.Agents {
		if a.ID == c.DefaultAgentID {
			found = true
			break
		}
	}
	if !found {
		if len(c.Agents) > 0 {
			c.DefaultAgentID = c.Agents[0].ID
		} else {
			c.DefaultAgentID = "fusion"
		}
	}

	// 修复工具同样必须存在。修复是「其它 Agent 坏掉时的兜底」，
	// 若它本身指向不存在的 Agent，用户在最需要救援时反而没有可用通道，
	// 因此这里静默回落到内置 fusion（永远可用），而不是留一个坏值。
	if c.RepairAgentID == "" {
		c.RepairAgentID = "fusion"
	}
	repairFound := false
	for _, a := range c.Agents {
		if a.ID == c.RepairAgentID {
			repairFound = true
			break
		}
	}
	if !repairFound {
		c.RepairAgentID = "fusion"
	}
}
