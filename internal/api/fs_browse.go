package api

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// maxBrowseEntries 是「选择器单层列举」的完整结果上限。
//
// 为什么和 /api/tree 的 1200 不一样：tree 要把目录+文件一起给树用，超了直接截断
// 只影响展示；而选择器是「决定往哪儿放工作区」的决策依据，用户看不到被截掉的那部分
// 就可能以为目录里没有目标子目录。所以这里沿用 GitHub 网页端的 1000 条惯例，
// 并且**显式回传 truncated**，让界面能说出「还有更多未显示」而不是静默吞掉。
const maxBrowseEntries = 1000

// BrowseEntry 是选择器列表里的一行（只有目录，文件不出现）。
type BrowseEntry struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Hidden bool   `json:"hidden"`
}

// BrowseListing 是一层目录的完整应答：本层路径 + 祖先链 + 子目录 + 截断标记。
//
// 为什么把 ancestors（面包屑）由后端算：前端拼路径要处理盘符根、UNC、
// 正反斜杠三种形状，而 filepath.Dir 已经把这些都覆盖了；前端只负责渲染。
type BrowseListing struct {
	Path      string        `json:"path"`
	Home      string        `json:"home"`
	Separator string        `json:"separator"`
	Ancestors []BrowseEntry `json:"ancestors"`
	Entries   []BrowseEntry `json:"entries"`
	Truncated bool          `json:"truncated"`
}

// browseAncestors 返回从文件系统根到 target（含）的祖先链。
//
// 根的 basename 为空，此时用根的完整写法做标签（"/"、"C:\"），
// 否则面包屑第一级会是一个空白可点区域。
func browseAncestors(target string) []BrowseEntry {
	out := make([]BrowseEntry, 0, 8)
	cur := target
	for {
		parent := filepath.Dir(cur)
		name := filepath.Base(cur)
		if parent == cur {
			name = cur
		}
		out = append(out, BrowseEntry{Name: name, Path: cur})
		if parent == cur {
			break
		}
		cur = parent
	}
	// 逆序：根在前
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// fullyQualified 判断路径是否「不依赖进程当前状态」的绝对路径。
//
// 为什么不能只用 filepath.IsAbs：Windows 上 `\foo`、`/foo`、`\\`、`\\server`
// 都能通过 IsAbs，但它们仍会按「当前盘符」解析——用户以为选了 D 盘，
// 实际落到进程所在盘。选择器是跨盘操作，这种隐性重定位必须拒绝。
func fullyQualified(path string) bool {
	if path == "" {
		return false
	}
	if runtime.GOOS != "windows" {
		return strings.HasPrefix(path, "/")
	}
	// 盘符绝对路径：C:\ 或 C:/
	if len(path) >= 3 && isDriveLetter(path[0]) && path[1] == ':' &&
		(path[2] == '\\' || path[2] == '/') {
		return true
	}
	// 完整 UNC：\\server\share…
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		rest := path[2:]
		rest = strings.TrimLeft(rest, `\/`)
		if i := strings.IndexAny(rest, `\/`); i > 0 {
			return strings.Trim(rest[i+1:], `\/`) != ""
		}
	}
	return false
}

func isDriveLetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// handleBrowse 列出一层目录，供工作区选择器使用。
//
// GET /api/fs/browse?path=D:\coding
//
// 与 /api/tree 的分工（为什么不复用）：
//   - tree 要给左侧树同时返回目录与文件、绑定信息、时间大小，字段多、还带 1200 截断；
//   - 选择器只要「能进去的目录」+「祖先链」，多返回的字段都是噪音，
//     而截断语义不同会让「看不到目标目录」变成难查的 bug。
//
// path 省略时列主目录（与 harness 的 directoryPicker.list 语义一致）。
func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("path"))
	home, _ := os.UserHomeDir()
	if raw == "" {
		raw = home
	}
	if raw == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "缺少 path，且无法确定主目录"})
		return
	}
	// 相对路径一律拒绝：在这里 resolve 会把路径悄悄挪到进程工作目录下，
	// 用户在界面上看到的是「我明明输入了 D:\x，结果选了别处」。
	if !fullyQualified(raw) {
		writeJSON(w, 400, map[string]interface{}{"error": "需要绝对路径（如 D:\\coding 或 \\\\server\\share）", "path": raw})
		return
	}
	target := filepath.Clean(raw)

	st, err := os.Stat(target)
	if err != nil {
		msg := "无法访问：" + target
		switch {
		case os.IsNotExist(err):
			msg = "目录不存在：" + target
		case os.IsPermission(err):
			msg = "没有权限访问：" + target
		default:
			msg = "无法访问：" + target + "（" + err.Error() + "）"
		}
		writeJSON(w, 400, map[string]interface{}{"error": msg, "path": target})
		return
	}
	if !st.IsDir() {
		writeJSON(w, 400, map[string]interface{}{"error": "不是目录：" + target, "path": target})
		return
	}

	items, err := os.ReadDir(target)
	if err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "无法读取目录：" + target + "（" + err.Error() + "）", "path": target})
		return
	}

	// 先收全、再排序、最后截断。
	// 顺序不能反：边遍历边截断会让「名字靠后但排序靠前」的目录先被丢掉，
	// 表现为「目录里明明有 x，选择器却说没有」（tree 侧踩过同样的坑）。
	all := make([]BrowseEntry, 0, len(items))
	for _, e := range items {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		all = append(all, BrowseEntry{
			Name:   name,
			Path:   filepath.Join(target, name),
			Hidden: strings.HasPrefix(name, "."),
		})
	}
	sort.Slice(all, func(i, j int) bool {
		return strings.ToLower(all[i].Name) < strings.ToLower(all[j].Name)
	})

	truncated := false
	if len(all) > maxBrowseEntries {
		all = all[:maxBrowseEntries]
		truncated = true
	}
	if all == nil {
		all = []BrowseEntry{}
	}

	writeJSON(w, 200, BrowseListing{
		Path:      target,
		Home:      home,
		Separator: string(os.PathSeparator),
		Ancestors: browseAncestors(target),
		Entries:   all,
		Truncated: truncated,
	})
}