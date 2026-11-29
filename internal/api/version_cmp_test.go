package api

import "testing"

// 回归背景：mise 安装目录里会同时存在多个版本。判断「哪个更新」不能靠字符串比较
// （"2026.9.6" 字符串大于 "2026.11.3"，但语义上更旧），否则升级后会误判成已是最新。
func TestVersionLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool // a < b
	}{
		{"2026.9.6", "2026.11.3", true},
		{"2026.11.3", "2026.9.6", false},
		{"1.0.0", "1.0.1", true},
		{"1.0.1", "1.0.0", false},
		{"1.0.0", "1.0.0", false},
		{"0.2.2-rc.1", "0.2.2", true}, // 预发布比正式版旧
		{"0.2.2", "0.2.2-rc.1", false},
		{"1.5.7", "1.5.10", true},
		{"v1.5.7", "1.5.10", true},
	}
	for _, c := range cases {
		if got := versionLess(c.a, c.b); got != c.want {
			t.Errorf("versionLess(%q, %q) = %v，期望 %v", c.a, c.b, got, c.want)
		}
	}
}

func TestLooksLikeVersion(t *testing.T) {
	yes := []string{"1.5.7", "2026.11.3", "0.2.2-rc.1", "v1.0.0"}
	no := []string{"node_modules", "bin", "", ".bin", "1.0.", "abc"}
	for _, s := range yes {
		if !looksLikeVersion(s) {
			t.Errorf("%q 应被判为版本号", s)
		}
	}
	for _, s := range no {
		if looksLikeVersion(s) {
			t.Errorf("%q 不应被判为版本号", s)
		}
	}
}
