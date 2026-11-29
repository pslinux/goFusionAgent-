// Package filereader 把「用户想看一眼的文件」变成前端可渲染的结构。
//
// 为什么单独成包（而不是写在 internal/api 里）：
//   - 解析逻辑有边界（zip 损坏、编码、超大行、合并单元格），必须能直接单测；
//   - api 层只负责鉴权、路径校验、审计与 JSON 外形，两者混在一起会让人
//     为了改一个解析分支去读 HTTP 代码。
//
// 能力边界（有意为之）：
//   - .xlsx / .docx 用标准库 archive/zip + encoding/xml 自己解析，不引入第三方库
//     （本项目 Go 端只有 go-pty / gorilla/websocket 两个直接依赖，保持这一点
//     能让离线构建与供应链审计都简单）。
//   - .doc / .xls / .ppt 是 90 年代的复合二进制格式，没有标准库支持，内置
//     预览不做——如实告诉用户「用外部应用打开」，而不是给他一屏乱码。
//   - .pdf 同理：内置渲染需要整套阅读器，走外部打开。
package filereader

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Kind 是前端用来选渲染器的类型标记（前端按它决定用 pre / markdown / table / img）。
const (
	KindText    = "text"    // 纯文本：txt / log / ini / env ...
	KindMarkdown = "markdown" // .md / .markdown
	KindCode    = "code"    // 源码 / 配置 / svg 源码
	KindCSV     = "csv"     // .csv / .tsv / .tab
	KindSheet   = "sheet"   // .xlsx
	KindDoc     = "doc"     // .docx
	KindImage   = "image"   // 光栅图片，前端用 /api/file/raw 取流
	KindBinary  = "binary"  // 二进制，无法预览
	KindTooBig  = "toobig"  // 超过预览上限
	KindLegacy  = "legacy"  // .doc / .xls / .ppt / .pdf 等：只能外部打开
)

// 默认上限。选值理由：
//   - 文本 1 MB：再大就不是「看一眼」，浏览器渲染也会卡；
//   - 表格 200 行 × 40 列：足够看清结构，再靠「外部打开」看全量；
//   - docx 200 段：同理。
const (
	DefaultMaxTextBytes = 1 << 20 // 1 MB
	DefaultMaxRows      = 200
	DefaultMaxCols      = 40
	DefaultMaxBlocks    = 400
	maxZipBytes         = 40 << 20 // 40 MB：再大的 office 文件不适合在线预览
)

// Options 是调用方（api 层）能调的旋钮；零值等价于默认值。
type Options struct {
	MaxTextBytes int
	MaxRows      int
	MaxCols      int
	MaxBlocks    int
}

func (o Options) withDefaults() Options {
	if o.MaxTextBytes <= 0 {
		o.MaxTextBytes = DefaultMaxTextBytes
	}
	if o.MaxRows <= 0 {
		o.MaxRows = DefaultMaxRows
	}
	if o.MaxCols <= 0 {
		o.MaxCols = DefaultMaxCols
	}
	if o.MaxBlocks <= 0 {
		o.MaxBlocks = DefaultMaxBlocks
	}
	return o
}

// Sheet 是一张工作表（.xlsx 里可以有多个）。
type Sheet struct {
	Name      string     `json:"name"`
	Rows      [][]string `json:"rows"`
	TotalRows int        `json:"totalRows"`
	TotalCols int        `json:"totalCols"`
	Truncated bool       `json:"truncated"`
}

// Block 是 docx 的一个段落 / 标题 / 表格。
type Block struct {
	Type  string     `json:"type"`            // "p" | "heading" | "table"
	Level int        `json:"level,omitempty"` // heading 级别 1~6
	Text  string     `json:"text,omitempty"`
	Rows  [][]string `json:"rows,omitempty"`
}

// Result 是预览结果。前端只看这个结构，不关心文件格式。
type Result struct {
	Kind      string  `json:"kind"`
	Ext       string  `json:"ext"`
	Language  string  `json:"language,omitempty"`
	Encoding  string  `json:"encoding,omitempty"`
	Content   string  `json:"content,omitempty"`
	Truncated bool    `json:"truncated"`
	Bytes     int64   `json:"bytes"`
	Lines     int     `json:"lines"`
	Sheets    []Sheet `json:"sheets,omitempty"`
	Blocks    []Block `json:"blocks,omitempty"`
	Rows      [][]string `json:"rows,omitempty"`
	Note      string  `json:"note,omitempty"`
}

