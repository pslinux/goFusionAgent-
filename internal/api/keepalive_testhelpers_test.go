package api

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"fusionagent/internal/keepalive"
)

// urlQueryEscape 供测试拼查询串（避免每处都写 url.QueryEscape）。
func urlQueryEscape(s string) string { return url.QueryEscape(s) }

// 测试用的辅助函数集中在这里，避免各测试文件各写一份路径拼接。

// keepaliveStatePath 返回会话保持状态文件路径。
func keepaliveStatePath(dir string) string {
	return filepath.Join(dir, filepath.FromSlash(keepalive.SubDir), keepalive.StateName)
}

// readText 读取文件，不存在返回空串。
func readText(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// hasKeepAliveBlock 判断指令文件里是否已写入托管区块。
func hasKeepAliveBlock(dir, name string) bool {
	return strings.Contains(readText(filepath.Join(dir, name)), keepalive.BlockStart)
}
