package keepalive

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 提示词规则（用户自定义）与「会话保持协议」（内置）是两件事：
//   - 会话保持是结构化纪律，只在长会话场景需要，且默认开启；
//   - 用户规则是团队规范/语气/技术栈禁忌，用户自己决定写什么、开不开。
//
// 两者都写进同一个约定文件，但用**不同标记**，这样才能各自独立开关：
// 关掉会话保持不应该顺手删掉用户的规则，反之亦然。
const (
	RulesBlockStart = "<!-- FUSION-RULES:START -->"
	RulesBlockEnd   = "<!-- FUSION-RULES:END -->"
	// RulesName 是规则正文的落盘文件名（与 PROMPT.md 并列，便于用户直接改）
	RulesName = "RULES.md"
)

// RulesOptions 是一次提示词规则注入的输入。
type RulesOptions struct {
	Enabled bool
	WorkDir string
	Text    string
	AgentID string
	// Files 覆盖目标文件名（为空则按 Agent 自动选择，与 KeepAlive 一致）
	Files []string
}

// RulesResult 汇总规则注入结果。
type RulesResult struct {
	Enabled bool     `json:"enabled"`
	Files   []string `json:"files,omitempty"`
	File    string   `json:"file,omitempty"`
	Chars   int      `json:"chars"`
	FP      string   `json:"fp,omitempty"`
}

// RulesBlock 返回写入约定文件的规则区块。
func RulesBlock(text string) string {
	return strings.Join([]string{
		RulesBlockStart,
		"<!-- 融合Agent 自动维护：这段是「顶部 → 提示词规则」里你写的全局规则；改内容请回面板改，关掉会整段移除 -->",
		strings.TrimSpace(text),
		RulesBlockEnd,
	}, "\n")
}

// EnvVars 返回规则相关的环境变量（供外部 CLI 与内置 Agent 共用）。
func (r RulesResult) EnvVars() []string {
	if !r.Enabled {
		return nil
	}
	return []string{"FUSION_RULES=1", "FUSION_RULES_FILE=" + r.File}
}

// PrepareRules 注入或清理用户提示词规则。
//
// 与 Prepare 的差异（有意为之）：
//   - 不创建 STATE.md、不注入会话保持协议——两者互不牵连；
//   - 关闭时只移除规则区块，不影响会话保持区块。
func PrepareRules(o RulesOptions) (RulesResult, error) {
	res := RulesResult{Enabled: o.Enabled}
	workDir := strings.TrimSpace(o.WorkDir)
	if workDir == "" {
		return res, fmt.Errorf("缺少工作目录")
	}
	if abs, err := filepath.Abs(workDir); err == nil {
		workDir = abs
	}
	files := InstructionFiles(o.AgentID, o.Files)
	text := strings.TrimSpace(o.Text)

	if !o.Enabled || text == "" {
		for _, f := range files {
			_ = removeBlockIn(filepath.Join(workDir, f), RulesBlockStart, RulesBlockEnd)
		}
		return res, nil
	}

	dir := filepath.Join(workDir, filepath.FromSlash(SubDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, fmt.Errorf("创建目录失败: %w", err)
	}
	path := filepath.Join(dir, RulesName)
	if err := os.WriteFile(path, []byte(text+"\n"), 0o644); err != nil {
		return res, fmt.Errorf("写入规则失败: %w", err)
	}
	res.File = path
	res.Chars = len([]rune(text))
	res.FP = Fingerprint(text)

	touched := make([]string, 0, len(files))
	block := RulesBlock(text)
	for _, f := range files {
		if err := upsertBlockIn(filepath.Join(workDir, f), block, RulesBlockStart, RulesBlockEnd); err != nil {
			continue // 单文件只读不阻塞整体
		}
		touched = append(touched, f)
	}
	res.Files = touched
	return res, nil
}

// HasRulesBlock 判断文件里是否已有用户规则区块。
func HasRulesBlock(path string) bool {
	content, err := readFileIfExists(path)
	if err != nil {
		return false
	}
	return strings.Contains(content, RulesBlockStart)
}

// RulesHeader 生成一行摘要（横幅/接口回显）。
func (r RulesResult) Header() string {
	if !r.Enabled {
		return "提示词规则：未启用"
	}
	files := "无"
	if len(r.Files) > 0 {
		files = strings.Join(r.Files, "、")
	}
	return fmt.Sprintf("提示词规则：已注入 %d 字（%s）· 指令文件：%s", r.Chars, r.FP, files)
}
