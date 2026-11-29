package api

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"fusionagent/internal/filereader"
)

// 终端输出里的「文件路径」识别与解析。
//
// 为什么不在前端做：
//   终端输出里的路径有三种形态，只有后端能全部答对——
//     1. 绝对路径       D:\coding\a\b.md      前端能判
//     2. 相对路径       cmd/server/main.go     必须相对**该终端的 dir** 才成立
//     3. 简写/引用      ./x.go、../y.go、~/z    ~ 与 %VAR% 也要后端展开
//   前端硬拼 cwd 会错，因为它不知道这条输出是哪次会话在哪个目录产生的
//   （同一 Tab 换过目录、或输出来自子进程 chdir，都会偏）。
//
// 安全边界：这里只做「存在性 + 是不是普通文件」的校验，不限制在绑定目录内。
// 理由与 resolveAllowed 相同：面板本来就能执行任意命令，单锁读文件只会制造假故障。
// 真正的越权防护在文件系统权限那一层。

// pathCandidate 是一条被识别出来的候选路径。
type PathCandidate struct {
	Raw  string `json:"raw"`  // 终端里显示的原文（可能带行号/引号）
	Path string `json:"path"` // 清洗后的路径（去掉 :12:3 行号）
	Line int    `json:"line,omitempty"`
	Col  int    `json:"col,omitempty"`
}

// 路径里允许出现的字符。
// 刻意**不含**空格：终端输出里带空格的路径通常被引号包着，
// 而引号场景需要区分「路径结束」与「参数分隔」，正则做不可靠；
// 宁可漏识别（用户仍可手输），也不要误把一整行命令当成路径。
//
// 允许非 ASCII：中文目录名（docs/需求.md）在终端里很常见，
// 只认 [A-Za-z0-9] 会让一半文件点不了（单测抓到过）。
// 刻意不含括号：`src/app/index.tsx(10,7)` 是 tsc 的写法，
// 把 `(` 算进路径会得到 `index.tsx(10`（单测抓到过）。
const pathChars = `\p{L}\p{N}._\-/\\:@+~$%`

// {1,64} 这种显式上限是必需的：`[chars]+` 在紧跟 `[\\/]` 时会贪婪回溯，
// 导致 `+ web/dist` 一个都匹配不上（实测）。
// 不含冒号：否则 `D:/x/main.ts:12:5` 会把行列号吞进路径（单测抓到过）。
// 盘符的冒号由 reWinAbs 自己写死。
const segChars = `\p{L}\p{N}._\-@+~$%`

var (
	// Windows 绝对路径：D:\... 或 D:/...（盘符冒号写死，其余段不含冒号）
	reWinAbs = regexp.MustCompile(`(?i)[A-Z]:[\\/](?:[` + segChars + `]{1,64}[\\/])*[` + segChars + `]{1,64}(?:\.[A-Za-z][A-Za-z0-9]{0,9})?`)

	// 有目录 + 有扩展名：cmd/server/main.go、docs/需求.md
	// 支持前缀 ~ / ./ / ../
	reRelWithExt = regexp.MustCompile(`(?:~|\.{1,2})?[\\/]?(?:[` + segChars + `]{1,64}[\\/])+[` + segChars + `]{1,64}\.[A-Za-z][A-Za-z0-9]{0,9}`)

	// 无扩展名但有目录：~/.fusion/settings、web/dist
	reDirish = regexp.MustCompile(`(?:~|\.{1,2})?[\\/]?(?:[` + segChars + `]{1,64}[\\/])+[` + segChars + `]{1,64}`)

	// 纯文件名：main.go（编译器输出里最常见）
	reBareName = regexp.MustCompile(`[` + segChars + `]{1,64}\.[A-Za-z][A-Za-z0-9]{0,9}`)

	// 尾部行列号：`:12` / `:12:34` / `(12,34)`
	reTrailLine = regexp.MustCompile(`^(?::(\d{1,7})(?::(\d{1,7}))?|\((\d{1,7}),(\d{1,7})\))`)
)

// 这些扩展名看起来像文件但其实不是路径，过滤掉减少噪声。
var notAFileExt = map[string]bool{
	".exe": false, // .exe 是文件，保留
}