// extKind 是「扩展名 → 渲染类型」的唯一真相。
var extKind = map[string]string{
	".md": KindMarkdown, ".markdown": KindMarkdown, ".mdown": KindMarkdown,
	".txt": KindText, ".text": KindText, ".log": KindText, ".ini": KindText,
	".cfg": KindText, ".conf": KindText, ".env": KindText, ".properties": KindText,
	".csv": KindCSV, ".tsv": KindCSV, ".tab": KindCSV,
	".xlsx": KindSheet,
	".docx": KindDoc,
	".png": KindImage, ".jpg": KindImage, ".jpeg": KindImage, ".gif": KindImage,
	".webp": KindImage, ".bmp": KindImage, ".ico": KindImage,
	// svg 当源码看：它可以是「带脚本的 HTML」，直接以 image/svg+xml 内联
	// 会在同源下变成可执行的 XSS 面（D-267）。
	".svg": KindCode,
	".doc": KindLegacy, ".xls": KindLegacy, ".ppt": KindLegacy,
	".pdf": KindLegacy,
}

// codeLang 只为前端高亮/标注用（本项目不做语法着色，只标语言名）。
var codeLang = map[string]string{
	".go": "Go", ".js": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript",
	".ts": "TypeScript", ".tsx": "TypeScript", ".jsx": "JavaScript",
	".vue": "Vue", ".py": "Python", ".java": "Java", ".kt": "Kotlin",
	".c": "C", ".h": "C", ".cc": "C++", ".cpp": "C++", ".hpp": "C++",
	".cs": "C#", ".rs": "Rust", ".rb": "Ruby", ".php": "PHP", ".swift": "Swift",
	".lua": "Lua", ".sh": "Shell", ".bash": "Shell", ".zsh": "Shell",
	".ps1": "PowerShell", ".bat": "Batch", ".cmd": "Batch",
	".sql": "SQL", ".json": "JSON", ".jsonc": "JSON", ".yaml": "YAML",
	".yml": "YAML", ".toml": "TOML", ".xml": "XML", ".html": "HTML",
	".htm": "HTML", ".css": "CSS", ".scss": "SCSS", ".less": "Less",
	".mdx": "Markdown", ".gradle": "Gradle", ".dockerfile": "Dockerfile",
	".mod": "Go", ".sum": "Go", ".gitignore": "Text", ".editorconfig": "Text",
}

// legacyNote 解释「为什么这个文件不能内置预览」，避免用户以为是坏了。
var legacyNote = map[string]string{
	".doc": "这是旧版 Word（.doc）二进制格式，没有标准库支持；请用「外部打开」或另存为 .docx",
	".xls": "这是旧版 Excel（.xls）二进制格式，没有标准库支持；请用「外部打开」或另存为 .xlsx",
	".ppt": "这是旧版 PowerPoint（.ppt）二进制格式；请用「外部打开」或另存为 .pptx",
	".pdf": "PDF 需要完整阅读器才能渲染；请用「外部打开」",
}

// KindFor 返回扩展名对应的渲染类型；未知扩展名按二进制处理（可能是 .exe）。
func KindFor(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if k, ok := extKind[ext]; ok {
		return k
	}
	// 源码 / 配置：codeLang 是「已知可当代码看」的扩展名清单，
	// 单独维护一份映射表容易和它漂移，所以直接以它为真相。
	if _, ok := codeLang[ext]; ok {
		return KindCode
	}
	// 无扩展名的常见文本文件（Makefile / Dockerfile / LICENSE）
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "makefile", "dockerfile", "license", "readme", "changelog", "procfile", "gemfile", "rakefile":
		return KindText
	}
	return KindBinary
}

