package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ExportTab 是导出内容中的一个终端片段
type ExportTab struct {
	Title     string `json:"title"`
	Agent     string `json:"agent"`
	AgentID   string `json:"agentId"`
	Model     string `json:"model"`
	Provider  string `json:"provider"`
	Dir       string `json:"dir"`
	Status    string `json:"status"`
	ExitCode  int    `json:"exitCode"`
	StartedAt string `json:"startedAt"`
	Content   string `json:"content"`
}

// ExportRequest 是 POST /api/export/terminal 的请求体
type ExportRequest struct {
	Name   string      `json:"name"`
	Format string      `json:"format"` // txt | md | json
	Tabs   []ExportTab `json:"tabs"`
	Path   string      `json:"path"` // 可选：自定义保存目录（留空用配置里的 exportsDir）
}

// ExportResult 是导出结果
type ExportResult struct {
	OK          bool   `json:"ok"`
	Path        string `json:"path"`
	Bytes       int    `json:"bytes"`
	Lines       int    `json:"lines"`
	Format      string `json:"format"`
	Fingerprint string `json:"fingerprint"`
	Filename    string `json:"filename"`
	GeneratedAt string `json:"generatedAt"`
}

var unsafeNameRe = regexp.MustCompile(`[^\p{Han}A-Za-z0-9._-]+`)

// handleExportTerminal 把前端收集的终端输出落盘为 txt/md/json。
// 落盘而不是纯浏览器下载，是为了满足「输出内容存成文件、可留档」的需求，
// 同时返回内容指纹（FP-xxxxxxxx），便于后续按数据治理规范追溯。
func (s *Server) handleExportTerminal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	var req ExportRequest
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败: " + err.Error()})
		return
	}
	if len(req.Tabs) == 0 {
		writeJSON(w, 400, map[string]interface{}{"error": "没有可导出的终端内容"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "txt"
	}
	if format != "txt" && format != "md" && format != "json" {
		writeJSON(w, 400, map[string]interface{}{"error": "format 只能是 txt / md / json"})
		return
	}

	cfg := s.store.Get()
	dir := strings.TrimSpace(req.Path)
	if dir == "" {
		dir = strings.TrimSpace(cfg.ExportsDir)
	}
	if dir == "" {
		dir = "exports"
	}
	if !filepath.IsAbs(dir) {
		if wd, err := os.Getwd(); err == nil {
			dir = filepath.Join(wd, dir)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": "创建导出目录失败: " + err.Error()})
		return
	}

	now := time.Now()
	name := sanitizeName(req.Name)
	if name == "" {
		name = "terminal"
	}
	filename := fmt.Sprintf("%s-%s.%s", now.Format("20060102-150405"), name, format)
	outPath := filepath.Join(dir, filename)

	var body []byte
	var lines int
	switch format {
	case "txt":
		body = []byte(renderTxt(req.Tabs, now))
	case "md":
		body = []byte(renderMD(req.Tabs, now))
	default:
		payload := map[string]interface{}{
			"generatedAt": now.Format(time.RFC3339),
			"name":        name,
			"tabs":        req.Tabs,
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		body = b
	}
	lines = strings.Count(string(body), "\n") + 1

	if err := os.WriteFile(outPath, body, 0o644); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": "写入失败: " + err.Error()})
		return
	}

	sum := sha256.Sum256(body)
	fp := "FP-" + hex.EncodeToString(sum[:])[:6]

	s.audit("export.terminal", map[string]interface{}{
		"path": outPath, "format": format, "tabs": len(req.Tabs), "bytes": len(body), "fp": fp,
	})

	writeJSON(w, 200, ExportResult{
		OK:          true,
		Path:        outPath,
		Bytes:       len(body),
		Lines:       lines,
		Format:      format,
		Fingerprint: fp,
		Filename:    filename,
		GeneratedAt: now.Format(time.RFC3339),
	})
}

// sanitizeName 把用户给的名字收敛成安全文件名（保留中文）。
func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	s = unsafeNameRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-._")
	if len([]rune(s)) > 40 {
		s = string([]rune(s)[:40])
	}
	return s
}

// renderTxt 生成纯文本导出：header + 每个 tab 一段。
func renderTxt(tabs []ExportTab, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "goFusionAgent 终端输出导出\n")
	fmt.Fprintf(&b, "导出时间: %s\n", now.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "终端数量: %d\n", len(tabs))
	b.WriteString(strings.Repeat("=", 72) + "\n")
	for i, t := range tabs {
		fmt.Fprintf(&b, "\n[%d] %s\n", i+1, orDefault(t.Title, "(未命名)"))
		fmt.Fprintf(&b, "    Agent : %s (%s)\n", orDefault(t.Agent, "-"), orDefault(t.AgentID, "-"))
		fmt.Fprintf(&b, "    模型   : %s\n", orDefault(t.Model, "-"))
		fmt.Fprintf(&b, "    提供方 : %s\n", orDefault(t.Provider, "-"))
		fmt.Fprintf(&b, "    目录   : %s\n", orDefault(t.Dir, "-"))
		status := orDefault(t.Status, "-")
		if status == "exited" {
			status = fmt.Sprintf("已退出 (code %d)", t.ExitCode)
		}
		fmt.Fprintf(&b, "    状态   : %s\n", status)
		if t.StartedAt != "" {
			fmt.Fprintf(&b, "    启动   : %s\n", t.StartedAt)
		}
		b.WriteString(strings.Repeat("-", 72) + "\n")
		b.WriteString(strings.TrimRight(t.Content, "\n"))
		b.WriteString("\n")
	}
	return b.String()
}

