package terminal

import (
	"regexp"
	"strings"
)

// 预览用的输出清洗：把终端字节流变成「人读 / 可导出」的文本。
//
// 为什么不在前端做：前端拿到的是 xterm 的渲染结果（DOM + 光标控制），
// 把 DOM 拼回文本会丢格式且极不稳定。后端持有原始字节，是最可靠的来源。
//
// 清洗规则（保守，宁可留多不可删错）：
//  1. 去掉 CSI / OSC 等 ANSI 转义序列；
//  2. 回车覆盖：终端里 `\r` 表示回到行首覆盖，直接删掉会丢失「进度条刷屏」的最终态，
//     所以按行做「取最后一版」处理；
//  3. 去掉退格造成的残留控制字符；
//
// 线性清洗用的 ANSI 正则（回放失败时的兜底路径）。
//
// 注意私有前缀：真实的 TUI 会发 `\x1b[>4;1m`（修改键修饰）、`\x1b[>0q`
// （DECSCA）——参数里带 `>` `?` `<` `=`。旧正则 `[0-9;?]*` 漏了 `>`，
// 于是会残留 `>0q>4;1m` 这类可见垃圾（实测抓到）。
var ansiSeqRe = regexp.MustCompile(
	`\x1b\[[0-9;?<>=!]*[a-zA-Z@\x60{|}~]` + // CSI（含私有前缀与各类终结符）
		`|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)` + // OSC
		`|\x1b[()*+][A-Za-z0-9]` + // 字符集选择
		`|\x1b[=>NOMDE78\\]`) // 单字符转义

// CleanOutput 把原始终端字节流清洗成可读文本。
//
// 核心策略：**先做屏幕回放，再做简单清洗**。
//   - 含光标移动/擦除等「屏幕操作」的流（TUI）必须回放，
//     否则线性清洗会把 TUI 的多次重绘拼成一行乱码（真实踩过）；
//   - 纯线性输出（普通 CLI 打印）也走回放，结果与文本一致，
//     因为回放本质就是「模拟终端最终显示」，两种输出都适用。
//
// 回放后仍可能残留少量控制字符（未覆盖的私有序列），再用 stripLoneEscapes 兜底。
func CleanOutput(raw string) string {
	return CleanOutputSize(raw, 0, 0)
}

// CleanOutputSize 按终端的真实 cols/rows 回放，得到「与终端里看到的一致」的内容。
//
// 为什么必须传尺寸：TUI（OpenCode/Claude Code）会在更宽的尺寸下先画一帧、
// 再用 `?1049h` 切屏重绘。只有按真实尺寸做硬换行 + 滚动，
// 早期宽帧才会被自然冲走，最终只剩当前这一屏。实测尺寸取自会话 Info()。
func CleanOutputSize(raw string, cols, rows int) string {
	if raw == "" {
		return ""
	}
	// 1) 屏幕回放：得到「终端最终显示的内容」
	played := PlayVTSize(raw, cols, rows)
	// 2) 兜底：去掉回放器未消费的裸 ESC 与控制字符
	played = stripLoneEscapes(played)
	if strings.TrimSpace(played) != "" {
		return played
	}
	// 3) 极端兜底：回放结果为空（例如整屏被擦除）时，
	//    退回线性清洗，至少让用户看到「有输出过」的痕迹。
	return cleanLinear(raw)
}

// cleanLinear 是上一版的线性清洗（保留给回放失败时兜底）。
func cleanLinear(raw string) string {
	s := ansiSeqRe.ReplaceAllString(raw, "")
	s = stripLoneEscapes(s)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = applyCarriageReturns(line)
		line = applyBackspaces(line)
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			blank++
			if blank > 2 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// applyCarriageReturns 处理 `\r` 覆盖：终端里后写的片段覆盖行首内容。
//
// 简化模型（够用且可预测）：以 `\r` 分段，每段从行首开始覆盖，
// 最终结果是「最后一段 + 前一段超出部分的残留」的叠加。
// 这样进度条 `10%\r50%\r100%` 会得到 `100%` 而不是三行。
func applyCarriageReturns(line string) string {
	if !strings.Contains(line, "\r") {
		return line
	}
	parts := strings.Split(line, "\r")
	cur := make([]rune, 0, 64)
	for _, p := range parts {
		rs := []rune(p)
		for i, r := range rs {
			if i < len(cur) {
				cur[i] = r
			} else {
				cur = append(cur, r)
			}
		}
	}
	return string(cur)
}

// applyBackspaces 处理退格：删除前一个字符。
func applyBackspaces(line string) string {
	if !strings.ContainsRune(line, '\b') {
		return line
	}
	cur := make([]rune, 0, len(line))
	for _, r := range line {
		if r == '\b' {
			if len(cur) > 0 {
				cur = cur[:len(cur)-1]
			}
			continue
		}
		cur = append(cur, r)
	}
	return string(cur)
}

// stripLoneEscapes 去掉没被完整匹配到的 ESC（含紧随其后的单字节），
// 避免清洗后仍有不可见控制字符进入导出文件。
func stripLoneEscapes(s string) string {
	if !strings.ContainsRune(s, 0x1b) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	skip := false
	for _, r := range s {
		if skip {
			skip = false
			continue
		}
		if r == 0x1b {
			skip = true
			continue
		}
		if r < 0x20 && r != '\n' && r != '\t' {
			continue // 其余控制字符直接丢弃
		}
		b.WriteRune(r)
	}
	return b.String()
}

// RenderText 生成 txt 预览/导出内容（含一行元数据头）。
func (t TermView) RenderText() string {
	var b strings.Builder
	b.WriteString("== " + t.Title + " ==\n")
	if t.Agent != "" {
		b.WriteString("Agent: " + t.Agent)
		if t.Model != "" {
			b.WriteString(" | 模型: " + t.Model)
		}
		b.WriteString("\n")
	}
	if t.Dir != "" {
		b.WriteString("目录: " + t.Dir + "\n")
	}
	b.WriteString("状态: " + t.Status + "\n")
	b.WriteString(strings.Repeat("-", 60) + "\n")
	b.WriteString(t.Content)
	b.WriteString("\n")
	return b.String()
}

// RenderMarkdown 生成 md 预览/导出内容（代码块 + 元数据表）。
func (t TermView) RenderMarkdown() string {
	var b strings.Builder
	b.WriteString("# " + orDash(t.Title) + "\n\n")
	b.WriteString("| 项 | 值 |\n|---|---|\n")
	b.WriteString("| Agent | " + orDash(t.Agent) + " |\n")
	b.WriteString("| 模型 | " + orDash(t.Model) + " |\n")
	b.WriteString("| 目录 | `" + orDash(t.Dir) + "` |\n")
	b.WriteString("| 状态 | " + orDash(t.Status) + " |\n\n")
	b.WriteString("```text\n")
	// 代码块里出现 ``` 会提前闭合，这里改成 ` `` `
	b.WriteString(strings.ReplaceAll(t.Content, "```", "'''"))
	b.WriteString("\n```\n")
	return b.String()
}

// TermView 是一次「预览快照」。
type TermView struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Agent   string `json:"agent"`
	Model   string `json:"model"`
	Dir     string `json:"dir"`
	Status  string `json:"status"`
	Content string `json:"content"`
	Bytes   int    `json:"bytes"`
	Lines   int    `json:"lines"`
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
