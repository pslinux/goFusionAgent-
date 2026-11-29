package terminal

import (
	"strconv"
	"strings"
)

// VT 屏幕回放器：把终端字节流「回放」到一块虚拟屏幕，最后取出屏幕内容。
//
// 为什么必须这么做（真实踩坑）：
//
//	OpenCode / Claude Code / Codex 这类 TUI 不是「打印一段文字」，
//	而是用光标定位（CSI H/f）、清行（CSI K）、局部重绘（spinner、进度条）
//	在屏幕上**反复覆盖**。如果按线性文本流清洗（只删控制序列），
//	所有画面会被拼成一行乱码，例如实测得到的：
//	    "  [no test files]okbot1.711sconfig  [no test files]? dmain ..."
//	—— 这根本不是「输出混乱」，是「模型错了」。
//
// 第二层踩坑（v2.9.1 修）：只做「无限画布」的回放仍然乱。
// 实测 OpenCode 在 108×57 的终端里会：
//   - 先按更宽的尺寸画一帧（CSI H 出现过 col=251），
//   - 再发 `CSI ?1049h` 切到**交替屏幕**，
//   - 之后所有重绘都在那张 108×57 的「新屏」上。
//
// 若回放器不认 `?1049h`、也不限制列宽/行数，早期超宽帧就永远赖在第 0~5 行，
// 与后来的小屏帧叠在一起 —— 用户看到的正是「输出混乱」。
// 真实终端里那些帧早被「切屏 / 硬换行 / 向上滚动」冲走了。
//
// 所以本实现的关键约束：
//
//	列宽硬换行（= 真实 cols）、写满即向上滚（= 真实 rows）、
//	`?1049h/l` 切换主/交替缓冲、CJK 双宽按 2 列占位。
//
// 不追求完整 VT100（不做滚动区域、不做字符集切换、不做双向文本），
// 因为终端预览只需要「看清最后这一屏长什么样」。

// vtScreen 是「一块屏幕 + 一块滚动历史」。
type vtScreen struct {
	// 主缓冲与交替缓冲（TUI 用 1049 切屏）
	main, alt *vtBuffer
	cur       *vtBuffer
	// 默认尺寸（= 真实终端），供 1049h 新建缓冲时复用
	cols, height int
	// 是否用过交替屏幕（用过就只输出交替屏内容，与真实终端一致）
	usedAlt bool
}

func newVTScreen(cols, height int) *vtScreen {
	if cols <= 0 {
		cols = 200
	}
	if cols > 500 {
		cols = 500
	}
	if height < 0 {
		height = 0
	}
	if height > 500 {
		height = 500
	}
	s := &vtScreen{cols: cols, height: height}
	s.main = newVTBuffer(cols, height)
	s.cur = s.main
	return s
}

// vtBuffer 是一块字符网格 + 向上滚出的历史行。
type vtBuffer struct {
	rows [][]rune
	// 光标（0 基）
	cy, cx int
	// 单行上限（= cols）：超出则硬换行
	maxCols int
	// 可视行数（= rows）；0 表示不限（不滚动）
	height int
	// 滚出可视区的历史行（最近的部分）
	scroll []string
	// 行数上限：防止异常输入把内存吃光
	maxRows int
	// 保存的光标（ESC 7 / ESC 8）
	savedY, savedX int
}

func newVTBuffer(cols, height int) *vtBuffer {
	return &vtBuffer{rows: make([][]rune, 0, 64), maxCols: cols, height: height, maxRows: 20000}
}

// ensure 保证 (row, col) 存在（按需扩行、扩列）。
func (b *vtBuffer) ensure(row, col int) {
	for len(b.rows) <= row && len(b.rows) < b.maxRows {
		b.rows = append(b.rows, nil)
	}
	if row >= len(b.rows) {
		row = len(b.rows) - 1
	}
	if row < 0 {
		return
	}
	if col >= len(b.rows[row]) && col < b.maxCols {
		grown := make([]rune, col+1)
		copy(grown, b.rows[row])
		for i := len(b.rows[row]); i <= col; i++ {
			grown[i] = ' '
		}
		b.rows[row] = grown
	}
}

