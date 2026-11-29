// Package agentcore 是「融合Agent」内置 Agent 的内核。
//
// 设计目标：把 Antigravity CLI 1.5.10 的全部能力吸收进面板自带的 Fusion Agent，
// 但**不依赖任何 Google 账号登录 / OAuth / 企业租户**：
//   - 模型一律走「提供方 + 模型」配置（面板网关，或任意自定义 OpenAI/Anthropic/Gemini 兼容上游）
//   - 所有需要账号验证的能力，都换成「API Key / 本地配置」
//
// 能力对照（吸收自 agy 1.5.10）：
//
//	交互      REPL、一次性模式、多行输入、`!` 直跑 shell、`@文件` 引用、历史、状态栏
//	模式      default / accept-edits / auto / plan / yolo（Shift+Tab 语义的 /mode 切换）
//	工具      read/write/edit/multi_edit、list、glob、grep、bash、后台任务、todo、
//	          web_fetch、子代理（并行）、skills、MCP 工具
//	会话      保存/列举/续接（-c/--conversation）、重命名、导出、分支、检查点回退、压缩
//	扩展      skills、自定义斜杠命令、hooks、MCP servers、statusline / title 脚本
//	面板      Remote Control 式网页会话（文本流、工具卡片、权限确认、会话导航、引用）
package agentcore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Mode 是 Agent 的执行模式，对应 agy 的 /mode 与 --mode。
type Mode string

const (
	// ModeDefault 每次写文件/执行命令都要确认（默认）。
	ModeDefault Mode = "default"
	// ModeAcceptEdits 自动放行文件编辑，执行命令仍需确认。
	ModeAcceptEdits Mode = "accept-edits"
	// ModeAuto 自动放行低风险操作（读、编辑、白名单命令），高风险仍需确认。
	ModeAuto Mode = "auto"
	// ModePlan 只读：不允许写文件与执行改动类命令，用于先出方案。
	ModePlan Mode = "plan"
	// ModeYolo 全部放行（等价于 --dangerously-skip-permissions）。
	ModeYolo Mode = "yolo"
)

// ValidMode 归一化用户输入的模式名。
func ValidMode(s string) (Mode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "default", "", "ask":
		return ModeDefault, true
	case "accept-edits", "acceptedits", "accept_edits", "edits", "auto-accept":
		return ModeAcceptEdits, true
	case "auto":
		return ModeAuto, true
	case "plan", "readonly", "read-only":
		return ModePlan, true
	case "yolo", "danger", "dangerously-skip-permissions", "bypass":
		return ModeYolo, true
	}
	return ModeDefault, false
}

// ModeList 返回所有模式及其说明（面板与 /mode 用）。
func ModeList() []map[string]string {
	return []map[string]string{
		{"id": string(ModeDefault), "name": "默认", "desc": "编辑与命令都需确认"},
		{"id": string(ModeAcceptEdits), "name": "接受编辑", "desc": "自动放行文件编辑，命令仍需确认"},
		{"id": string(ModeAuto), "name": "自动", "desc": "低风险操作自动放行，高风险仍需确认"},
		{"id": string(ModePlan), "name": "计划", "desc": "只读：只给方案，不改文件"},
		{"id": string(ModeYolo), "name": "全放行", "desc": "不再确认（等同于 --dangerously-skip-permissions）"},
	}
}

// Provider 是一个模型提供方（自定义模型入口）。
type Provider struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Protocol string            `json:"protocol"` // openai | anthropic | gemini
	BaseURL  string            `json:"baseUrl"`
	APIKey   string            `json:"apiKey"`
	Models   []string          `json:"models"`
	Headers  map[string]string `json:"headers"`
	// AuthStyle: auto | bearer | x-api-key | both
	AuthStyle string `json:"authStyle"`
	// Thinking 该提供方是否支持思考（DeepSeek reasoning / Claude thinking / Gemini thinkingConfig）
	Thinking bool `json:"thinking"`
	// ModelMap 把请求的模型名映射到上游真实模型名（单模型上游常用）
	ModelMap map[string]string `json:"modelMap"`
	// MaxTokens 默认输出上限（0 表示按协议默认）
	MaxTokens int `json:"maxTokens"`
}

// Normalize 补齐提供方默认值。
func (p *Provider) Normalize() {
	if p.Protocol == "" {
		p.Protocol = "openai"
	}
	p.Protocol = strings.ToLower(p.Protocol)
	switch p.Protocol {
	case "openai", "anthropic", "gemini":
	default:
		p.Protocol = "openai"
	}
	if p.Name == "" {
		p.Name = p.ID
	}
	if p.Models == nil {
		p.Models = []string{}
	}
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
}

