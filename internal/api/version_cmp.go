// 版本比较辅助：用于判断 mise installs 下哪个版本目录更新。
package api

import (
	"strconv"
	"strings"
)

// looksLikeVersion 判断目录名是否像版本号（如 1.5.7、2026.11.3、0.2.2-rc.1）。
func looksLikeVersion(s string) bool {
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return false
	}
	// 至少要有一个数字开头
	if s[0] < '0' || s[0] > '9' {
		return false
	}
	// 不能以点结尾，也不能有空白
	if strings.HasSuffix(s, ".") || strings.ContainsAny(s, " \t") {
		return false
	}
	return true
}

// versionLess 按语义化版本比较 a < b。
// 只处理「数字段 + 预发布后缀」的常见形式，够用于挑选最新安装目录。
func versionLess(a, b string) bool {
	pa := splitVersion(a)
	pb := splitVersion(b)
	n := len(pa.nums)
	if len(pb.nums) > n {
		n = len(pb.nums)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(pa.nums) {
			x = pa.nums[i]
		}
		if i < len(pb.nums) {
			y = pb.nums[i]
		}
		if x != y {
			return x < y
		}
	}
	// 数字段相同：有预发布后缀的算「更旧」（1.0.0-rc.1 < 1.0.0）
	if pa.pre == "" && pb.pre != "" {
		return false
	}
	if pa.pre != "" && pb.pre == "" {
		return true
	}
	return pa.pre < pb.pre
}

type verParts struct {
	nums []int
	pre  string
}

func splitVersion(s string) verParts {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	pre := ""
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		pre = s[i+1:]
		s = s[:i]
	}
	var nums []int
	for _, seg := range strings.Split(s, ".") {
		n, err := strconv.Atoi(seg)
		if err != nil {
			break
		}
		nums = append(nums, n)
	}
	return verParts{nums: nums, pre: pre}
}
