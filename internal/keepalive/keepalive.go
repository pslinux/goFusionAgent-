// Package keepalive 把「会话保持」协议注入到每个新开的终端会话里。
//
// 为什么需要它：
//
//	长任务最常见的失败不是模型不会写代码，而是「上下文一断就重头再来」——
//	终端被关掉、模型被切换、上下文被压缩、换一台机器开工，前面定下的
//	任务编号、版本号、快照、已完成的步骤全部丢失，然后重复劳动 + 重复改文件。
//
// 做法（对用户透明、可一键关闭）：
//  1. 在工作目录下维护 <dir>/.fusion/keepalive/PROMPT.md（协议全文）与
//     STATE.md（唯一状态源，由 Agent 每步覆盖写）；
//  2. 按 Agent 的惯例，把一段「托管区块」写进它本来就会读的指令文件
//     （CLAUDE.md / AGENTS.md / GEMINI.md），用户正文原样保留、可重复刷新；
//  3. 把提示词与路径以 FUSION_KEEPALIVE_* 环境变量注入子进程，
//     内置 Fusion Agent 直接拼进系统提示；
//  4. 关闭开关时移除托管区块，不留残渣。
package keepalive

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PromptVersion 是提示词协议自身的版本（与面板版本分开，便于单独演进）。
const PromptVersion = "1.0.0"

// 文件布局
const (
	// SubDir 是工作目录下的相对路径（与 .fusion/skills 同源，便于用户找到）。
	SubDir = ".fusion/keepalive"
	// PromptName 协议全文。
	PromptName = "PROMPT.md"
	// StateName 唯一状态源（Agent 每步覆盖写）。
	StateName = "STATE.md"
)

// 托管区块标记：写入用户指令文件时用于定位，保证可重复刷新、可干净移除。
const (
	BlockStart = "<!-- FUSION-KEEPALIVE:START -->"
	BlockEnd   = "<!-- FUSION-KEEPALIVE:END -->"
)

// Options 是一次注入的输入。
type Options struct {
	Enabled      bool
	WorkDir      string
	PanelVersion string
	AgentID      string
	AgentName    string
	SessionID    string
	Model        string
	// Files 覆盖要写入的指令文件名（为空则按 Agent 自动选择）
	Files []string
}

// Result 汇总本次注入的真实结果（供横幅、接口与测试断言）。
type Result struct {
	Enabled   bool     `json:"enabled"`
	Dir       string   `json:"dir,omitempty"`
	Prompt    string   `json:"prompt,omitempty"`
	PromptFP  string   `json:"promptFp,omitempty"`
	PromptVer string   `json:"promptVersion"`
	Files     []string `json:"files,omitempty"`
	// Resumed 表示开工前已经存在非空 STATE.md（即「有会话可以立刻拉起来」）。
	Resumed bool   `json:"resumed"`
	StateAt string `json:"statePath,omitempty"`
	Env     []string
}

// Prompt 返回协议全文（含版本与面板版本）。
//
// 写法上刻意压缩：这段文字会同时进入系统提示与环境变量，
// 太长会挤占真正的工作上下文，所以只保留「不写就会出错」的规则。
func Prompt(panelVersion string) string {
	if strings.TrimSpace(panelVersion) == "" {
		panelVersion = "unknown"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "=== 会话保持协议 v%s（融合Agent v%s 自动注入）===\n", PromptVersion, panelVersion)
	sb.WriteString(`目标：长任务在「终端重启 / 模型切换 / 上下文压缩 / 隔天续做」后仍然无损接续；不要重头开始。

【唯一状态源】 工作目录/.fusion/keepalive/STATE.md
- 每完成一个可验证的步骤就「覆盖写」一次（保持 200 行内，不要只追加）；
- 必含 8 项：任务目标 / 已完成 / 进行中 / 下一步 / 关键文件 / 未决问题 / 当前版本 / 内容指纹；
- 感觉上下文快满、或要换模型/换终端前，先更新 STATE.md 再继续。

【编码体系】
TASK-xxx（扁平递增，永不复用）｜DOC-xxx（绑任务）｜SNAP-T{任务}-{序号}（不可变快照，可回任一点分叉）
VER-主.次.修订（大改升主 / 实质增删升次 / 润色升修订）｜FP-6位内容指纹｜REV-nnn 变更流水｜TAG-关键词

【版本与留痕】
- 旧版不覆盖，改名归档；每次变更写一行：
  REV | 时间 | TASK | DOC | 从→到 | FP | 改了什么 | 为什么；
- 里程碑输出一行快照：SNAP-T{任务}-{序号} | VER | FP | 本次产物 | 下一步。

【续接（最重要）】
- 开工前先读 STATE.md（存在就读），先复述「目标 / 已完成 / 下一步 / 待确认」，再动手；
- 已完成步骤一律不重跑，不重写已确认的文件；
- 续接后补一条 REV 或 SNAP，写明「从哪继续、为什么」。

【执行纪律】
- 先读后改，改动最小；工具/命令失败如实说明，不假装成功；
- 长任务先列清单，一步一更新；结论先行，中文回答，代码用 Markdown 代码块。
`)
	return sb.String()
}

