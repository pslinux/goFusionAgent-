package terminal

import (
	"strings"
	"testing"
)

// TUI 在宽终端里会把内容居中绘制，导致每行前面有大量空格。
// 原样显示到窄预览面板 = 「一大片空白 + 零散文字」，这就是用户说的「输出混乱」。
// dedent 只去掉「所有非空行共有的」缩进，相对位置不变。
func TestDedentRemovesCommonIndent(t *testing.T) {
	in := []string{
		"      ┃  hello",
		"      ┃  world",
		"",
	}
	got := dedent(in)
	if got[0] != "┃  hello" {
		t.Errorf("应去掉共同缩进 6 个空格，实际 %q", got[0])
	}
	// 相对缩进必须保留（表格/ASCII art 依赖它）
	if !strings.HasPrefix(got[1], "┃  ") {
		t.Errorf("相对缩进被破坏：%q", got[1])
	}
}

// 行内相对缩进不同时，只去掉「共同部分」。
func TestDedentKeepsRelativeIndent(t *testing.T) {
	in := []string{
		"    a",
		"        b", // 比 a 多 4 个空格
	}
	got := dedent(in)
	if got[0] != "a" {
		t.Errorf("第一行应贴边：%q", got[0])
	}
	if got[1] != "    b" {
		t.Errorf("第二行应保留 4 空格相对缩进：%q", got[1])
	}
}

// 没有共同缩进时不应改动任何内容。
func TestDedentNoop(t *testing.T) {
	in := []string{"a", "b", "  c"}
	got := dedent(in)
	for i := range in {
		if got[i] != in[i] {
			t.Errorf("不应改动第 %d 行：%q → %q", i, in[i], got[i])
		}
	}
}

// 空行不参与计算（否则整块内容会因为一个空行而完全不缩进）。
func TestDedentIgnoresBlankLines(t *testing.T) {
	in := []string{"", "    x", "", "    y", ""}
	got := dedent(in)
	if got[1] != "x" || got[3] != "y" {
		t.Errorf("空行不应影响共同缩进计算：%v", got)
	}
}

// 端到端：真实「居中绘制」的 TUI 画面，清洗后应贴左边。
func TestCleanOutputDedentsCenteredTUI(t *testing.T) {
	// 居中的两行：共同缩进是 18，所以去 18 后第一行还剩 2 个空格（相对关系）
	raw := "\x1b[1;1H" + strings.Repeat(" ", 20) + "HEADER" +
		"\x1b[2;1H" + strings.Repeat(" ", 18) + "body text"
	got := CleanOutput(raw)
	lines := strings.Split(got, "\n")
	if len(lines) < 2 {
		t.Fatalf("应有 2 行：%q", got)
	}
	// 第二行（缩进最少的那行）必须完全贴边
	if strings.HasPrefix(lines[1], " ") {
		t.Errorf("缩进最少的行应贴边，实际 %q", lines[1])
	}
	if strings.TrimSpace(lines[1]) != "body text" {
		t.Errorf("内容应完整保留，实际 %q", lines[1])
	}
	// 第一行保留 2 个空格的相对缩进（这正是「不破坏布局」的证据）
	if lines[0] != "  HEADER" {
		t.Errorf("首行应保留 2 空格相对缩进，实际 %q", lines[0])
	}
}