// put 在光标处写一个字符并前进；CJK 等双宽字符占两列。
func (b *vtBuffer) put(r rune) {
	w := runeWidth(r)
	if b.cx+w > b.maxCols {
		// 超宽：硬换行（真实终端行为），而不是让一行无限增长
		b.cx = 0
		b.lineFeed()
	}
	// 先按「宽度」扩展，否则双宽字符的第二列不会被创建，
	// renderRow 跳过占位符后中文之间会多出空格（实测 "中 文 字 符"）。
	b.ensure(b.cy, b.cx+w-1)
	if b.cy < len(b.rows) {
		row := b.rows[b.cy]
		if b.cx < len(row) {
			row[b.cx] = r
		}
		if w == 2 && b.cx+1 < len(row) {
			row[b.cx+1] = 0 // 占位，渲染时丢弃
		}
	}
	b.cx += w
}

// lineFeed 下移一行；到底部则向上滚动（最早的行走进 scroll）。
func (b *vtBuffer) lineFeed() {
	b.cy++
	if b.height > 0 && b.cy >= b.height {
		// 滚出可视区：把第 0 行搬到历史
		if len(b.rows) > 0 {
			b.scroll = append(b.scroll, renderRow(b.rows[0]))
			if len(b.scroll) > b.maxRows {
				b.scroll = b.scroll[len(b.scroll)-b.maxRows:]
			}
			b.rows = b.rows[1:]
		}
		b.cy--
	}
	if b.cy >= b.maxRows {
		b.cy = b.maxRows - 1
	}
	b.ensure(b.cy, 0)
}

// newline 换行。
//
// 终端语义：`\n`（LF）是「下移一行」，严格 VT100 里**不回到列 0**；
// 但现实中所有 shell/程序都发 `\r\n`（CRLF）来换行。
// 这里的取舍：只收到 `\n` 时**也回到列 0**，因为
//   - 若保持列，纯 `\n` 输出会逐行右移（实测得到 "line one\n        line two"
//     这种阶梯状乱码，用户看到的就是「输出混乱」）；
//   - 收 `\r\n` 时 `\r` 已经把列清 0，行为不变。
func (b *vtBuffer) newline() {
	b.cx = 0
	b.lineFeed()
}

// eraseLine 按 mode 擦行：0=光标到行尾 1=行首到光标 2=整行
func (b *vtBuffer) eraseLine(mode int) {
	if b.cy < 0 || b.cy >= len(b.rows) {
		return
	}
	row := b.rows[b.cy]
	switch mode {
	case 0:
		for i := b.cx; i < len(row); i++ {
			row[i] = ' '
		}
	case 1:
		for i := 0; i <= b.cx && i < len(row); i++ {
			row[i] = ' '
		}
	case 2:
		for i := range row {
			row[i] = ' '
		}
	}
}

// eraseScreen 按 mode 擦屏：0=光标到屏尾 1=屏首到光标 2/3=全屏
func (b *vtBuffer) eraseScreen(mode int) {
	switch mode {
	case 2, 3:
		b.rows = b.rows[:0]
		b.cy, b.cx = 0, 0
	case 0:
		b.eraseLine(0)
		if b.cy+1 < len(b.rows) {
			b.rows = b.rows[:b.cy+1]
		}
	case 1:
		b.eraseLine(1)
		for i := 0; i < b.cy && i < len(b.rows); i++ {
			b.rows[i] = nil
		}
	}
}

// renderRow 把一行网格渲染成字符串（丢占位符、去行尾空格）。
func renderRow(row []rune) string {
	if len(row) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(row))
	for _, r := range row {
		if r == 0 {
			continue // 双宽字符的占位
		}
		sb.WriteRune(r)
	}
	return strings.TrimRight(sb.String(), " \t")
}

// text 取出屏幕内容：历史 + 当前视口，去行尾空格、折叠多余空行、去共同前导缩进。
func (b *vtBuffer) text() string {
	out := make([]string, 0, len(b.scroll)+len(b.rows))
	out = append(out, b.scroll...)
	for _, row := range b.rows {
		out = append(out, renderRow(row))
	}
	// 折叠连续空行（TUI 常留大片空白）
	trimmed := make([]string, 0, len(out))
	blank := 0
	for _, line := range out {
		if strings.TrimSpace(line) == "" {
			blank++
			if blank > 2 {
				continue
			}
		} else {
			blank = 0
		}
		trimmed = append(trimmed, line)
	}
	// 去尾部空行（TUI 常留很多空白）
	for len(trimmed) > 0 && strings.TrimSpace(trimmed[len(trimmed)-1]) == "" {
		trimmed = trimmed[:len(trimmed)-1]
	}
	// 去头部空行（清屏残留）
	for len(trimmed) > 0 && strings.TrimSpace(trimmed[0]) == "" {
		trimmed = trimmed[1:]
	}
	trimmed = dedent(trimmed)
	return strings.Join(trimmed, "\n")
}

