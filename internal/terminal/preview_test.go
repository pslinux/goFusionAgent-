package terminal

import (
	"strings"
	"testing"
)

// 预览的核心是「把字节流变成人读文本」，这几条是最常见的终端花招。
func TestCleanOutputStripsANSI(t *testing.T) {
	raw := "\x1b[32mHELLO\x1b[0m \x1b[1mworld\x1b[0m"
	if got := CleanOutput(raw); got != "HELLO world" {
		t.Fatalf("got %q", got)
	}
}

// 进度条用 \r 覆盖：必须只留最终态，而不是三行。
func TestCleanOutputCarriageReturnProgress(t *testing.T) {
	raw := "10%\r50%\r100%\n"
	got := CleanOutput(raw)
	if strings.Contains(got, "10%") || strings.Contains(got, "50%") {
		t.Fatalf("应只保留最终覆盖结果，实际 %q", got)
	}
	if !strings.Contains(got, "100%") {
		t.Fatalf("应保留 100%%，实际 %q", got)
	}
}

// 退格覆盖（"abc\b\bXY" → "aXY"）。
func TestCleanOutputBackspace(t *testing.T) {
	got := CleanOutput("abc\b\bXY\n")
	if got != "aXY" {
		t.Fatalf("got %q", got)
	}
}

// TUI 重绘会留大量空行：折叠到最多 2 个。
func TestCleanOutputCollapsesBlankLines(t *testing.T) {
	raw := "a\n\n\n\n\n\nb"
	got := CleanOutput(raw)
	if strings.Count(got, "\n") > 3 {
		t.Fatalf("空行未折叠: %q", got)
	}
	if !strings.Contains(got, "a") || !strings.Contains(got, "b") {
		t.Fatalf("内容丢失: %q", got)
	}
}

// 残留 ESC 与其它控制字符必须清掉，否则会污染导出文件。
func TestCleanOutputDropsLoneEscapes(t *testing.T) {
	got := CleanOutput("x\x1bZ\x07y")
	if strings.ContainsRune(got, 0x1b) || strings.ContainsRune(got, 0x07) {
		t.Fatalf("残留控制字符: %q", got)
	}
	if !strings.Contains(got, "x") || !strings.Contains(got, "y") {
		t.Fatalf("内容丢失: %q", got)
	}
}

// txt/md 渲染要带元数据；md 的代码块不能被内容里的 ``` 提前闭合。
func TestRenderTextAndMarkdown(t *testing.T) {
	v := TermView{
		Title: "终端 1", Agent: "Fusion", Model: "m1", Dir: "D:/proj",
		Status: "running", Content: "输出里有 ``` 三个反引号",
	}
	txt := v.RenderText()
	for _, want := range []string{"终端 1", "Fusion", "m1", "D:/proj", "running"} {
		if !strings.Contains(txt, want) {
			t.Errorf("txt 缺少 %q:\n%s", want, txt)
		}
	}
	md := v.RenderMarkdown()
	if !strings.Contains(md, "```text") {
		t.Errorf("md 缺少代码块:\n%s", md)
	}
	if strings.Count(md, "```") != 2 {
		t.Errorf("内容里的反引号应被转义，避免提前闭合:\n%s", md)
	}
}

// 空内容与空元数据也不能崩（面板上「刚打开还没输出」是常态）。
func TestRenderEmptyView(t *testing.T) {
	v := TermView{}
	if s := v.RenderText(); !strings.Contains(s, "== ") {
		t.Errorf("txt 头部缺失: %q", s)
	}
	if s := v.RenderMarkdown(); !strings.Contains(s, "| Agent | - |") {
		t.Errorf("空值应显示为 -: %q", s)
	}
}