// Preview 读取并解析文件。path 必须已由调用方校验为存在的普通文件。
func Preview(path string, opt Options) (*Result, error) {
	opt = opt.withDefaults()
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("这是一个目录，不是文件")
	}
	ext := strings.ToLower(filepath.Ext(path))
	kind := KindFor(path)
	res := &Result{Kind: kind, Ext: ext, Bytes: info.Size()}

	if kind == KindLegacy {
		res.Note = legacyNote[ext]
		if res.Note == "" {
			res.Note = "该格式不支持内置预览；请用「外部打开」"
		}
		return res, nil
	}
	if kind == KindImage {
		// 图片不需要读内容，前端用 /api/file/raw 直接取流。
		return res, nil
	}
	if kind == KindSheet || kind == KindDoc {
		if info.Size() > maxZipBytes {
			return nil, fmt.Errorf("文件 %.1f MB 超过在线预览上限（%d MB），请用「外部打开」",
				float64(info.Size())/(1<<20), maxZipBytes>>20)
		}
		if kind == KindSheet {
			sheets, err := parseXLSX(path, opt)
			if err != nil {
				// office 文件经常被加密或后缀名与实际格式不一致；把原因翻译出来，
				// 而不是只回一句 zip: not a valid zip file。
				return nil, explainOfficeErr(path, err)
			}
			res.Sheets = sheets
			return res, nil
		}
		blocks, err := parseDOCX(path, opt)
		if err != nil {
			return nil, explainOfficeErr(path, err)
		}
		res.Blocks = blocks
		return res, nil
	}

	// 其余都按文本读；二进制在这一步被识别出来。
	raw, truncated, err := readTextFile(path, opt.MaxTextBytes)
	if err != nil {
		return nil, err
	}
	if !looksText(raw) {
		res.Kind = KindBinary
		res.Note = "这是二进制文件，无法以文本预览；请用「外部打开」"
		return res, nil
	}
	res.Kind = kind
	res.Content = raw
	res.Truncated = truncated
	res.Lines = strings.Count(raw, "\n") + 1
	// 非 UTF-8（典型：Windows 上的 GBK 中文文本）不拒绝，但要如实标注：
	// 直接显示会看到一串方块，用户会以为文件坏了。
	if !utf8.ValidString(raw) {
		res.Encoding = "非 UTF-8（显示可能有乱码，建议用外部打开并以 GBK 打开）"
	} else {
		res.Encoding = "UTF-8"
	}
	if kind == KindCode {
		res.Language = codeLang[ext]
	}
	if kind == KindCSV {
		rows, more, note := parseCSV(raw, opt)
		res.Rows = rows
		res.Note = note
		res.Truncated = truncated || more
	}
	return res, nil
}

// readTextFile 读前 limit 字节；返回内容与是否被截断。
func readTextFile(path string, limit int) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	buf := make([]byte, limit)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", false, err
	}
	buf = buf[:n]
	truncated := false
	if m, _ := f.Read(make([]byte, 1)); m > 0 {
		truncated = true
	}
	// 截断位置落在多字节字符中间时，回退到上一个合法边界，避免末尾出现半个汉字。
	if truncated {
		for len(buf) > 0 && !utf8.Valid(buf) {
			buf = buf[:len(buf)-1]
		}
	}
	return string(buf), truncated, nil
}

// looksText 判断字节流是否像文本。
//
// 只看「前 8 KB 是否含 NUL」——这是 git 的判定方式，误报率足够低：
// 含 NUL 的几乎必然是二进制（exe/dll/图片/压缩包）；不含 NUL 的哪怕是 GBK
// 中文文本也应当按文本显示（编码问题单独标注，不能因为编码就把文件判死）。
func looksText(b string) bool {
	probe := b
	if len(probe) > 8192 {
		probe = probe[:8192]
	}
	return strings.IndexByte(probe, 0) < 0
}

// parseCSV 把 csv 文本切成二维表。
//
// 为什么不用 encoding/csv：它遇到未闭合引号时（真实 csv 里非常常见，尤其是
// 从 Excel 手工另存的）只有两个选择——报错，或者 LazyQuotes 硬吞。
// 报错等于什么都不给看；硬吞会把后续所有行合并成一个单元格，用户看到的
// 是一屏错位内容且毫无提示。这里自己按 RFC4180 的引号规则扫一遍：
// 引号能配对就按标准语义切，扫到文件尾还没配对上就退化按行切并明确告知。
func parseCSV(raw string, opt Options) ([][]string, bool, string) {
	rows, balanced := splitCSV(strings.ReplaceAll(raw, "\r\n", "\n"), opt.MaxRows)
	note := ""
	if !balanced {
		note = "CSV 里有未闭合的引号，已按逗号逐行切分显示（内容可能与原表格排版不同）"
	}
	if len(rows) >= opt.MaxRows {
		if note != "" {
			note += "；"
		}
		note += fmt.Sprintf("只显示前 %d 行", opt.MaxRows)
		return clipRows(rows, opt), true, note
	}
	return clipRows(rows, opt), false, note
}

