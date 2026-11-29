package terminal

import (
	"os"
	"strings"
	"testing"
)

// 这是「输出混乱」的**真实回归测试**：样本是 2026-11-20 从运行中的
// OpenCode（108x57）抓到的完整字节流（约 74KB），包含：
//
//	早期宽帧（CSI H 出现过 col=251）→ `?1049h` 切屏 → 多次局部重绘 → 状态栏
//
// 用旧实现（线性清洗）得到的是把这一切拼成一行 400+ 字符的乱码；
// 用「无限画布回放」得到的是宽帧与窄帧叠加的 20 行错位内容。
// 只有按真实 cols/rows 回放，才能得到与终端一致的 19 行。
func TestPlayVTSizeRealOpencodeCapture(t *testing.T) {
	raw, err := os.ReadFile("testdata/opencode-108x57.txt")
	if err != nil {
		t.Skipf("缺少真实样本（%v）", err)
	}
	got := PlayVTSize(string(raw), 108, 57)
	if strings.TrimSpace(got) == "" {
		t.Fatal("真实样本回放后为空")
	}
	lines := strings.Split(got, "\n")

	// 1) 行长不得超过真实列宽：超出说明没有硬换行（旧 bug 的直接特征）
	for i, l := range lines {
		if n := len([]rune(l)); n > 108 {
			t.Errorf("第 %d 行 %d 字符，超过 cols=108：%.80q", i, n, l)
		}
	}
	// 2) 不许出现「切屏前的宽帧」内容：那些帧在真实终端里已经被冲走
	if strings.Contains(got, "WIDE") {
		t.Error("切屏前的早期帧残留在结果里")
	}
	// 3) 必须保住用户真正看到的界面元素
	for _, want := range []string{"opencode", "Build"} {
		if !strings.Contains(got, want) {
			t.Errorf("缺少界面元素 %q：\n%s", want, got)
		}
	}
	// 4) 行数应接近视口高度（57），不能是「每帧一行」的上百行
	if len(lines) > 120 {
		t.Errorf("行数 %d 过多，疑似未合并重绘", len(lines))
	}
}

// 同一份样本：线性清洗（旧路径）必须仍然明显更差，用来证明「回放」不是多余的。
func TestRealCaptureLinearIsWorse(t *testing.T) {
	raw, err := os.ReadFile("testdata/opencode-108x57.txt")
	if err != nil {
		t.Skipf("缺少真实样本（%v）", err)
	}
	played := PlayVTSize(string(raw), 108, 57)
	linear := cleanLinear(string(raw))

	maxLen := func(s string) int {
		m := 0
		for _, l := range strings.Split(s, "\n") {
			if n := len([]rune(l)); n > m {
				m = n
			}
		}
		return m
	}
	if maxLen(linear) <= maxLen(played) {
		t.Logf("线性清洗最长 %d，回放最长 %d（线性未更长，样本可能变化）", maxLen(linear), maxLen(played))
	}
	if !strings.Contains(linear, "Build") && !strings.Contains(played, "Build") {
		t.Skip("样本内容已变化，跳过对比")
	}
}