// dedent 去掉所有行**共同**的前导缩进。
//
// 为什么需要（真实观感问题）：OpenCode / Claude Code 这类 TUI 会把内容
// 在宽终端里**居中**绘制，于是每一行前面都有几十个空格。
// 原样显示到窄预览面板里，用户看到的是「一大片空白 + 零散文字」。
//
// 只去掉「所有非空行都有的」那部分缩进：相对位置（ASCII art、表格对齐）
// 完全不变，只是整体左移贴边。
func dedent(lines []string) []string {
	min := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := 0
		for _, r := range l {
			if r == ' ' {
				n++
				continue
			}
			break
		}
		if min < 0 || n < min {
			min = n
		}
	}
	if min <= 0 {
		return lines
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if len(l) >= min {
			out[i] = l[min:]
		} else {
			out[i] = strings.TrimLeft(l, " ")
		}
	}
	return out
}

// PlayVT 把原始字节流回放到虚拟屏幕，返回「终端最终显示的样子」。
//
// 不限尺寸（等价于「无限长的宽终端」），只适合测试与兜底；
// 真实预览请用 PlayVTSize 传入会话的 cols/rows。
func PlayVT(raw string) string {
	return PlayVTSize(raw, 0, 0)
}

// PlayVTSize 按真实终端尺寸回放（cols/rows <=0 表示不限）。
//
// 传入真实尺寸是「不混乱」的关键：TUI 的早宽帧会被硬换行与滚动自然冲走，
// 最终只剩当前这一屏 —— 与用户在终端里看到的完全一致。
func PlayVTSize(raw string, cols, rows int) string {
	if raw == "" {
		return ""
	}
	s := newVTScreen(cols, rows)
	rs := []rune(raw)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch r {
		case '\x1b':
			n := s.handleEscape(rs, i)
			if n > 0 {
				i += n
			}
		case '\n':
			s.cur.newline()
		case '\r':
			s.cur.cx = 0
		case '\b':
			if s.cur.cx > 0 {
				s.cur.cx--
			}
		case '\t':
			// 跳到下一个 8 的倍数（至少前进 1）
			next := (s.cur.cx/8 + 1) * 8
			for s.cur.cx < next {
				s.cur.put(' ')
			}
		case '\x07': // BEL，忽略
		default:
			if r < 0x20 {
				continue // 其它控制字符丢弃
			}
			s.cur.put(r)
		}
	}
	return s.cur.text()
}

// handleEscape 处理 i 位置的 ESC，返回需要额外跳过的字符数。
func (s *vtScreen) handleEscape(rs []rune, i int) int {
	if i+1 >= len(rs) {
		return 0
	}
	switch rs[i+1] {
	case '[': // CSI：ESC [ params final
		j := i + 2
		for j < len(rs) && !isCSIFinal(rs[j]) {
			j++
		}
		if j >= len(rs) {
			return len(rs) - i - 1
		}
		s.applyCSI(string(rs[i+2:j]), rs[j])
		return j - i
	case ']': // OSC：ESC ] ... BEL 或 ESC \
		j := i + 2
		for j < len(rs) {
			if rs[j] == '\x07' {
				return j - i
			}
			if rs[j] == '\x1b' && j+1 < len(rs) && rs[j+1] == '\\' {
				return j + 1 - i
			}
			j++
		}
		return len(rs) - i - 1
	case '(', ')', '*', '+': // 字符集选择：ESC ( X
		if i+2 < len(rs) {
			return 2
		}
		return 1
	case '=', '>': // 键盘模式
		return 1
	case 'M': // 反向索引（上滚一行）
		if s.cur.cy > 0 {
			s.cur.cy--
		}
		return 1
	case 'D': // 索引（下移一行）
		s.cur.lineFeed()
		return 1
	case 'E': // 下一行行首
		s.cur.cx = 0
		s.cur.lineFeed()
		return 1
	case '7': // 保存光标
		s.cur.savedY, s.cur.savedX = s.cur.cy, s.cur.cx
		return 1
	case '8': // 恢复光标
		s.cur.cy, s.cur.cx = s.cur.savedY, s.cur.savedX
		s.cur.ensure(s.cur.cy, 0)
		return 1
	case '\\': // ST
		return 1
	}
	return 1
}