// splitCSV 按 RFC4180 扫描；返回行与「引号是否全部配对」。
func splitCSV(s string, maxRows int) ([][]string, bool) {
	var (
		rows    [][]string
		row     []string
		field   strings.Builder
		inQuote bool
		started bool
	)
	flushField := func() {
		row = append(row, field.String())
		field.Reset()
	}
	flushRow := func() {
		flushField()
		rows = append(rows, row)
		row = nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '"' {
				// "" 是转义的双引号；单个 " 结束引用段
				if i+1 < len(s) && s[i+1] == '"' {
					field.WriteByte('"')
					i++
					continue
				}
				inQuote = false
				continue
			}
			field.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			if field.Len() == 0 {
				inQuote = true
				started = true
				continue
			}
			// 引号出现在非起始位置：当作普通字符（宽容处理）
			field.WriteByte(c)
		case ',':
			flushField()
			started = true
		case '\n':
			if !started && field.Len() == 0 && len(row) == 0 {
				continue // 跳过空行
			}
			flushRow()
			started = false
			if len(rows) >= maxRows {
				return rows, !inQuote
			}
		default:
			field.WriteByte(c)
			started = true
		}
	}
	if started || field.Len() > 0 || len(row) > 0 {
		flushRow()
	}
	return rows, !inQuote
}

func clipRows(rows [][]string, opt Options) [][]string {
	if len(rows) > opt.MaxRows {
		rows = rows[:opt.MaxRows]
	}
	for i, r := range rows {
		if len(r) > opt.MaxCols {
			rows[i] = r[:opt.MaxCols]
		}
	}
	return rows
}

// explainOfficeErr 把 zip/xml 的原始错误翻译成用户能行动的句子。
func explainOfficeErr(path string, err error) error {
	if errors.Is(err, zip.ErrFormat) || strings.Contains(err.Error(), "not a valid zip file") {
		return fmt.Errorf("%s 不是有效的 Office 文件（可能被加密、损坏，或后缀名与实际格式不一致）；请用「外部打开」", filepath.Base(path))
	}
	return fmt.Errorf("解析 %s 失败：%v；请用「外部打开」", filepath.Base(path), err)
}

// ---------- xlsx ----------

// parseXLSX 读 sharedStrings + workbook + 每张 worksheet。
//
// 只实现「看清表格」所需的最小集合：共享字符串、内联字符串、数字、布尔、公式结果。
// 不做的：样式/颜色/合并单元格/图表——预览不需要，做了也看不出重点。
func parseXLSX(path string, opt Options) ([]Sheet, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	shared, err := readSharedStrings(files["xl/sharedStrings.xml"])
	if err != nil {
		return nil, err
	}
	rels := readWorkbookRels(files["xl/_rels/workbook.xml.rels"])
	names := readSheetNames(files["xl/workbook.xml"], rels)
	if len(names) == 0 {
		// 有些生成器不写 workbook.xml 的 sheet 列表，退化按文件名排序。
		for name := range files {
			if strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".xml") {
				names = append(names, sheetRef{Name: strings.TrimSuffix(filepath.Base(name), ".xml"), Path: name})
			}
		}
	}
	if len(names) == 0 {
		return nil, errors.New("文件里没有找到任何工作表")
	}
	out := make([]Sheet, 0, len(names))
	for i, ref := range names {
		if i >= 8 { // 8 张表已远超「看一眼」的需要
			break
		}
		f := files[ref.Path]
		if f == nil {
			continue
		}
		rows, totalRows, totalCols, err := readWorksheet(f, shared, opt)
		if err != nil {
			return nil, err
		}
		out = append(out, Sheet{
			Name:      ref.Name,
			Rows:      rows,
			TotalRows: totalRows,
			TotalCols: totalCols,
			Truncated: totalRows > len(rows) || totalCols > maxColsIn(rows),
		})
	}
	return out, nil
}