// 常见「像扩展名其实不是」的 token（版本号、IP、域名等）
func looksLikeVersionOrHost(s string) bool {
	// 1.2.3 / v1.2.3 / example.com / 127.0.0.1
	if regexp.MustCompile(`^v?\d+(\.\d+)+$`).MatchString(s) {
		return true
	}
	if regexp.MustCompile(`^\d+(\.\d+){3}$`).MatchString(s) {
		return true
	}
	// 域名：最后一段是 2~4 位纯字母且不是常见代码扩展名
	ext := strings.ToLower(filepath.Ext(s))
	switch ext {
	case ".com", ".org", ".net", ".io", ".cn", ".dev", ".ai":
		return true
	}
	return false
}

// ExtractPathCandidates 从一行终端输出里找出所有**看起来像文件路径**的片段。
//
// 输出顺序即出现顺序（按起始下标），已去重。
// 本函数不做文件系统访问，因此可以放心在每行每次悬停时调用。
func ExtractPathCandidates(line string) []PathCandidate {
	if len(line) == 0 || len(line) > 4000 {
		return nil
	}

	type hit struct {
		start, end int
		text       string
	}
	var hits []hit
	collect := func(re *regexp.Regexp) {
		for _, loc := range re.FindAllStringIndex(line, -1) {
			hits = append(hits, hit{start: loc[0], end: loc[1], text: line[loc[0]:loc[1]]})
		}
	}
	// 顺序无所谓（最后按 start 排序），但先收「带扩展名的」再收「无扩展名的」，
	// 这样重叠时后者会被前者覆盖掉（见下面的重叠过滤）。
	collect(reRelWithExt)
	collect(reWinAbs)
	collect(reBareName)
	collect(reDirish)

	// 按起点排序；同起点时长者优先（路径更完整）
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].start != hits[j].start {
			return hits[i].start < hits[j].start
		}
		return hits[i].end > hits[j].end
	})

	seen := map[string]bool{}
	var out []PathCandidate
	lastEnd := -1
	for _, h := range hits {
		// 与上一个命中重叠 → 跳过（避免 `web/dist` 又匹配成 `web`）
		if h.start < lastEnd {
			continue
		}
		raw := h.text
		// URL 前缀直接丢：https://api.x.com/repos/a 里的 path 部分不是本地文件
		if isURLAt(line, h.start) {
			continue
		}
		// 起点前面必须是「边界」：空白、引号、括号、=、| 等。
		// 不加这条会把 `abc/de.md` 从 `xabc/de.md` 中间截出来。
		if h.start > 0 && !isBoundary(line[h.start-1]) {
			continue
		}
		if len(raw) > 512 {
			continue
		}
		if looksLikeVersionOrHost(raw) {
			continue
		}

		// ---- 行列号：紧跟在路径后面 ----
		// 单独处理而不是塞进正则：tsc 的写法 `a.tsx(10,7)` 与 go 的 `a.go:12:3`
		// 结构不同，硬塞会把括号也算进路径（实测 `index.tsx(10`）。
		lineNo, colNo := 0, 0
		tail := line[h.end:]
		if m := reTrailLine.FindStringSubmatch(tail); m != nil {
			if m[1] != "" {
				lineNo, colNo = atoiSafe(m[1]), atoiSafe(m[2])
			} else {
				lineNo, colNo = atoiSafe(m[3]), atoiSafe(m[4])
			}
		}

		raw = strings.TrimRight(raw, `.,;:`)
		if raw == "" || seen[raw] {
			continue
		}
		// 至少要有分隔符或扩展名，否则像 `README` 这种纯词也会被当路径
		if !strings.ContainsAny(raw, `/\`) && !strings.Contains(raw, ".") {
			continue
		}
		seen[raw] = true
		lastEnd = h.end
		out = append(out, PathCandidate{Raw: raw, Path: raw, Line: lineNo, Col: colNo})
	}
	return out
}

// isURLAt 判断 start 处是否是 URL 的「路径段」而不是本地路径。
func isURLAt(line string, start int) bool {
	// 向前找最近的空白，取这一段前缀
	from := start - 12
	if from < 0 {
		from = 0
	}
	prefix := strings.ToLower(line[from:start])
	return strings.HasSuffix(prefix, "://") ||
		strings.Contains(prefix, "://") ||
		strings.HasPrefix(prefix, "www.") ||
		strings.HasSuffix(prefix, "www.")
}

// isBoundary 判断某字符是否可以出现在路径之前（即路径的合法左边界）。
func isBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '"', '\'', '(', '[', '{', '<', '=', '|', ',', ';', ':', '`':
		return true
	}
	return false
}

