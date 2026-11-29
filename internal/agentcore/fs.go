package agentcore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// ErrOutsideWorkspace 表示路径越界（工作目录与 extraDirs 之外）。
var ErrOutsideWorkspace = errors.New("路径在工作区之外")

// maxReadBytes 单次读取上限（超出则截断并提示用行窗口）。
const maxReadBytes = 256 * 1024

// maxLines 单次读取最大行数。
const maxLines = 2000

// ResolvePath 把用户给的路径解析成绝对路径，并做越界与沙箱校验。
//
// 规则（吸收 agy 的 sandbox 行为）：
//   - 相对路径以工作目录为基准
//   - 必须落在工作目录或 extraDirs 内
//   - sandbox 打开时，禁止读 ~/.config、$XDG_CONFIG_HOME、Windows 的 AppData\Roaming，
//     也禁止 ~/.git-credentials（这些地方放的是别家工具的令牌）
func (rt *Runtime) ResolvePath(p string) (string, error) {
	root := rt.WorkDir
	raw := strings.TrimSpace(p)
	if raw == "" {
		raw = root
	}
	// 支持 ~ 前缀
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, _ := os.UserHomeDir()
		raw = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(raw, "~"), string(os.PathSeparator)))
	}
	full := raw
	if !filepath.IsAbs(full) {
		full = filepath.Join(root, full)
	}
	full = filepath.Clean(full)

	allowed := append([]string{root}, rt.Settings.ExtraDirs...)
	ok := false
	for _, a := range allowed {
		if a == "" {
			continue
		}
		if within(full, a) {
			ok = true
			break
		}
	}
	if !ok {
		return "", fmt.Errorf("%w：%s（允许范围：%s）", ErrOutsideWorkspace, full, strings.Join(allowed, ", "))
	}
	if rt.Settings.Sandbox {
		if blockedBySandbox(full) {
			return "", fmt.Errorf("沙箱模式禁止访问该路径：%s（其中可能存放其它工具的凭据；可在 /sandbox off 或设置 sandbox=false 后重试）", full)
		}
	}
	return full, nil
}

func within(path, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func blockedBySandbox(full string) bool {
	if strings.HasSuffix(strings.ToLower(full), ".git-credentials") {
		return true
	}
	cands := []string{}
	if h := os.Getenv("XDG_CONFIG_HOME"); h != "" {
		cands = append(cands, h)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cands = append(cands, filepath.Join(home, ".config"))
		if appData := os.Getenv("APPDATA"); appData != "" {
			cands = append(cands, appData)
		}
		cands = append(cands, filepath.Join(home, "AppData", "Roaming"))
	}
	for _, c := range cands {
		if c != "" && within(full, c) {
			return true
		}
	}
	return false
}

// ReadFile 读取文件（行窗口）。返回带行号的文本，便于模型精确定位。
func (rt *Runtime) ReadFile(p string, start, end int) (string, error) {
	full, err := rt.ResolvePath(p)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", fmt.Errorf("%s 是目录，请用 list_dir", full)
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return fmt.Sprintf("（二进制文件，%d 字节，未读取内容。可用 bash + 系统工具查看）", len(b)), nil
	}
	content := string(b)
	// 统一成 \n 计算行号，返回时保留原样由模型决定
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	total := len(lines)

	if start < 1 {
		start = 1
	}
	if end < 1 || end > total {
		end = total
	}
	if start > total {
		return fmt.Sprintf("（共 %d 行，起始行 %d 超出范围）", total, start), nil
	}
	// 窗口过大时截断，并明确告知
	if end-start+1 > maxLines {
		end = start + maxLines - 1
	}
	var sb strings.Builder
	bytes := 0
	truncated := false
	for i := start - 1; i < end; i++ {
		line := lines[i]
		bytes += len(line) + 1
		if bytes > maxReadBytes {
			truncated = true
			break
		}
		fmt.Fprintf(&sb, "%6d\t%s\n", i+1, line)
	}
	if truncated || end < total {
		fmt.Fprintf(&sb, "…（共 %d 行，已显示 %d-%d；继续读请指定 start=%d）\n", total, start, end, end+1)
	}
	return sb.String(), nil
}

// WriteFile 创建或覆盖文件；覆盖前留 .bak（与旧版行为一致）。
// 追加模式下沿用文件既有的换行风格（吸收 agy 1.5.10 的 CRLF 修复：
// 混用换行会让后续多行编辑找不到目标内容）。
func (rt *Runtime) WriteFile(p, content string, appendMode bool) (string, error) {
	full, err := rt.ResolvePath(p)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	if existing, err := os.ReadFile(full); err == nil {
		_ = os.WriteFile(full+".bak", existing, 0o600)
		crlf := strings.Contains(string(existing), "\r\n")
		if appendMode && crlf && !strings.Contains(content, "\r\n") {
			content = strings.ReplaceAll(content, "\n", "\r\n")
		}
	}
	if appendMode {
		f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return "", err
		}
		defer f.Close()
		if _, err := f.WriteString(content); err != nil {
			return "", err
		}
		st, _ := f.Stat()
		size := int64(len(content))
		if st != nil {
			size = st.Size()
		}
		return fmt.Sprintf("已追加到 %s（本次 %d 字节，现 %d 字节）", full, len(content), size), nil
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("已写入 %s（%d 字节）", full, len(content)), nil
}