type sheetRef struct {
	Name string
	Path string
}

// readSharedStrings 解析 xl/sharedStrings.xml。
// 一个 <si> 可能由多个 <r><t> 富文本片段组成，需要拼接。
func readSharedStrings(f *zip.File) ([]string, error) {
	if f == nil {
		return nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var out []string
	var cur strings.Builder
	inSI, inT := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				if inSI {
					inT = true
				}
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				inSI = false
				out = append(out, cur.String())
			}
		}
	}
	return out, nil
}

// readWorkbookRels 解析 xl/_rels/workbook.xml.rels：rId → 工作表真实路径。
func readWorkbookRels(f *zip.File) map[string]string {
	out := map[string]string{}
	if f == nil {
		return out
	}
	rc, err := f.Open()
	if err != nil {
		return out
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
			var id, target, typ string
			for _, a := range se.Attr {
				switch a.Name.Local {
				case "Id":
					id = a.Value
				case "Target":
					target = a.Value
				case "Type":
					typ = a.Value
				}
			}
			if id != "" && target != "" && strings.Contains(typ, "worksheet") {
				target = strings.TrimPrefix(target, "/")
				if !strings.HasPrefix(target, "xl/") {
					target = "xl/" + target
				}
				out[id] = target
			}
		}
	}
	return out
}

// readSheetNames 解析 xl/workbook.xml 的 <sheet name=... r:id=...>，按出现顺序。
func readSheetNames(f *zip.File, rels map[string]string) []sheetRef {
	if f == nil {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var out []sheetRef
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "sheet" {
			continue
		}
		var name, rid string
		for _, a := range se.Attr {
			// 注意：r:id 的 Name.Space 是完整的命名空间 URL（不是 "r"），
			// 只能按 Local 名判断；sheetId 的 Local 是 "sheetId"，不会误伤。
			switch {
			case a.Name.Local == "name":
				name = a.Value
			case a.Name.Local == "id":
				rid = a.Value
			}
		}
		p := rels[rid]
		if p == "" {
			continue
		}
		out = append(out, sheetRef{Name: name, Path: p})
	}
	return out
}

// readWorksheet 解析一张工作表，返回行、总行数与总列数。
func readWorksheet(f *zip.File, shared []string, opt Options) ([][]string, int, int, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, 0, 0, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var rows [][]string
	var row []string
	totalRows, maxCol, totalCol := 0, 0, 0
	var cellType, cellRef string
	var valBuf, inlineBuf strings.Builder
	inV, inIS, inT, inCell := false, false, false, false

	flushCell := func() {
		idx := colIndex(cellRef)
		if idx < 0 {
			idx = len(row)
		}
		txt := valBuf.String()
		if cellType == "s" {
			if n, err := strconv.Atoi(strings.TrimSpace(txt)); err == nil && n >= 0 && n < len(shared) {
				txt = shared[n]
			}
		} else if cellType == "inlineStr" {
			txt = inlineBuf.String()
		} else if cellType == "b" {
			if strings.TrimSpace(txt) == "1" {
				txt = "TRUE"
			} else {
				txt = "FALSE"
			}
		}
		if idx > totalCol {
			totalCol = idx
		}
		for len(row) <= idx {
			row = append(row, "")
		}
		row[idx] = txt
		valBuf.Reset()
		inlineBuf.Reset()
		inCell = false
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, 0, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row = nil
				totalRows++
			case "c":
				inCell = true
				cellType, cellRef = "", ""
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "t":
						cellType = a.Value
					case "r":
						cellRef = a.Value
					}
				}
			case "v":
				if inCell {
					inV = true
				}
			case "is":
				inIS = true
			case "t":
				if inIS {
					inT = true
				}
			}
		case xml.CharData:
			if inV {
				valBuf.Write(t)
			} else if inIS && inT {
				inlineBuf.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "t":
				inT = false
			case "is":
				inIS = false
			case "c":
				flushCell()
			case "row":
				if len(row) > 0 {
					if totalRows <= opt.MaxRows {
						if len(row) > opt.MaxCols {
							row = row[:opt.MaxCols]
						}
						rows = append(rows, row)
						if len(row) > maxCol {
							maxCol = len(row)
						}
					}
				}
			}
		}
	}
	return rows, totalRows, totalCol + 1, nil
}