// StateTemplate 是 STATE.md 的初始骨架（只读一次就知道该干什么）。
func StateTemplate(panelVersion string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# 会话状态（唯一状态源 · 会话保持协议 v%s）\n\n", PromptVersion)
	sb.WriteString("> 规则：每完成一个可验证步骤就覆盖写本文件；保持 200 行内；不要只追加。\n\n")
	sb.WriteString("## 任务目标\n\n- 待填写\n\n")
	sb.WriteString("## 已完成\n\n- （空）\n\n")
	sb.WriteString("## 进行中\n\n- （空）\n\n")
	sb.WriteString("## 下一步\n\n- 先读项目结构与 README，补全本文件后再开工\n\n")
	sb.WriteString("## 关键文件\n\n- （空）\n\n")
	sb.WriteString("## 未决问题\n\n- （空）\n\n")
	sb.WriteString("## 当前版本\n\n- VER-0.0.0\n\n")
	sb.WriteString("## 内容指纹\n\n- FP-\n\n")
	sb.WriteString("## 快照\n\n- （空）\n\n")
	fmt.Fprintf(&sb, "<!-- 由融合Agent v%s 维护；协议 v%s -->\n", panelVersion, PromptVersion)
	return sb.String()
}

// Block 返回写入指令文件的托管区块。
func Block(panelVersion string) string {
	if strings.TrimSpace(panelVersion) == "" {
		panelVersion = "unknown"
	}
	return strings.Join([]string{
		BlockStart,
		fmt.Sprintf("<!-- 融合Agent 自动维护（v%s · 协议 v%s）：关闭「会话保持」注入后本段会被移除，请勿手改本段 -->", panelVersion, PromptVersion),
		"## 会话保持（必读）",
		"",
		"- 开工前先读 `.fusion/keepalive/STATE.md`，按其中的「下一步」继续，**不要重头开始**；",
		"- 每完成一个可验证步骤就覆盖写该文件（200 行内：目标/已完成/进行中/下一步/关键文件/未决/版本/指纹）；",
		"- 换模型、换终端、上下文将满之前，先更新 STATE.md；",
		"- 完整协议见 `.fusion/keepalive/PROMPT.md`（每次打开终端自动刷新）。",
		BlockEnd,
	}, "\n")
}