// ResolveModel 把请求模型名映射为上游模型名。
func (p *Provider) ResolveModel(m string) string {
	if p.ModelMap != nil {
		if v, ok := p.ModelMap[m]; ok && v != "" {
			return v
		}
	}
	for _, x := range p.Models {
		if strings.EqualFold(x, m) {
			return x
		}
	}
	// 单一模型上游：任何模型名都改写成它唯一的模型
	if len(p.Models) == 1 {
		return p.Models[0]
	}
	return m
}

// Hook 是一条钩子命令（对应 agy 的 hooks）。
type Hook struct {
	// Matcher 工具名匹配，支持前缀与 * ；空表示全部
	Matcher string `json:"matcher"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"` // 秒，默认 30
}

// MCPServer 是一个 MCP 服务（stdio）。
type MCPServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	// Disabled 为 true 时不启动
	Disabled bool   `json:"disabled"`
	Type     string `json:"type"` // stdio（默认）| http
	// URL 是 http 类型的服务地址（stdio 时为空）
	URL string `json:"url,omitempty"`
	// Headers 是 http 类型的请求头（如 Authorization）
	Headers map[string]string `json:"headers,omitempty"`
}

// StatusLine 状态栏脚本配置；Command 的 stdout 会显示在 REPL 底部。
type StatusLine struct {
	Command string `json:"command"`
	Title   string `json:"title"`
}

// Settings 是分层合并后的运行时设置。
//
// 合并顺序（后者覆盖前者）：内置默认 → ~/.fusion/settings.json →
// <workdir>/.fusion/settings.json → --settings → 命令行参数。
type Settings struct {
	Model     string     `json:"model"`
	Providers []Provider `json:"providers"`

	Mode Mode `json:"mode"`

	Allow []string `json:"allow"`
	Deny  []string `json:"deny"`
	Ask   []string `json:"ask"`

	Sandbox     bool    `json:"sandbox"`
	MaxTurns    int     `json:"maxTurns"`
	MaxTokens   int     `json:"maxTokens"`
	Temperature float64 `json:"temperature"`
	// ThinkingBudget 思考预算（token）；0 表示不请求思考
	ThinkingBudget int `json:"thinkingBudget"`
	// Effort 推理强度 low|medium|high|xhigh|max（映射到思考预算）
	Effort string `json:"effort"`

	// AutoCompact 上下文超过阈值时自动压缩
	AutoCompact      bool    `json:"autoCompact"`
	CompactThreshold float64 `json:"compactThreshold"` // 0.75
	// CompactAt 显式指定「到多少 token 就压缩」，覆盖 CompactThreshold 的比例口径。
	// 支持 "700000" / "800K" / "0.5M" / "80%"（对齐 agy 1.5.15 的
	// AGY_CLI_AUTO_COMPACT_OVERRIDE）。空字符串表示按比例走。
	//
	// 为什么要留两种口径：小上下文模型（8k）按比例算就够，而 1M 上下文的模型
	// 80% 是 800k，「还剩多少」这种绝对值更直观；两种都要能说清楚。
	CompactAt string `json:"compactAt,omitempty"`

	Hooks      map[string][]Hook    `json:"hooks"`
	MCPServers map[string]MCPServer `json:"mcpServers"`
	StatusLine StatusLine           `json:"statusLine"`

	// ExtraDirs 允许访问的工作目录之外的目录
	ExtraDirs []string `json:"extraDirs"`
	// IncludeHiddenDirs 搜索时是否进入隐藏目录（默认跳过）
	IncludeHiddenDirs bool `json:"includeHiddenDirs"`
	// AllowDestructive 是否允许模型执行危险命令（rm -rf / format 等）；
	// 即使 yolo 模式，也建议保持 false（默认）
	AllowDestructive bool `json:"allowDestructive"`
	// Shell 覆盖默认 shell（空则按平台选择）
	Shell string `json:"shell"`

	// SessionLimit 上下文保留的最近消息条数（压缩后）
	SessionLimit int `json:"sessionLimit"`

	// KeepAliveDisabled 关闭「会话保持提示词注入」（面板开关的镜像）。
	// 面板启动终端时会注入 FUSION_KEEPALIVE，此时以环境变量为准；
	// 该字段只在用户直接跑 `fusionagent agent` 时生效。
	KeepAliveDisabled bool `json:"keepAliveDisabled,omitempty"`

	// PromptRules 用户自定义提示词规则（面板「顶部 → 提示词规则」）。
	// 与 KeepAlive 不同：这里只放用户写的内容，面板负责把它同步进来。
	PromptRules string `json:"promptRules,omitempty"`

	// SearchURL 可选：web_search 调用的搜索接口，{query} 会被替换。
	// 留空时 web_search 会明确告知不可用（不假装成功）。
	SearchURL string `json:"searchUrl"`

	// ShowThinking 在终端里实时流式显示思考过程（对齐 agy 1.5.14 的 /thinking）。
	// 默认 false：思考内容只归档进会话，不刷屏。面板页始终可折叠查看。
	ShowThinking bool `json:"showThinking,omitempty"`

	// PanelError 记录「从面板拉取提供方失败」的原因（不落盘、不回传给前端）。
	// 用于把「未配置提供方」与「面板鉴权失败」区分开，避免用户误判。
	PanelError string `json:"-"`
}