func maxColsIn(rows [][]string) int {
	m := 0
	for _, r := range rows {
		if len(r) > m {
			m = len(r)
		}
	}
	return m
}

// colIndex 把 "AB12" 里的列部分转成 0 基下标；非法返回 -1。
func colIndex(ref string) int {
	col := 0
	seen := false
	for _, c := range ref {
		if c >= 'A' && c <= 'Z' {
			col = col*26 + int(c-'A'+1)
			seen = true
		} else if c >= 'a' && c <= 'z' {
			col = col*26 + int(c-'a'+1)
			seen = true
		} else {
			break
		}
	}
	if !seen {
		return -1
	}
	return col - 1
}

// ---------- docx ----------

// parseDOCX 把 word/document.xml 读成「标题 / 段落 / 表格」序列。
//
// 为什么不做完整 Word 排版：预览的目的是「看清内容」，样式（字号/颜色/图片）
// 交给 Word 自己打开看。这里的输出刚好能对应前端的三种块。
func parseDOCX(path string, opt Options) ([]Block, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var doc *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		return nil, errors.New("文件里没有 word/document.xml（可能不是 .docx）")
	}
	rc, err := doc.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var (
		blocks    []Block
		stack     []string
		para      *strings.Builder
		paraStyle string
		inText    bool
		table     [][]string
		row       []string
		cell      *strings.Builder
	)
	emit := func(b Block) {
		if len(blocks) < opt.MaxBlocks {
			blocks = append(blocks, b)
		}
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			stack = append(stack, name)
			switch name {
			case "p":
				para = &strings.Builder{}
				paraStyle = ""
			case "pStyle":
				// 只看 <w:p><w:pPr><w:pStyle w:val="Heading1"/>
				if len(stack) >= 2 && stack[len(stack)-2] == "pPr" {
					for _, a := range t.Attr {
						if a.Name.Local == "val" {
							paraStyle = a.Value
						}
					}
				}
			case "t":
				inText = true
			case "tab":
				if para != nil {
					para.WriteString("\t")
				}
			case "br":
				if para != nil {
					para.WriteString("\n")
				}
			case "tbl":
				table = [][]string{}
			case "tr":
				row = nil
			case "tc":
				cell = &strings.Builder{}
			}
		case xml.CharData:
			if inText && para != nil {
				para.Write(t)
			}
		case xml.EndElement:
			name := t.Name.Local
			switch name {
			case "t":
				inText = false
			case "p":
				if para != nil {
					text := strings.TrimRight(para.String(), "\n")
					if cell != nil {
						if cell.Len() > 0 {
							cell.WriteString("\n")
						}
						cell.WriteString(text)
					} else if strings.TrimSpace(text) != "" {
						emit(paragraphBlock(text, paraStyle))
					}
					para = nil
				}
			case "tc":
				if cell != nil {
					row = append(row, strings.TrimSpace(cell.String()))
					cell = nil
				}
			case "tr":
				if len(row) > 0 {
					table = append(table, row)
				}
			case "tbl":
				if len(table) > 0 {
					emit(Block{Type: "table", Rows: clipRows(table, opt)})
				}
				table = nil
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return blocks, nil
}

// paragraphBlock 根据样式判断是标题还是正文。
//
// Word 的标题样式有两种写法：`Heading1` 和本地化的 `1`（中文版 Word 写 "1"）。
// 两种都要认，否则中文文档里的标题会全变成正文。
func paragraphBlock(text, style string) Block {
	s := strings.ToLower(style)
	if s == "" {
		return Block{Type: "p", Text: text}
	}
	if strings.HasPrefix(s, "heading") {
		lv, _ := strconv.Atoi(strings.TrimPrefix(s, "heading"))
		if lv < 1 || lv > 6 {
			lv = 1
		}
		return Block{Type: "heading", Level: lv, Text: text}
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 6 {
		return Block{Type: "heading", Level: n, Text: text}
	}
	if strings.Contains(s, "title") {
		return Block{Type: "heading", Level: 1, Text: text}
	}
	return Block{Type: "p", Text: text}
}