func atoiSafe(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return n
		}
		n = n*10 + int(c-'0')
		if n > 1<<20 {
			return 0
		}
	}
	return n
}

// ResolvePathCandidate 把候选路径解析成「这台机器上真实存在的绝对路径」。
// baseDir 是该终端的工作目录（相对路径的基准）；为空时用进程 cwd。
//
// 解析顺序（与 shell 的习惯一致）：
//  1. ~ / %VAR% 展开
//  2. 已是绝对路径 → 直接用
//  3. 相对路径 → 先试 baseDir，再试 baseDir 的各级父目录
//     （编译器常从子目录打印 `../x.go` 这类相对路径）
//
// 返回 ok=false 表示「解析了但文件不存在」，调用方据此决定要不要显示为可点链接。
func ResolvePathCandidate(raw, baseDir string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", false
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = home + p[1:]
		}
	}
	p = os.ExpandEnv(p)
	p = filepath.FromSlash(p)

	if filepath.IsAbs(p) {
		return statFile(p)
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		base, _ = os.Getwd()
	}
	if base == "" {
		return "", false
	}
	// 逐级向上找，最多 6 层：再深基本不是「相对当前目录」而是别人的路径
	cur := filepath.Clean(base)
	for i := 0; i < 6; i++ {
		if abs, ok := statFile(filepath.Join(cur, p)); ok {
			return abs, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", false
}

// statFile 规范化并判断「存在且是普通文件」。
// 目录返回 false：这个功能是「点开预览一个文档」，目录交给左侧树。
func statFile(p string) (string, bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	abs = filepath.Clean(abs)
	st, err := os.Stat(abs)
	if err != nil || st == nil {
		return "", false
	}
	if !st.Mode().IsRegular() {
		return "", false
	}
	return abs, true
}

// ---- HTTP ----

// handleResolvePath 把终端输出里的一段文本解析成可预览的绝对路径。
//
//	GET /api/file/resolve-path?text=<终端里的原文>&dir=<该终端的 cwd>
//
// 返回：
//
//	{ "candidates": [ {raw,path,line,col} ],  // 这行里所有像路径的片段（不做存在性校验）
//	  "items":      [ {path,line,col,name,size,mtime,kind,ext} ] }  // 已确认存在的那些
//
// 为什么要区分 candidates / items：
//   · 前端画下划线只需要「像路径」，不需要 IO；
//   · 点击时才需要真路径。但如果一次能确认存在性，前端就能直接高亮「可点」的，
//     而不是点了才发现 404（用户会以为功能坏了）。
//   这里一次算完（单行最多几十个字符，两个 os.Stat 的代价可忽略）。
func (s *Server) handleResolvePath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	text := r.URL.Query().Get("text")
	dir := r.URL.Query().Get("dir")
	if text == "" {
		writeJSON(w, 400, map[string]any{"error": "缺少 text"})
		return
	}

	cands := ExtractPathCandidates(text)
	type item struct {
		Path  string `json:"path"`
		Raw   string `json:"raw"`
		Line  int    `json:"line,omitempty"`
		Col   int    `json:"col,omitempty"`
		Name  string `json:"name"`
		Size  int64  `json:"size"`
		MTime string `json:"mtime"`
		Ext   string `json:"ext"`
		Kind  string `json:"kind"`
	}
	items := make([]item, 0, len(cands))
	for _, c := range cands {
		abs, ok := ResolvePathCandidate(c.Path, dir)
		if !ok {
			continue
		}
		it := item{Path: abs, Raw: c.Raw, Line: c.Line, Col: c.Col, Name: filepath.Base(abs)}
		if fi, err := os.Stat(abs); err == nil {
			it.Size = fi.Size()
			it.MTime = fi.ModTime().Format(time.RFC3339)
		}
		it.Ext = strings.ToLower(filepath.Ext(abs))
		it.Kind = filereader.KindFor(abs)
		items = append(items, it)
	}

	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"dir":        dir,
		"candidates": cands,
		"items":      items,
	})
}