// InstructionFiles 按 Agent 的惯例返回它会自动读取的指令文件。
//
// 这不是猜测：各 CLI 的约定已被广泛使用，按此写入才能「不额外配置就生效」。
func InstructionFiles(agentID string, override []string) []string {
	if len(override) > 0 {
		out := make([]string, 0, len(override))
		for _, f := range override {
			f = strings.TrimSpace(f)
			if f != "" {
				out = append(out, f)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	switch strings.ToLower(strings.TrimSpace(agentID)) {
	case "claude-code", "hermes":
		return []string{"CLAUDE.md"}
	case "gemini-cli", "antigravity-key":
		return []string{"GEMINI.md"}
	case "codex", "opencode", "pi", "openclaw", "grok", "minimax-code", "kimi-code", "dsh":
		return []string{"AGENTS.md"}
	default:
		// 内置 Fusion Agent 与未知 Agent：AGENTS.md 是跨工具最通用的约定
		return []string{"AGENTS.md"}
	}
}

// Prepare 执行一次注入；Enabled=false 时改为「清理」，保证开关可逆。
func Prepare(o Options) (Result, error) {
	res := Result{Enabled: o.Enabled, PromptVer: PromptVersion}
	workDir := strings.TrimSpace(o.WorkDir)
	if workDir == "" {
		return res, fmt.Errorf("缺少工作目录")
	}
	if abs, err := filepath.Abs(workDir); err == nil {
		workDir = abs
	}
	res.Dir = workDir

	files := InstructionFiles(o.AgentID, o.Files)
	if !o.Enabled {
		for _, f := range files {
			_ = RemoveBlock(filepath.Join(workDir, f))
		}
		res.Files = files
		return res, nil
	}

	dir := filepath.Join(workDir, filepath.FromSlash(SubDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, fmt.Errorf("创建会话保持目录失败: %w", err)
	}

	prompt := Prompt(o.PanelVersion)
	res.Prompt = prompt
	res.PromptFP = Fingerprint(prompt)
	promptPath := filepath.Join(dir, PromptName)
	if err := os.WriteFile(promptPath, []byte(prompt), 0o644); err != nil {
		return res, fmt.Errorf("写入协议失败: %w", err)
	}

	// STATE.md 只在不存在或为空时建骨架：绝不覆盖 Agent 已写好的进度
	statePath := filepath.Join(dir, StateName)
	if st, err := os.Stat(statePath); err != nil || st.Size() < 32 {
		_ = os.WriteFile(statePath, []byte(StateTemplate(o.PanelVersion)), 0o644)
	} else {
		res.Resumed = true
	}
	res.StateAt = statePath

	touched := make([]string, 0, len(files))
	for _, f := range files {
		p := filepath.Join(workDir, f)
		if err := UpsertBlock(p, Block(o.PanelVersion)); err != nil {
			// 单个指令文件写不进去（只读/被占用）不算整体失败：
			// 协议全文与状态文件仍然可用，环境变量也会注入。
			continue
		}
		touched = append(touched, f)
	}
	res.Files = touched

	res.Env = []string{
		"FUSION_KEEPALIVE=1",
		"FUSION_KEEPALIVE_PROMPT=" + oneLine(prompt),
		"FUSION_KEEPALIVE_FILE=" + promptPath,
		"FUSION_KEEPALIVE_STATE=" + statePath,
		"FUSION_KEEPALIVE_VERSION=" + PromptVersion,
		"FUSION_KEEPALIVE_PANEL=" + o.PanelVersion,
		"FUSION_KEEPALIVE_RESUMED=" + boolEnv(res.Resumed),
	}
	if o.SessionID != "" {
		res.Env = append(res.Env, "FUSION_SESSION_ID="+o.SessionID)
	}
	if o.Model != "" {
		res.Env = append(res.Env, "FUSION_KEEPALIVE_MODEL="+o.Model)
	}
	return res, nil
}

// UpsertBlock 在目标文件末尾插入/刷新托管区块；用户正文一字不动。
//
// 已知边界：只处理「本文件自己的托管区块」。用户把标记删掉了就当作没有，
// 重新追加一份——比猜测用户意图安全。
func UpsertBlock(path, block string) error {
	return upsertBlockIn(path, block, BlockStart, BlockEnd)
}

// upsertBlockIn 按指定标记刷新区块（会话保持与用户规则各用一套标记）。
func upsertBlockIn(path, block, start, end string) error {
	content, err := readFileIfExists(path)
	if err != nil {
		return err
	}
	next := replaceBlockMarked(content, block, start, end)
	if next == content {
		return nil // 幂等：内容一致就不写盘，避免每次开终端都改动 mtime
	}
	return os.WriteFile(path, []byte(next), 0o644)
}

// RemoveBlock 移除会话保持区块（开关关闭时调用）。
func RemoveBlock(path string) error {
	return removeBlockIn(path, BlockStart, BlockEnd)
}

// removeBlockIn 移除指定标记的区块；只剩空文件时删除文件。
func removeBlockIn(path, start, end string) error {
	content, err := readFileIfExists(path)
	if err != nil || content == "" {
		return err
	}
	next := replaceBlockMarked(content, "", start, end)
	if next == content {
		return nil
	}
	if strings.TrimSpace(next) == "" {
		// 文件本来就只是为了托管区块而存在：直接删掉，不留空文件
		return os.Remove(path)
	}
	return os.WriteFile(path, []byte(next), 0o644)
}

// HasBlock 判断文件里是否已有托管区块（便于「已注入」状态展示）。
func HasBlock(path string) bool {
	content, err := readFileIfExists(path)
	if err != nil {
		return false
	}
	return strings.Contains(content, BlockStart)
}

func readFileIfExists(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return string(b), nil
}

// replaceBlock 把 content 中的托管区块替换为 block（block 为空则删除）。
func replaceBlock(content, block string) string {
	return replaceBlockMarked(content, block, BlockStart, BlockEnd)
}

// replaceBlockMarked 按给定标记替换区块。
//
// 单独抽出来的原因：同一个指令文件里可能有两段我们维护的内容
// （会话保持 + 用户提示词规则），各用各的标记，互不干扰。
func replaceBlockMarked(content, block, startMark, endMark string) string {
	start := strings.Index(content, startMark)
	end := strings.Index(content, endMark)
	if start >= 0 && end > start {
		head := strings.TrimRight(content[:start], "\n")
		tail := strings.TrimLeft(content[end+len(endMark):], "\n")
		var sb strings.Builder
		if head != "" {
			sb.WriteString(head)
			sb.WriteString("\n\n")
		}
		if block != "" {
			sb.WriteString(block)
			sb.WriteString("\n")
		}
		if tail != "" {
			sb.WriteString("\n")
			sb.WriteString(tail)
		}
		return sb.String()
	}
	if block == "" {
		return content
	}
	// 没有区块：追加到末尾，且和原有正文之间留一个空行
	base := strings.TrimRight(content, "\n")
	if base == "" {
		return block + "\n"
	}
	return base + "\n\n" + block + "\n"
}

// Fingerprint 返回内容指纹（SHA-256 前 6 位，与文档治理口径一致）。
func Fingerprint(s string) string {
	sum := sha256Sum(s)
	if len(sum) < 6 {
		return "FP-"
	}
	return "FP-" + sum[:6]
}

// EnabledFromEnv 让内置 Agent 判断当前进程是否被面板要求注入。
func EnabledFromEnv() bool {
	return strings.TrimSpace(os.Getenv("FUSION_KEEPALIVE")) == "1"
}

// PromptFromEnv 返回面板注入的提示词；没有注入时回落到默认文本。
func PromptFromEnv() string {
	if p := strings.TrimSpace(os.Getenv("FUSION_KEEPALIVE_PROMPT")); p != "" {
		return p
	}
	return Prompt(strings.TrimSpace(os.Getenv("FUSION_KEEPALIVE_PANEL")))
}

// StateFromEnv 返回状态文件路径（未注入时按当前工作目录推断）。
func StateFromEnv() string {
	if p := strings.TrimSpace(os.Getenv("FUSION_KEEPALIVE_STATE")); p != "" {
		return p
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return filepath.Join(wd, filepath.FromSlash(SubDir), StateName)
}

// Header 生成终端横幅里的一行摘要（用户要看得到「注入了什么」）。
func (r Result) Header() string {
	if !r.Enabled {
		return "会话保持：已关闭（未注入提示词）"
	}
	state := "新建"
	if r.Resumed {
		state = "已有进度，可直接续接"
	}
	files := "无"
	if len(r.Files) > 0 {
		files = strings.Join(r.Files, "、")
	}
	return fmt.Sprintf("会话保持：v%s 已注入 · 状态文件%s（%s）· 指令文件：%s",
		r.PromptVer, state, filepath.ToSlash(filepath.Join(SubDir, StateName)), files)
}

// JSON 便于接口/横幅直接透出。
func (r Result) JSON() string {
	b, _ := json.Marshal(r)
	return string(b)
}

func boolEnv(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// oneLine 把多行提示压成一行：环境变量里换行在不同 shell 下易被截断，
// 真实换行由 PROMPT.md 承担，这里只保证「变量里有一份可读的全文」。
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return s
}