// renderMD 生成 Markdown：YAML front-matter（贴合项目数据治理规范）+ 每 tab 一节代码块。
func renderMD(tabs []ExportTab, now time.Time) string {
	var b strings.Builder
	sum := sha256.Sum256([]byte(joinContents(tabs)))
	fp := "FP-" + hex.EncodeToString(sum[:])[:6]

	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: 终端输出导出\n")
	fmt.Fprintf(&b, "generated: %s\n", now.Format(time.RFC3339))
	fmt.Fprintf(&b, "terminals: %d\n", len(tabs))
	fmt.Fprintf(&b, "content_fingerprint: %s\n", fp)
	fmt.Fprintf(&b, "tags: [TAG-终端, TAG-导出]\n")
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# 终端输出导出\n\n")
	fmt.Fprintf(&b, "> 导出时间：%s ｜ 终端数：%d ｜ 内容指纹：`%s`\n\n", now.Format("2006-01-02 15:04:05"), len(tabs), fp)

	for i, t := range tabs {
		fmt.Fprintf(&b, "## %d. %s\n\n", i+1, orDefault(t.Title, "(未命名)"))
		b.WriteString("| 项 | 值 |\n|---|---|\n")
		fmt.Fprintf(&b, "| Agent | %s |\n", orDefault(t.Agent, "-"))
		fmt.Fprintf(&b, "| 模型 | %s |\n", orDefault(t.Model, "-"))
		fmt.Fprintf(&b, "| 提供方 | %s |\n", orDefault(t.Provider, "-"))
		fmt.Fprintf(&b, "| 目录 | `%s` |\n", orDefault(t.Dir, "-"))
		status := orDefault(t.Status, "-")
		if status == "exited" {
			status = fmt.Sprintf("已退出 (code %d)", t.ExitCode)
		}
		fmt.Fprintf(&b, "| 状态 | %s |\n", status)
		if t.StartedAt != "" {
			fmt.Fprintf(&b, "| 启动时间 | %s |\n", t.StartedAt)
		}
		b.WriteString("\n```text\n")
		b.WriteString(strings.TrimRight(t.Content, "\n"))
		b.WriteString("\n```\n\n")
	}
	return b.String()
}

func joinContents(tabs []ExportTab) string {
	var b strings.Builder
	for _, t := range tabs {
		b.WriteString(t.Title)
		b.WriteString("\x00")
		b.WriteString(t.Content)
		b.WriteString("\x00")
	}
	return b.String()
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
