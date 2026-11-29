package terminal

import (
	"strconv"
	"strings"
	"testing"
)

// 交替屏幕（`CSI ?1049h`）是「输出混乱」的真正根因：
// OpenCode 先在主屏按更宽的尺寸画一帧，再切到 108x57 的交替屏重绘。
// 不认这个序列，早期宽帧就永远赖在上面，与后来的帧叠在一起。
func TestPlayVTAltScreenReplacesEarlyFrames(t *testing.T) {
	var sb strings.Builder
	// 主屏：早期宽帧（一行很长的内容）
	sb.WriteString("\x1b[1;1H" + strings.Repeat("EARLY-WIDE ", 20))
	sb.WriteString("\r\n")
	// 切到交替屏，之后的内容才是用户真正看到的
	sb.WriteString("\x1b[?1049h")
	sb.WriteString("\x1b[1;1HFRESH SCREEN")
	sb.WriteString("\x1b[2;1Hsecond line")

	got := PlayVTSize(sb.String(), 108, 57)
	if strings.Contains(got, "EARLY-WIDE") {
		t.Errorf("切屏前的早期帧不应出现：%q", got)
	}
	if !strings.Contains(got, "FRESH SCREEN") {
		t.Errorf("切屏后的内容应保留：%q", got)
	}
	if !strings.Contains(got, "second line") {
		t.Errorf("切屏后的第二行应保留：%q", got)
	}
}

// 真实尺寸下的硬换行 + 滚动：写满 rows 行之后，最早的内容必须被滚走，
// 而不是把网格无限拉长（那正是「一片空白 + 零散文字」的成因）。
func TestPlayVTSizeScrollsWhenFull(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 100; i++ {
		sb.WriteString("line-")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString("\r\n")
	}
	got := PlayVTSize(sb.String(), 80, 10)
	lines := strings.Split(got, "\n")
	if !strings.Contains(got, "line-100") {
		t.Fatalf("必须包含最新一行：%q", got)
	}
	if len(lines) < 90 {
		t.Errorf("真实换行的历史应保留（可回看），实际只剩 %d 行", len(lines))
	}
	// 关键：不允许出现「一行里塞进多行内容」
	for _, l := range lines {
		if strings.Count(l, "line-") > 1 {
			t.Errorf("出现内容拼接（%q），说明未按 cols 硬换行", l)
		}
	}
}

// CJK 双宽字符必须按 2 列占位，否则中文表格/边框整体左移。
func TestPlayVTWideCharsTakeTwoColumns(t *testing.T) {
	// 4 个汉字 = 8 列；随后在第 9 列写 X
	raw := "\x1b[1;1H中文字符\x1b[1;9HX"
	got := PlayVTSize(raw, 40, 10)
	if !strings.Contains(got, "中文字符") {
		t.Fatalf("中文内容应保留：%q", got)
	}
	// X 应紧跟其后（第 9 列），不能被汉字挤开
	if !strings.Contains(got, "中文字符X") {
		t.Errorf("双宽字符未按 2 列占位，X 未落在第 9 列：%q", got)
	}
}

// 真实抓到的 OpenCode 字节流形态：宽帧 + 切屏 + 局部重绘，
// 按真实尺寸回放后必须是「每行不超过 cols、最长行不失控」。
func TestPlayVTSizeRealTUIStaysWithinCols(t *testing.T) {
	var sb strings.Builder
	// 模拟真实序列顺序：宽帧 → 切屏 → 居中重绘 → 状态栏
	sb.WriteString("\x1b[H\x1b[2J")
	sb.WriteString(strings.Repeat(" ", 200) + "WIDE-FRAME\r\n")
	sb.WriteString("\x1b[?1049h")
	sb.WriteString("\x1b[1;1H\x1b[2J")
	sb.WriteString(strings.Repeat(" ", 30) + "█▀▀█ █▀▀█ █▀▀█\r\n")
	sb.WriteString(strings.Repeat(" ", 30) + "█  █ █  █ █▀▀▀\r\n")
	sb.WriteString("\x1b[10;1HD:" + `\proj` + "                1.19.5")

	got := PlayVTSize(sb.String(), 108, 57)
	if strings.Contains(got, "WIDE-FRAME") {
		t.Errorf("切屏前的宽帧应被冲走：%q", got)
	}
	for _, l := range strings.Split(got, "\n") {
		if n := len([]rune(l)); n > 108 {
			t.Errorf("行长 %d 超过 cols=108：%q", n, l)
		}
	}
}

// 尺寸非法时不应 panic，且要给出可用结果（防御性）。
func TestPlayVTSizeBadArgs(t *testing.T) {
	for _, c := range [][2]int{{0, 0}, {-1, -1}, {1, 1}, {99999, 99999}} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("尺寸 %v 触发 panic：%v", c, r)
				}
			}()
			got := PlayVTSize("hello\r\nworld", c[0], c[1])
			// 极窄尺寸下会逐字符硬换行（1 列 = 每行 1 个字符），
			// 这是真实终端行为；只要求内容不丢、且不 panic。
			if !strings.Contains(strings.ReplaceAll(got, "\n", ""), "hello") {
				t.Errorf("尺寸 %v 丢失内容：%q", c, got)
			}
		}()
	}
}