// DefaultSettings 返回安全默认值。
func DefaultSettings() *Settings {
	return &Settings{
		Mode:             ModeDefault,
		MaxTurns:         100,
		MaxTokens:        0,
		Temperature:      0,
		CompactThreshold: 0.75,
		AutoCompact:      true,
		SessionLimit:     40,
		Hooks:            map[string][]Hook{},
		MCPServers:       map[string]MCPServer{},
	}
}

// Clone 深拷贝（面板内多个会话隔离使用）。
func (s *Settings) Clone() *Settings {
	b, _ := json.Marshal(s)
	out := DefaultSettings()
	_ = json.Unmarshal(b, out)
	if out.Hooks == nil {
		out.Hooks = map[string][]Hook{}
	}
	if out.MCPServers == nil {
		out.MCPServers = map[string]MCPServer{}
	}
	return out
}

// ProviderByID 按 ID 找提供方。
func (s *Settings) ProviderByID(id string) (Provider, bool) {
	for _, p := range s.Providers {
		if strings.EqualFold(p.ID, id) {
			return p, true
		}
	}
	return Provider{}, false
}

// SplitModel 解析 "provider/model" 形式；无前缀时返回空 provider。
func SplitModel(model string) (provider, name string) {
	m := strings.TrimSpace(model)
	if i := strings.Index(m, "/"); i > 0 {
		return m[:i], m[i+1:]
	}
	return "", m
}

// ResolveModel 选出提供方与上游模型名。
func (s *Settings) ResolveModel(model string) (Provider, string, bool) {
	m := strings.TrimSpace(model)
	if m == "" {
		m = s.Model
	}
	prefix, name := SplitModel(m)
	if prefix != "" {
		if p, ok := s.ProviderByID(prefix); ok {
			return p, p.ResolveModel(name), true
		}
	}
	// 不带前缀：按模型归属找
	for _, p := range s.Providers {
		for _, x := range p.Models {
			if strings.EqualFold(x, name) {
				return p, p.ResolveModel(name), true
			}
		}
	}
	if len(s.Providers) > 0 {
		return s.Providers[0], s.Providers[0].ResolveModel(name), true
	}
	return Provider{}, name, false
}

// ModelList 返回所有可选模型（provider/model）。
func (s *Settings) ModelList() []string {
	out := []string{}
	for _, p := range s.Providers {
		for _, m := range p.Models {
			if len(s.Providers) > 1 {
				out = append(out, p.ID+"/"+m)
			} else {
				out = append(out, m)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Home 返回 Fusion 的配置根目录（~/.fusion，可用 FUSION_HOME 覆盖）。
func Home() string {
	if h := strings.TrimSpace(os.Getenv("FUSION_HOME")); h != "" {
		return h
	}
	base, err := os.UserHomeDir()
	if err != nil || base == "" {
		return ".fusion"
	}
	return filepath.Join(base, ".fusion")
}

// Now 统一时间格式（RFC3339，本地时区由前端展示）。
func Now() string { return time.Now().Format(time.RFC3339) }

// panelVersion 是面板版本，由 api 包在启动时写入（agentcore 不能反向依赖 api）。
// 用它给「会话保持协议」打上注入者版本，排查时能对上号。
var panelVersion = "dev"

// SetPanelVersion 记录面板版本（由 api 包调用）。
func SetPanelVersion(v string) {
	if strings.TrimSpace(v) != "" {
		panelVersion = strings.TrimSpace(v)
	}
}

// PanelVersion 返回面板版本。
func PanelVersion() string { return panelVersion }
