package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// decodeBody 解析 JSON 请求体（限制大小，避免异常大包）
func decodeBody(r *http.Request, v interface{}) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// handleMkdir 在选择器中新建文件夹。
// POST /api/fs/mkdir  body: {"path":"D:\\coding\\新建文件夹"}
// 只允许创建单层目录，且父目录必须已存在，避免误建长路径或越权。
func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败: " + err.Error()})
		return
	}
	target := strings.TrimSpace(body.Path)
	if target == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "缺少 path"})
		return
	}
	target = filepath.Clean(target)
	parent := filepath.Dir(target)
	if parent == target {
		writeJSON(w, 400, map[string]interface{}{"error": "路径非法"})
		return
	}
	if _, err := os.Stat(parent); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "父目录不存在: " + parent})
		return
	}
	if _, err := os.Stat(target); err == nil {
		writeJSON(w, 409, map[string]interface{}{"error": "该文件夹已存在"})
		return
	} else if !errors.Is(err, os.ErrNotExist) {
		writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
		return
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": "创建失败: " + err.Error()})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "path": target})
}