// EditFile 精确替换一段文本。
//
// 容错（吸收 agy 在 Windows 上的教训）：
//   - 若内容里有 CRLF，先把目标与内容都归一化再匹配，写回时恢复文件原换行
//   - 目标必须唯一（否则报错并给出出现次数），除非 replaceAll
func (rt *Runtime) EditFile(p, oldText, newText string, replaceAll bool) (string, error) {
	full, err := rt.ResolvePath(p)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	original := string(raw)
	crlf := strings.Contains(original, "\r\n")

	work := original
	oldW := oldText
	newW := newText
	if crlf {
		work = strings.ReplaceAll(original, "\r\n", "\n")
		oldW = strings.ReplaceAll(oldText, "\r\n", "\n")
		newW = strings.ReplaceAll(newText, "\r\n", "\n")
	}
	if oldW == "" {
		return "", fmt.Errorf("old_string 不能为空")
	}
	count := strings.Count(work, oldW)
	if count == 0 {
		// 常见失败：用户给了首行去缩进的片段。给出明确提示而非静默失败。
		// 判定方式：把两边都「逐行去首尾空白」后再比，能对上就是缩进问题。
		hint := ""
		if normalizeLines(work) == normalizeLines(oldW) || strings.Contains(normalizeLines(work), normalizeLines(oldW)) {
			hint = "（目标存在但缩进/行尾不一致：请逐字符复制 read_file 显示的内容，注意保留前导空格与制表符）"
		} else if trimmed := strings.TrimSpace(oldW); trimmed != oldW && strings.Contains(work, trimmed) {
			hint = "（目标存在但首尾空白不匹配，请带上完整前导空白）"
		}
		return "", fmt.Errorf("未找到目标内容%s。请先用 read_file 确认原文（注意缩进与换行）", hint)
	}
	if count > 1 && !replaceAll {
		return "", fmt.Errorf("目标内容出现 %d 次，不唯一。请提供更多上下文，或把 replace_all 设为 true", count)
	}
	var out string
	if replaceAll {
		out = strings.ReplaceAll(work, oldW, newW)
	} else {
		out = strings.Replace(work, oldW, newW, 1)
	}
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if out == original {
		return "内容无变化（替换结果与原文件一致）", nil
	}
	_ = os.WriteFile(full+".bak", raw, 0o600)
	if err := os.WriteFile(full, []byte(out), 0o644); err != nil {
		return "", err
	}
	replaced := 1
	if replaceAll {
		replaced = count
	}
	return fmt.Sprintf("已修改 %s（替换 %d 处，%d → %d 字节）", full, replaced, len(original), len(out)), nil
}

// MultiEdit 按顺序应用多处编辑（任一处失败则整体不写入，避免半改状态）。
func (rt *Runtime) MultiEdit(p string, edits []Edit) (string, error) {
	full, err := rt.ResolvePath(p)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	original := string(raw)
	crlf := strings.Contains(original, "\r\n")
	work := original
	if crlf {
		work = strings.ReplaceAll(work, "\r\n", "\n")
	}
	applied := 0
	for i, e := range edits {
		oldW := e.Old
		newW := e.New
		if crlf {
			oldW = strings.ReplaceAll(oldW, "\r\n", "\n")
			newW = strings.ReplaceAll(newW, "\r\n", "\n")
		}
		if oldW == "" {
			return "", fmt.Errorf("第 %d 处编辑 old_string 为空", i+1)
		}
		c := strings.Count(work, oldW)
		if c == 0 {
			return "", fmt.Errorf("第 %d 处编辑未找到目标内容，已放弃本次全部修改（文件未改动）", i+1)
		}
		if c > 1 && !e.ReplaceAll {
			return "", fmt.Errorf("第 %d 处编辑目标出现 %d 次，不唯一，已放弃本次全部修改", i+1, c)
		}
		if e.ReplaceAll {
			work = strings.ReplaceAll(work, oldW, newW)
		} else {
			work = strings.Replace(work, oldW, newW, 1)
		}
		applied++
	}
	if crlf {
		work = strings.ReplaceAll(work, "\n", "\r\n")
	}
	_ = os.WriteFile(full+".bak", raw, 0o600)
	if err := os.WriteFile(full, []byte(work), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("已修改 %s（%d 处编辑，%d → %d 字节）", full, applied, len(original), len(work)), nil
}

// normalizeLines 逐行去首尾空白并拼接，用于判断「只差缩进」的失败原因。
func normalizeLines(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, "\n")
}

// Edit 是一处编辑。
type Edit struct {
	Old        string `json:"old"`
	New        string `json:"new"`
	ReplaceAll bool   `json:"replaceAll"`
}