func isCSIFinal(r rune) bool {
	return r >= 0x40 && r <= 0x7e
}

// applyCSI 处理 CSI：params 是分号分隔（可能带 ? > < = 前缀）。
func (s *vtScreen) applyCSI(params string, final rune) {
	b := s.cur
	// 私有前缀（? > < =）需要单独判断：1049/47/1047 是切屏，其它只影响模式
	private := byte(0)
	if len(params) > 0 && (params[0] == '?' || params[0] == '>' || params[0] == '<' || params[0] == '=') {
		private = params[0]
	}
	clean := params
	for len(clean) > 0 && (clean[0] == '?' || clean[0] == '>' || clean[0] == '<' || clean[0] == '=') {
		clean = clean[1:]
	}
	nums := parseCSI(clean)

	switch final {
	case 'H', 'f': // 光标定位 row;col（1 基）
		row, col := 1, 1
		if len(nums) > 0 && nums[0] > 0 {
			row = nums[0]
		}
		if len(nums) > 1 && nums[1] > 0 {
			col = nums[1]
		}
		b.cy = clampInt(row-1, 0, b.maxRows-1)
		b.cx = clampInt(col-1, 0, b.maxCols-1)
		b.ensure(b.cy, 0)
	case 'A': // 上移
		b.cy = clampInt(b.cy-csiN(nums, 1), 0, b.maxRows-1)
	case 'B': // 下移
		b.cy = clampInt(b.cy+csiN(nums, 1), 0, b.maxRows-1)
		b.ensure(b.cy, 0)
	case 'C': // 右移
		b.cx = clampInt(b.cx+csiN(nums, 1), 0, b.maxCols-1)
	case 'D': // 左移
		b.cx = clampInt(b.cx-csiN(nums, 1), 0, b.maxCols-1)
	case 'E': // 下移并回到行首
		b.cy = clampInt(b.cy+csiN(nums, 1), 0, b.maxRows-1)
		b.cx = 0
		b.ensure(b.cy, 0)
	case 'F': // 上移并回到行首
		b.cy = clampInt(b.cy-csiN(nums, 1), 0, b.maxRows-1)
		b.cx = 0
	case 'G', '`': // 列定位（1 基）
		b.cx = clampInt(csiN(nums, 1)-1, 0, b.maxCols-1)
	case 'd': // 行定位（1 基）
		b.cy = clampInt(csiN(nums, 1)-1, 0, b.maxRows-1)
		b.ensure(b.cy, 0)
	case 'K': // 擦行
		b.eraseLine(csiN(nums, 0))
	case 'J': // 擦屏
		b.eraseScreen(csiN(nums, 0))
	case 'X': // 擦字符（用空格覆盖，不移光标）
		n := csiN(nums, 1)
		for k := 0; k < n; k++ {
			b.ensure(b.cy, b.cx+k)
			if b.cx+k < len(b.rows[b.cy]) {
				b.rows[b.cy][b.cx+k] = ' '
			}
		}
	case 'P': // 删除字符：把后面内容左移
		n := csiN(nums, 1)
		if b.cy < len(b.rows) {
			row := b.rows[b.cy]
			for k := 0; k < n && b.cx < len(row); k++ {
				row = append(row[:b.cx], row[b.cx+1:]...)
			}
			b.rows[b.cy] = row
		}
	case '@': // 插入字符：把后面内容右移
		n := csiN(nums, 1)
		if b.cy < len(b.rows) {
			row := b.rows[b.cy]
			if b.cx > len(row) {
				n = 0
			}
			for k := 0; k < n && b.cx < len(row); k++ {
				row = append(row[:b.cx], append([]rune{' '}, row[b.cx:]...)...)
			}
			b.rows[b.cy] = row
		}
	case 'L': // 插入行
		n := csiN(nums, 1)
		for k := 0; k < n && b.cy < len(b.rows); k++ {
			b.rows = append(b.rows, nil)
			copy(b.rows[b.cy+1:], b.rows[b.cy:])
			b.rows[b.cy] = nil
		}
	case 'M': // 删除行
		n := csiN(nums, 1)
		for k := 0; k < n && b.cy < len(b.rows); k++ {
			b.rows = append(b.rows[:b.cy], b.rows[b.cy+1:]...)
		}
	case 'S': // 向上滚动 n 行
		n := csiN(nums, 1)
		for k := 0; k < n; k++ {
			if len(b.rows) > 0 {
				b.scroll = append(b.scroll, renderRow(b.rows[0]))
				b.rows = b.rows[1:]
			}
		}
	case 'T': // 向下滚动 n 行
		n := csiN(nums, 1)
		for k := 0; k < n; k++ {
			b.rows = append([][]rune{nil}, b.rows...)
		}
	case 'h', 'l': // 模式设置/重置：只有切屏需要真正处理
		if private == '?' && len(nums) > 0 {
			for _, n := range nums {
				switch n {
				case 1049, 1047, 47: // 交替屏幕
					if final == 'h' {
						s.enterAlt()
					} else {
						s.exitAlt()
					}
				}
			}
		}
	case 'm', 'q', 'r', 'n', 't', 'g', 's', 'u':
		// 颜色/字符属性/滚动区域/查询：预览不需要，忽略
	default:
		// 未知 CSI 一律忽略（不把参数泄漏成可见字符）
	}
}

