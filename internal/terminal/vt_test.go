package terminal

import (
	"strings"
	"testing"
)

// TUI 的「光标定位 + 局部重绘」必须回放成屏幕，不能拼成一行。
//
// 这里的样本来自真实终端（OpenCode 跑测试），旧实现得到的是：
//
//	"  [no test files]okbot1.711sconfig  [no test files]? dmain ..."
//
// —— 所有画面拼在一起，完全不可读。
func TestPlayVTSeparatesRedrawnLines(t *testing.T) {
	// 模拟：先在第 1 行写 "AAA"，光标回第 1 行擦除后写 "BBB"，第 2 行写 "CCC"
	// 真实序列用 CSI H（定位）与 CSI K（擦行）。
	raw := "\x1b[1;1HAAA\x1b[1;1H\x1b[2KBBB\x1b[2;1HCCC"
	got := PlayVT(raw)
	if !strings.Contains(got, "BBB") || !strings.Contains(got, "CCC") {
		t.Fatalf("回放后应含 BBB 与 CCC，实际 %q", got)
	}
	if strings.Contains(got, "AAA") {
		t.Errorf("被擦除的 AAA 不应出现：%q", got)
	}
	// BBB 与 CCC 必须分两行（这正是旧实现做不到的）
	lines := strings.Split(got, "\n")
	if len(lines) < 2 {
		t.Fatalf("应至少 2 行，实际 %q", got)
	}
}

// 纯线性输出（普通 CLI）回放后应与文本一致，不能因引入回放而退化。
func TestPlayVTLinearOutputUnchanged(t *testing.T) {
	raw := "line one\nline two\nline three\n"
	got := PlayVT(raw)
	want := "line one\nline two\nline three"
	if got != want {
		t.Fatalf("线性输出被改变：got=%q want=%q", got, want)
	}
}

// 私有前缀 CSI 不许泄漏成可见字符（旧正则漏了 `>`，残留 `>0q>4;1m`）。
func TestCleanOutputNoPrivateCSIGarbage(t *testing.T) {
	// 真实样本：\x1b[>0q 与 \x1b[>4;1m
	raw := "before\x1b[>0q\x1b[>4;1m after"
	got := CleanOutput(raw)
	for _, bad := range []string{">0q", "4;1m", "\x1b"} {
		if strings.Contains(got, bad) {
			t.Errorf("残留控制序列碎片 %q：%q", bad, got)
		}
	}
	if !strings.Contains(got, "before") || !strings.Contains(got, "after") {
		t.Errorf("正文字丢失：%q", got)
	}
}

// 真实乱码样本（截取自 OpenCode 输出）：断言不再是「一行拼接」。
func TestCleanOutputRealTUISample(t *testing.T) {
	// 用 CSI H 定位重绘：三行分别写不同内容
	raw := "\x1b[1;1H[no test files]\x1b[2;1Hok bot 1.711s\x1b[3;1Hconfig [no test files]"
	got := CleanOutput(raw)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) < 3 {
		t.Fatalf("三行内容应分三行，实际 %d 行：%q", len(lines), got)
	}
	for i, want := range []string{"[no test files]", "ok bot 1.711s", "config [no test files]"} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("第 %d 行应为 %q，实际 %q", i+1, want, lines[i])
		}
	}
}

// 大量空格填充（擦除残留）不应让预览出现超长空白。
func TestCleanOutputNoHugePadding(t *testing.T) {
	raw := "\x1b[1;1Hx" + strings.Repeat(" ", 2000) + "\x1b[2;1Hy"
	got := CleanOutput(raw)
	for _, l := range strings.Split(got, "\n") {
		if len(l) > 500 {
			t.Errorf("出现超长空白行（%d 字符），应被裁掉行尾空格", len(l))
		}
	}
}

// 退格 / 回车 / Tab 的基本语义。
func TestPlayVTControlBasics(t *testing.T) {
	// 回车覆盖
	if got := PlayVT("abc\rXY"); got != "XYc" {
		t.Errorf("回车覆盖：got=%q want=XYc", got)
	}
	// 退格
	if got := PlayVT("abc\b\bZ"); got != "aZc" {
		t.Errorf("退格：got=%q want=aZc", got)
	}
	// Tab 到 8 的倍数
	if got := PlayVT("a\tb"); !strings.HasPrefix(got, "a") || len(got) < 9 {
		t.Errorf("Tab 应补齐到第 9 列：%q", got)
	}
}

// 清屏后只保留清屏之后的内容（TUI 切屏时才会这样）。
func TestPlayVTEraseScreen(t *testing.T) {
	raw := "old stuff\x1b[2J\x1b[1;1Hnew stuff"
	got := PlayVT(raw)
	if strings.Contains(got, "old stuff") {
		t.Errorf("清屏后不应保留旧内容：%q", got)
	}
	if !strings.Contains(got, "new stuff") {
		t.Errorf("应保留清屏后的内容：%q", got)
	}
}

// 行尾空格必须裁掉，避免「看起来是空白但其实有几百个空格」。
func TestPlayVTTrimsTrailingSpaces(t *testing.T) {
	got := PlayVT("hello" + strings.Repeat(" ", 100))
	if got != "hello" {
		t.Fatalf("行尾空格未裁：%q", got)
	}
}

// 极端输入不应 panic（防回归：越界写、负索引）。
func TestPlayVTNoPanicOnWeirdInput(t *testing.T) {
	cases := []string{
		"\x1b[99999;99999H",                                 // 超远定位
		"\x1b[999A\x1b[999D",                                // 超远相对移动
		"\x1b[", "\x1b", "\x1b[1;", "\x1b]", "\x1b]0;title", // 截断序列
		strings.Repeat("\n", 10000), // 超多换行
		"\x1b[0;0H", "\x1b[-1;-1H",
	}
	for _, c := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("输入 %q 触发 panic：%v", c, r)
				}
			}()
			_ = PlayVT(c)
			_ = CleanOutput(c)
		}()
	}
}
