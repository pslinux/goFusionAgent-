package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/agentcore"
	"fusionagent/internal/filereader"
)

// 「Agent 生成的文件」台账。
//
// 为什么需要一份台账，而不是只靠目录里「按修改时间排」：
//   - 目录里本来就有用户自己的文件，按时间排会把「我刚改的」也混进 Agent 产出；
//   - Agent 可能写在子目录（`internal/foo/bar.go`），当前目录的列表根本看不到它；
//   - 用户要的是「这次它到底给我生成了什么」，这是一条**事件流**，不是目录快照。
//
// 因此：内置 Agent 每次成功写文件（write_file / edit_file / multi_edit / apply_patch）
// 都记一条（路径 + 工具 + 会话 + 时间 + 大小）。同一路径重复写只更新时间，
// 保持「一份文件一行」。
//
// 外部 CLI（Claude Code / Codex / …）在终端里写文件时面板看不到工具调用，
// 由 `/api/artifacts/scan` 按修改时间兜底发现——两种来源在列表里用 source 区分，
// 不假装是同一回事。

// artifactEntry 是台账里的一条。
type artifactEntry struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Dir     string `json:"dir"`
	Ext     string `json:"ext"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	Mtime   string `json:"mtime"`
	Tool    string `json:"tool"`
	Agent   string `json:"agent"`
	Session string `json:"sessionId,omitempty"`
	At      string `json:"at"`
	// Source: builtin（内置 Agent 的工具调用）/ scan（按修改时间扫描）
	Source string `json:"source"`
}

// artifactLedger 是线程安全、可落盘的台账。
type artifactLedger struct {
	mu    sync.Mutex
	path  string
	items []artifactEntry
}

// maxArtifacts 是台账上限。超出按时间淘汰最旧的：
// 这是「最近生成了什么」的视图，不是永久档案（永久留档在审计里）。
const maxArtifacts = 300

func newArtifactLedger() *artifactLedger {
	l := &artifactLedger{path: filepath.Join(agentcore.Home(), "artifacts.json")}
	l.load()
	return l
}

func (l *artifactLedger) load() {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	var items []artifactEntry
	if json.Unmarshal(b, &items) != nil {
		return // 损坏的台账不该挡住启动：当作空的重建
	}
	l.items = items
}

func (l *artifactLedger) saveLocked() {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return
	}
	b, err := json.MarshalIndent(l.items, "", "  ")
	if err != nil {
		return
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, l.path)
}

// record 记一批路径（同一个工具调用可能改了多个文件）。
//
// 只记「当前确实存在」的文件：写失败或刚被删除的路径记进去，
// 用户点开只会看到「文件不存在」，那是把工具的失败伪装成产物。
func (l *artifactLedger) record(paths []string, tool, agent, session string) {
	if len(paths) == 0 {
		return
	}
	now := time.Now().Format(time.RFC3339)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			continue
		}
		e := artifactEntry{
			Path: p, Name: filepath.Base(p), Dir: filepath.Dir(p),
			Ext: strings.ToLower(filepath.Ext(p)), Kind: filereader.KindFor(p),
			Size: st.Size(), Mtime: st.ModTime().Format(time.RFC3339),
			Tool: tool, Agent: agent, Session: session, At: now, Source: "builtin",
		}
		replaced := false
		for i := range l.items {
			if sameFilePath(l.items[i].Path, p) {
				l.items[i] = e
				replaced = true
				break
			}
		}
		if !replaced {
			l.items = append(l.items, e)
		}
	}
	l.trimLocked()
	l.saveLocked()
}

// trimLocked 按 At 倒序保留最近 maxArtifacts 条。
func (l *artifactLedger) trimLocked() {
	if len(l.items) <= maxArtifacts {
		return
	}
	sort.SliceStable(l.items, func(i, j int) bool { return l.items[i].At > l.items[j].At })
	l.items = l.items[:maxArtifacts]
}

// list 返回台账（dir 非空时只返回该目录及其子目录下的文件）。
//
// 为什么要按目录过滤：左侧是「工作区视角」，把别的项目的产物塞进来
// 会让用户以为「这个项目里多了一堆文件」。
func (l *artifactLedger) list(dir string, limit int) []artifactEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	dir = cleanDir(dir)
	out := make([]artifactEntry, 0, len(l.items))
	for _, e := range l.items {
		if dir != "" && !isUnder(e.Path, dir) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// clear 清空台账（dir 非空时只清该目录下的条目）。
// 只清「索引」，绝不删磁盘文件——「清空列表」被理解成删文件是不可接受的。
func (l *artifactLedger) clear(dir string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	dir = cleanDir(dir)
	if dir == "" {
		n := len(l.items)
		l.items = nil
		l.saveLocked()
		return n
	}
	kept := make([]artifactEntry, 0, len(l.items))
	removed := 0
	for _, e := range l.items {
		if isUnder(e.Path, dir) {
			removed++
			continue
		}
		kept = append(kept, e)
	}
	l.items = kept
	l.saveLocked()
	return removed
}

// mergeScan 把一次磁盘扫描结果并入台账（source=scan）。
//
// 为什么要并进去而不是只返回：用户点过一次「扫描」之后，
// 列表在下次扫描前就不该又变空——那会让「刚看到的东西消失了」。
func (l *artifactLedger) mergeScan(items []artifactEntry) {
	if len(items) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range items {
		found := false
		for i := range l.items {
			if sameFilePath(l.items[i].Path, e.Path) {
				// 内置 Agent 记过的条目优先保留（它有更准的工具与会话信息）
				if l.items[i].Source == "builtin" {
					l.items[i].Mtime = e.Mtime
					l.items[i].Size = e.Size
				} else {
					l.items[i] = e
				}
				found = true
				break
			}
		}
		if !found {
			l.items = append(l.items, e)
		}
	}
	l.trimLocked()
	l.saveLocked()
}

func sameFilePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if filepath.Separator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// cleanDir 规范化前端传来的目录；空字符串表示「全部目录」。
//
// 不能直接 filepath.Clean("")——那会返回 "."，于是「全部」会被当成
// 当前工作目录，前端不传 dir 时只能看到本目录的产物（真实踩到过）。
func cleanDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	return filepath.Clean(dir)
}

// scanArtifacts 扫描 dir 下「最近 minutes 分钟内修改过」的文件。
//
// 边界（避免把「扫描」做成一个把整个磁盘读一遍的按钮）：
//   - 深度 ≤ maxScanDepth 层；
//   - 跳过 .git / node_modules / dist 等噪音目录；
//   - 结果上限 maxScanItems；
//   - 不跟随符号链接目录（防止环）。
func scanArtifacts(dir string, minutes int) []artifactEntry {
	if minutes <= 0 {
		minutes = 60
	}
	if minutes > 7*24*60 {
		minutes = 7 * 24 * 60
	}
	since := time.Now().Add(-time.Duration(minutes) * time.Minute)
	var out []artifactEntry
	const maxScanDepth = 3
	const maxScanItems = 200
	skip := map[string]bool{
		".git": true, "node_modules": true, "dist": true, "build": true,
		".venv": true, "venv": true, "__pycache__": true, ".idea": true, ".vscode": true,
	}
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		if depth > maxScanDepth || len(out) >= maxScanItems {
			return
		}
		entries, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(out) >= maxScanItems {
				return
			}
			name := e.Name()
			full := filepath.Join(d, name)
			if e.IsDir() {
				if skip[strings.ToLower(name)] || strings.HasPrefix(name, ".") {
					continue
				}
				walk(full, depth+1)
				continue
			}
			if !e.Type().IsRegular() {
				continue
			}
			info, err := e.Info()
			if err != nil || info.ModTime().Before(since) {
				continue
			}
			out = append(out, artifactEntry{
				Path: full, Name: name, Dir: d,
				Ext: strings.ToLower(filepath.Ext(name)), Kind: filereader.KindFor(name),
				Size: info.Size(), Mtime: info.ModTime().Format(time.RFC3339),
				Tool: "", Agent: "", At: info.ModTime().Format(time.RFC3339),
				Source: "scan",
			})
		}
	}
	walk(dir, 0)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Mtime > out[j].Mtime })
	return out
}

// handleArtifacts 是 /api/artifacts 的入口。
//
//	GET  /api/artifacts?dir=&limit=      列出「Agent 生成的文件」
//	GET  /api/artifacts/scan?dir=&minutes=  按修改时间扫描并并入台账
//	POST /api/artifacts/clear {dir}      清空台账（不删文件）
func (s *Server) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/artifacts"), "/")
	switch {
	case action == "" || action == "list":
		if r.Method != http.MethodGet {
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
			return
		}
		dir := strings.TrimSpace(r.URL.Query().Get("dir"))
		items := s.artifacts.list(dir, atoiDefault(r.URL.Query().Get("limit"), 80))
		writeJSON(w, 200, map[string]any{
			"ok": true, "dir": dir, "items": items, "total": len(items),
		})
	case action == "scan":
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
			return
		}
		dir := strings.TrimSpace(r.URL.Query().Get("dir"))
		if dir == "" {
			writeJSON(w, 400, map[string]any{"error": "缺少 dir（要扫描哪个目录）"})
			return
		}
		resolved, err := s.resolveAllowed(dir)
		if err != nil {
			writeJSON(w, 403, map[string]any{"error": err.Error()})
			return
		}
		st, err := os.Stat(resolved)
		if err != nil || !st.IsDir() {
			writeJSON(w, 400, map[string]any{"error": "目录不存在或不可读：" + resolved})
			return
		}
		minutes := atoiDefault(r.URL.Query().Get("minutes"), 120)
		found := scanArtifacts(resolved, minutes)
		s.artifacts.mergeScan(found)
		items := s.artifacts.list(dir, 80)
		writeJSON(w, 200, map[string]any{
			"ok": true, "dir": resolved, "found": len(found), "minutes": minutes,
			"items": items, "total": len(items),
		})
	case action == "clear":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			Dir string `json:"dir"`
		}
		_ = decodeBody(r, &body)
		n := s.artifacts.clear(strings.TrimSpace(body.Dir))
		s.audit("artifacts.clear", map[string]any{"dir": body.Dir, "removed": n})
		writeJSON(w, 200, map[string]any{"ok": true, "removed": n})
	default:
		writeJSON(w, 404, map[string]any{"error": "未知的 /api/artifacts 子路径：" + action})
	}
}

// recordArtifacts 在工具成功后把落盘文件记入台账。
//
// 由 agentChat 的 OnTool("done") 调用：那时工具已经真正写完，
// 路径才可能 stat 得到；提前记录会把「还没写」也算成产物。
func (s *Server) recordArtifacts(c *agentChat, call agentcore.ToolCall) {
	if c == nil || c.Runtime == nil {
		return
	}
	paths := c.Runtime.ArtifactPaths(call)
	if len(paths) == 0 {
		return
	}
	s.artifacts.record(paths, call.Name, "fusion", c.Session.ID)
}