// enterAlt 切到交替屏幕（`CSI ?1049h`）。
//
// 真实终端切屏时会新建一张**空的同尺寸屏**；TUI 之后所有重绘都在这张屏上。
// 不认这个序列，早期帧就会与后面的帧叠在一起（实测「输出混乱」的根因）。
func (s *vtScreen) enterAlt() {
	if !s.usedAlt {
		s.usedAlt = true
	}
	if s.alt == nil {
		s.alt = newVTBuffer(s.cols, s.height)
	}
	// 每次进入都应该是干净的（真实终端会清屏）
	s.alt = newVTBuffer(s.cols, s.height)
	s.cur = s.alt
}

// exitAlt 退出交替屏幕（`CSI ?1049l`），回到主缓冲。
func (s *vtScreen) exitAlt() {
	if s.alt == nil {
		return
	}
	// 交替屏内容搬到历史：真实终端里退出后这些内容就消失了，
	// 但预览里保留能帮用户看到「刚才那一屏」。
	if txt := s.alt.text(); strings.TrimSpace(txt) != "" {
		if strings.TrimSpace(s.main.text()) != "" {
			s.main.scroll = append(s.main.scroll, "")
		}
		s.main.scroll = append(s.main.scroll, strings.Split(txt, "\n")...)
	}
	s.cur = s.main
}

func parseCSI(s string) []int {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ";")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			out = append(out, 0)
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			out = append(out, 0)
			continue
		}
		out = append(out, n)
	}
	return out
}

func csiN(nums []int, def int) int {
	if len(nums) > 0 && nums[0] > 0 {
		return nums[0]
	}
	return def
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// runeWidth 返回字符占几列（CJK / 全角 / emoji 占 2 列）。
//
// 为什么必须区分：中文项目里的 TUI 边框、表格是「按列对齐」的，
// 若把「中」当 1 列，后续所有内容都会左移、竖线错位。
func runeWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r < 0x20:
		return 0
	case r < 0x7f:
		return 1
	case r >= 0x1100 && r <= 0x115f, // 韩文字母
		r >= 0x2e80 && r <= 0x303e,   // CJK 部首、标点
		r >= 0x3041 && r <= 0x33ff,   // 假名、CJK 兼容
		r >= 0x3400 && r <= 0x4dbf,   // CJK 扩展 A
		r >= 0x4e00 && r <= 0x9fff,   // CJK 统一表意
		r >= 0xa000 && r <= 0xa4cf,   // 彝文
		r >= 0xa960 && r <= 0xa97f,   // 韩文扩展 A
		r >= 0xac00 && r <= 0xd7a3,   // 韩文音节
		r >= 0xf900 && r <= 0xfaff,   // CJK 兼容表意
		r >= 0xfe10 && r <= 0xfe19,   // 竖排标点
		r >= 0xfe30 && r <= 0xfe6f,   // CJK 兼容形式
		r >= 0xff00 && r <= 0xff60,   // 全角 ASCII
		r >= 0xffe0 && r <= 0xffe6,   // 全角符号
		r >= 0x1f300 && r <= 0x1f64f, // emoji
		r >= 0x1f900 && r <= 0x1f9ff,
		r >= 0x20000 && r <= 0x3fffd: // CJK 扩展 B+
		return 2
	}
	return 1
}