// ListDir 列目录（目录带 / 后缀）。
func (rt *Runtime) ListDir(p string) (string, error) {
	full, err := rt.ResolvePath(p)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n", full)
	n := 0
	for _, e := range entries {
		name := e.Name()
		suffix := ""
		if e.IsDir() {
			suffix = "/"
		}
		size := int64(0)
		if info, err := e.Info(); err == nil {
			size = info.Size()
		}
		if e.IsDir() {
			fmt.Fprintf(&sb, "  %s%s\n", name, suffix)
		} else {
			fmt.Fprintf(&sb, "  %s%s  (%d B)\n", name, suffix, size)
		}
		n++
		if n >= 500 {
			sb.WriteString("  …（超过 500 项已截断）\n")
			break
		}
	}
	if n == 0 {
		sb.WriteString("  （空目录）\n")
	}
	return sb.String(), nil
}

// WalkOptions 控制搜索范围。
type WalkOptions struct {
	Glob        string // 文件名 glob，如 *.go；空表示全部
	MaxResults  int
	IncludeDirs bool
	Hidden      bool
}

// Glob 按文件名模式查找（支持 ** 递归）。
func (rt *Runtime) Glob(p, pattern string) (string, error) {
	root, err := rt.ResolvePath(p)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(pattern) == "" {
		pattern = "*"
	}
	re, err := globRegex(pattern)
	if err != nil {
		return "", err
	}
	var hits []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if skipDir(d.Name()) && !rt.Settings.IncludeHiddenDirs {
				return filepath.SkipDir
			}
			return nil
		}
		if re.MatchString(rel) || re.MatchString(d.Name()) {
			hits = append(hits, rel)
		}
		if len(hits) >= 500 {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return "未找到匹配的文件：" + pattern, nil
	}
	sort.Strings(hits)
	return strings.Join(hits, "\n"), nil
}

// GrepMatch 是一条搜索命中。
type GrepMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Grep 在目录内按正则搜索文本内容。
func (rt *Runtime) Grep(p, pattern, glob string, contextLines, maxResults int) (string, error) {
	root, err := rt.ResolvePath(p)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(pattern) == "" {
		return "", fmt.Errorf("pattern 不能为空")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("正则无效：%w", err)
	}
	var globRe *regexp.Regexp
	if strings.TrimSpace(glob) != "" {
		globRe, err = globRegex(glob)
		if err != nil {
			return "", err
		}
	}
	if maxResults <= 0 {
		maxResults = 200
	}
	if contextLines < 0 {
		contextLines = 0
	}
	var sb strings.Builder
	count := 0
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDir(d.Name()) && !rt.Settings.IncludeHiddenDirs {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)
		if globRe != nil && !globRe.MatchString(relSlash) && !globRe.MatchString(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 4<<20 {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(b) {
			return nil
		}
		lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		for i, line := range lines {
			if !re.MatchString(line) {
				continue
			}
			lo := i - contextLines
			if lo < 0 {
				lo = 0
			}
			hi := i + contextLines
			if hi >= len(lines) {
				hi = len(lines) - 1
			}
			for j := lo; j <= hi; j++ {
				mark := " "
				if j == i {
					mark = ":"
				}
				fmt.Fprintf(&sb, "%s%s%d%s%s\n", relSlash, mark, j+1, mark, strings.TrimRight(lines[j], " \t"))
			}
			if contextLines > 0 {
				sb.WriteString("--\n")
			}
			count++
			if count >= maxResults {
				return filepath.SkipAll
			}
			if contextLines > 0 {
				break
			}
		}
		return nil
	})
	if count == 0 {
		return "未找到匹配项：" + pattern, nil
	}
	if count >= maxResults {
		fmt.Fprintf(&sb, "…（已达上限 %d 条，请缩小范围或加 glob）\n", maxResults)
	}
	return sb.String(), nil
}

// skipDir 是常见的重量级目录，默认不进入（可在设置里放开隐藏目录）。
func skipDir(name string) bool {
	switch name {
	case ".git", "node_modules", "dist", "build", ".venv", "venv", "__pycache__",
		".idea", ".vscode", "target", ".next", ".nuxt", "vendor", ".cache":
		return true
	}
	return strings.HasPrefix(name, ".")
}

func globRegex(pattern string) (*regexp.Regexp, error) {
	var sb strings.Builder
	sb.WriteString("(?i)^")
	p := filepath.ToSlash(pattern)
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch c {
		case '*':
			if i+1 < len(p) && p[i+1] == '*' {
				// ** 跨目录
				i++
				if i+1 < len(p) && p[i+1] == '/' {
					i++
					sb.WriteString("(?:.*/)?")
				} else {
					sb.WriteString(".*")
				}
			} else {
				sb.WriteString("[^/]*")
			}
		case '?':
			sb.WriteString("[^/]")
		case '.', '+', '(', ')', '|', '^', '$', '[', ']', '{', '}', '\\':
			sb.WriteString("\\" + string(c))
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteString("$")
	return regexp.Compile(sb.String())
}

// 让 json 在本文件被引用（供 Edit 结构体的 json tag 使用）。
var _ = json.Marshal
