package api

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"fusionagent/internal/filereader"
)

// 预览面板的三个补充接口（v3.3.0）：
//
//	GET  /api/file/tree?dir=        一层目录内容（目录 + 文件），供预览面板的「所在目录」文件树
//	POST /api/file/reveal {path}    在系统文件管理器里定位到该文件（选中它）
//	GET  /api/file/download?path=   另存为（Content-Disposition: attachment）
//
// 为什么 tree 不直接用 /api/tree 或 /api/file/list：
//   - /api/tree 只给目录（预览树要同时显示文件）；
//   - /api/file/list 只给文件（预览树要能逐层展开）。
//
// 三个接口都必须走 resolveAllowed：预览面板能看到的文件范围 = 其它接口的范围，
// 不能因为「只是列个目录」就放宽。

// previewTreeMax 是单层返回上限，与目录树 / 文件列表保持同一标准。
const previewTreeMax = 1200

// PreviewNode 是预览树的一层节点。
type PreviewNode struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	IsDir  bool   `json:"isDir"`
	Size   int64  `json:"size,omitempty"`
	MTime  string `json:"mtime,omitempty"`
	Ext    string `json:"ext,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

// handleFileTree 返回 dir 这一层的内容（目录在前、文件在后，各自按名称排序）。
func (s *Server) handleFileTree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	dir, err := s.resolveAllowed(r.URL.Query().Get("dir"))
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "无法读取目录：" + dir})
		return
	}
	all := r.URL.Query().Get("all") == "1"
	items := make([]PreviewNode, 0, len(entries))
	truncated := false
	for _, e := range entries {
		name := e.Name()
		hidden := strings.HasPrefix(name, ".")
		if hidden && !all {
			continue
		}
		if len(items) >= previewTreeMax {
			truncated = true
			break
		}
		n := PreviewNode{Name: name, Path: filepath.Join(dir, name), IsDir: e.IsDir(), Hidden: hidden}
		if !e.IsDir() {
			if info, err := e.Info(); err == nil {
				n.Size = info.Size()
				n.MTime = info.ModTime().Format(time.RFC3339)
			}
			n.Ext = strings.ToLower(filepath.Ext(name))
			n.Kind = filereader.KindFor(name)
		}
		items = append(items, n)
	}
	// 目录在前：用户展开树时希望先看到结构，再看到文件。
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	parent := filepath.Dir(dir)
	if parent == dir {
		parent = ""
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "dir": dir, "parent": parent, "items": items,
		"truncated": truncated, "limit": previewTreeMax,
	})
}

// handleFileReveal 在系统文件管理器里「显示」这个文件。
//
// Windows 用 `explorer /select,<path>`：只打开目录不够——用户点「在文件夹显示」
// 想让那个文件被选中，否则还要在一堆文件里再找一次。
// macOS 用 `open -R`，Linux 没有统一的「选中」语义，退回打开所在目录。
//
// 与 open 一样**不拼 shell**：路径作为独立参数传给 explorer。
func (s *Server) handleFileReveal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]any{"error": "请求体解析失败：" + err.Error()})
		return
	}
	path, err := s.resolveAllowed(body.Path)
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	if _, err := os.Stat(path); err != nil {
		writeJSON(w, 404, map[string]any{"error": "文件不存在：" + path})
		return
	}
	cmd, err := revealCommand(path)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		writeJSON(w, 500, map[string]any{"error": "无法打开文件管理器：" + err.Error(), "path": path})
		return
	}
	go func() { _ = cmd.Wait() }()
	s.auditReq(r, "file.reveal", path, map[string]any{"dir": filepath.Dir(path)}, "ok", 0)
	writeJSON(w, 200, map[string]any{"ok": true, "path": path, "dir": filepath.Dir(path)})
}

// handleFileDownload 以附件形式返回文件字节（「另存为」）。
//
// 与 /raw 的差别：
//   - raw 只服务图片白名单，且 Content-Type 固定、禁止渲染其它类型；
//   - download 是「用户主动保存」，任何普通文件都可以，但必须带
//     Content-Disposition: attachment + nosniff（浏览器只下载、不执行）。
func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	path, err := s.resolveAllowed(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		writeJSON(w, 404, map[string]any{"error": "文件不存在或不可读：" + path})
		return
	}
	name := filepath.Base(path)
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	// filename* 用 RFC 5987 编码：中文文件名在 Chrome/Edge 上才不会变成乱码。
	h.Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", asciiFallback(name), url.PathEscape(name)))
	s.auditReq(r, "file.download", path, map[string]any{"bytes": info.Size()}, "ok", 0)
	http.ServeFile(w, r, path)
}

// asciiFallback 给 filename= 一个纯 ASCII 兜底（老浏览器只认这个）。
//
// 全非 ASCII 的名字要退化为 "download"：只把中文替换成下划线会得到 "__"，
// 部分客户端会把它当成空名而拒绝保存（实测 Edge 与 wget 都这样）。
func asciiFallback(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 128 {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := strings.TrimSpace(b.String())
	// 只剩扩展名或全是下划线都不算可用名
	if s == "" || strings.Trim(s, "_.") == "" {
		return "download"
	}
	return s
}

// revealCommand 返回「在文件管理器里选中该文件」的命令。
func revealCommand(path string) (*exec.Cmd, error) {
	switch runtime.GOOS {
	case "windows":
		// explorer 的 /select, 必须紧跟在参数名后，且整体是一个参数。
		return exec.Command("explorer", "/select,"+path), nil
	case "darwin":
		return exec.Command("open", "-R", path), nil
	default:
		if _, err := exec.LookPath("xdg-open"); err != nil {
			return nil, fmt.Errorf("当前系统没有 xdg-open，无法打开文件管理器；目录：%s", filepath.Dir(path))
		}
		// Linux 无统一「选中」语义，退回打开所在目录。
		return exec.Command("xdg-open", filepath.Dir(path)), nil
	}
}