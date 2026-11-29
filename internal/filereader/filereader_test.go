package filereader

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 写一个临时文件并返回路径。
func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("写临时文件失败：%v", err)
	}
	return p
}

func TestKindFor(t *testing.T) {
	cases := map[string]string{
		"a.md": KindMarkdown, "a.MARKDOWN": KindMarkdown,
		"a.txt": KindText, "a.log": KindText,
		"a.go": KindCode, "a.vue": KindCode, "a.svg": KindCode,
		"a.csv": KindCSV, "a.tsv": KindCSV,
		"a.xlsx": KindSheet, "a.docx": KindDoc,
		"a.png": KindImage, "a.JPG": KindImage,
		"a.doc": KindLegacy, "a.xls": KindLegacy, "a.pdf": KindLegacy,
		"a.exe": KindBinary, "a.zip": KindBinary,
		"Makefile": KindText, "Dockerfile": KindText,
	}
	for in, want := range cases {
		if got := KindFor(in); got != want {
			t.Errorf("KindFor(%q)=%q，期望 %q", in, got, want)
		}
	}
}

func TestPreviewMarkdown(t *testing.T) {
	p := writeTemp(t, "readme.md", "# 标题\n\n正文 **粗体**\n")
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if r.Kind != KindMarkdown {
		t.Errorf("kind=%q，期望 markdown", r.Kind)
	}
	if !strings.Contains(r.Content, "粗体") {
		t.Errorf("内容丢失：%q", r.Content)
	}
	if r.Lines != 4 && r.Lines != 3 {
		t.Logf("行数=%d（允许末尾换行带来的差异）", r.Lines)
	}
	if r.Bytes != int64(len("# 标题\n\n正文 **粗体**\n")) {
		t.Errorf("字节数=%d，与文件大小不一致", r.Bytes)
	}
	if r.Encoding != "UTF-8" {
		t.Errorf("编码标注=%q，期望 UTF-8", r.Encoding)
	}
}

// 用户真实会遇到的场景：Windows 上存的 GBK 中文 txt。
// 不能判成二进制（那样用户看不到任何内容），但必须标注编码。
func TestPreviewGBKTextIsStillText(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "gbk.txt")
	// "中文" 的 GBK 编码
	if err := os.WriteFile(p, []byte{0xD6, 0xD0, 0xCE, 0xC4, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if r.Kind != KindText {
		t.Fatalf("GBK 文本被判成 %q，期望 text", r.Kind)
	}
	if !strings.Contains(r.Encoding, "非 UTF-8") {
		t.Errorf("未标注非 UTF-8 编码：%q", r.Encoding)
	}
}

func TestPreviewBinaryDetected(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "blob.bin")
	if err := os.WriteFile(p, []byte{'M', 'Z', 0, 0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if r.Kind != KindBinary {
		t.Errorf("kind=%q，期望 binary", r.Kind)
	}
	if r.Content != "" {
		t.Errorf("二进制不该返回文本内容")
	}
	if r.Note == "" {
		t.Errorf("二进制必须给出可行动的说明")
	}
}

func TestPreviewLegacyFormatsExplainThemselves(t *testing.T) {
	for _, name := range []string{"old.doc", "old.xls", "paper.pdf"} {
		p := writeTemp(t, name, "whatever")
		r, err := Preview(p, Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.Kind != KindLegacy {
			t.Errorf("%s: kind=%q，期望 legacy", name, r.Kind)
		}
		if !strings.Contains(r.Note, "外部打开") {
			t.Errorf("%s: 说明里应引导外部打开，实际 %q", name, r.Note)
		}
	}
}

func TestPreviewTruncatesLargeText(t *testing.T) {
	big := strings.Repeat("0123456789\n", 1000) // 11 KB
	p := writeTemp(t, "big.txt", big)
	r, err := Preview(p, Options{MaxTextBytes: 1000})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if !r.Truncated {
		t.Error("应标记为已截断")
	}
	if len(r.Content) > 1000 {
		t.Errorf("内容 %d 字节，超过上限 1000", len(r.Content))
	}
	if r.Lines <= 0 {
		t.Error("行数必须可算")
	}
}

// 截断位置落在汉字中间时，不能留下半个字符（否则前端显示成 ）。
func TestPreviewTruncateKeepsUTF8Boundary(t *testing.T) {
	// 每个汉字 3 字节；限制 1000 字节必然切在第 333 个汉字之后一点点
	p := writeTemp(t, "cn.txt", strings.Repeat("中", 500))
	r, err := Preview(p, Options{MaxTextBytes: 1000})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if !r.Truncated {
		t.Fatal("应标记为已截断")
	}
	if strings.ContainsRune(r.Content, '\uFFFD') {
		t.Error("截断产生了半个汉字（U+FFFD）")
	}
}

func TestPreviewRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	if _, err := Preview(dir, Options{}); err == nil {
		t.Fatal("目录应返回错误")
	} else if !strings.Contains(err.Error(), "目录") {
		t.Errorf("错误信息应说明这是目录，实际 %v", err)
	}
}

func TestParseCSV(t *testing.T) {
	p := writeTemp(t, "a.csv", "name,age\n张,18\n李,20\n")
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if r.Kind != KindCSV {
		t.Fatalf("kind=%q", r.Kind)
	}
	if len(r.Rows) != 3 {
		t.Fatalf("行数=%d，期望 3（含表头）", len(r.Rows))
	}
	if r.Rows[1][0] != "张" {
		t.Errorf("单元格解析错误：%v", r.Rows[1])
	}
}

// csv 里未闭合引号是常态，不能整个文件报错。
func TestParseCSVBadQuotesStillShowsRows(t *testing.T) {
	p := writeTemp(t, "bad.csv", "a,\"b\nc,d\n")
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if len(r.Rows) == 0 {
		t.Fatal("格式不严格时也应退化为逐行切分并显示")
	}
	if r.Note == "" {
		t.Error("退化解析必须给出提示，否则用户以为文件内容就是这样")
	}
}

func TestParseCSVTruncatesRowsAndCols(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 50; i++ {
		sb.WriteString("a,b,c,d\n")
	}
	p := writeTemp(t, "many.csv", sb.String())
	r, err := Preview(p, Options{MaxRows: 10, MaxCols: 2})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if len(r.Rows) != 10 {
		t.Errorf("行数=%d，期望被截到 10", len(r.Rows))
	}
	if len(r.Rows[0]) != 2 {
		t.Errorf("列数=%d，期望被截到 2", len(r.Rows[0]))
	}
	if !r.Truncated {
		t.Error("应标记为已截断")
	}
}

// ---------- xlsx / docx：用最小合法包构造，不依赖第三方库 ----------

// makeZip 把 name→content 写成 zip，模拟 office 的 OOXML 容器。
func makeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

const xlsxWorkbook = `<?xml version="1.0"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
          xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets><sheet name="销售" sheetId="1" r:id="rId1"/></sheets>
</workbook>`

const xlsxRels = `<?xml version="1.0"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`

const xlsxShared = `<?xml version="1.0"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>产品</t></si><si><t>数量</t></si><si><t>键盘</t></si><si><r><t>鼠标</t></r></si>
</sst>`

const xlsxSheet = `<?xml version="1.0"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
    <row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><v>7</v></c></row>
    <row r="3"><c r="A3" t="s"><v>3</v></c><c r="B3" t="inlineStr"><is><t>内联</t></is></c><c r="C3" t="b"><v>1</v></c></row>
  </sheetData>
</worksheet>`

func TestPreviewXLSX(t *testing.T) {
	p := filepath.Join(t.TempDir(), "book.xlsx")
	makeZip(t, p, map[string]string{
		"xl/workbook.xml":          xlsxWorkbook,
		"xl/_rels/workbook.xml.rels": xlsxRels,
		"xl/sharedStrings.xml":     xlsxShared,
		"xl/worksheets/sheet1.xml": xlsxSheet,
	})
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if r.Kind != KindSheet {
		t.Fatalf("kind=%q，期望 sheet", r.Kind)
	}
	if len(r.Sheets) != 1 {
		t.Fatalf("工作表数=%d，期望 1", len(r.Sheets))
	}
	s := r.Sheets[0]
	if s.Name != "销售" {
		t.Errorf("表名=%q，期望 销售", s.Name)
	}
	if len(s.Rows) != 3 {
		t.Fatalf("行数=%d，期望 3", len(s.Rows))
	}
	if s.Rows[0][0] != "产品" || s.Rows[0][1] != "数量" {
		t.Errorf("共享字符串未解析：%v", s.Rows[0])
	}
	if s.Rows[1][1] != "7" {
		t.Errorf("数字单元格=%q，期望 7", s.Rows[1][1])
	}
	if s.Rows[2][1] != "内联" {
		t.Errorf("内联字符串=%q，期望 内联", s.Rows[2][1])
	}
	if s.Rows[2][2] != "TRUE" {
		t.Errorf("布尔单元格=%q，期望 TRUE", s.Rows[2][2])
	}
}

// 空单元格必须保留占位，否则列会整体左移（真实表格最常见的错位来源）。
func TestXLSXKeepsEmptyCellPositions(t *testing.T) {
	sheet := `<?xml version="1.0"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData><row r="1"><c r="A1"><v>1</v></c><c r="C1"><v>3</v></c></row></sheetData>
</worksheet>`
	p := filepath.Join(t.TempDir(), "gap.xlsx")
	makeZip(t, p, map[string]string{
		"xl/workbook.xml":          xlsxWorkbook,
		"xl/_rels/workbook.xml.rels": xlsxRels,
		"xl/worksheets/sheet1.xml": sheet,
	})
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	row := r.Sheets[0].Rows[0]
	if len(row) != 3 {
		t.Fatalf("列数=%d，期望 3（B 列必须留空占位）", len(row))
	}
	if row[1] != "" || row[2] != "3" {
		t.Errorf("列位置错位：%v", row)
	}
}

func TestXLSXTruncatesRows(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for i := 1; i <= 30; i++ {
		sb.WriteString(`<row r="` + itoa(i) + `"><c r="A` + itoa(i) + `"><v>` + itoa(i) + `</v></c></row>`)
	}
	sb.WriteString(`</sheetData></worksheet>`)
	p := filepath.Join(t.TempDir(), "long.xlsx")
	makeZip(t, p, map[string]string{
		"xl/workbook.xml":          xlsxWorkbook,
		"xl/_rels/workbook.xml.rels": xlsxRels,
		"xl/worksheets/sheet1.xml": sb.String(),
	})
	r, err := Preview(p, Options{MaxRows: 5})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	s := r.Sheets[0]
	if len(s.Rows) != 5 {
		t.Errorf("返回 %d 行，期望 5", len(s.Rows))
	}
	if s.TotalRows != 30 {
		t.Errorf("总行数=%d，期望 30（用于提示还有更多）", s.TotalRows)
	}
	if !s.Truncated {
		t.Error("应标记已截断")
	}
}

const docxDoc = `<?xml version="1.0"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>第一章</w:t></w:r></w:p>
    <w:p><w:r><w:t>正文第一段</w:t></w:r><w:r><w:t>，续写。</w:t></w:r></w:p>
    <w:p><w:pPr><w:pStyle w:val="2"/></w:pPr><w:r><w:t>中文版标题二</w:t></w:r></w:p>
    <w:tbl>
      <w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc></w:tr>
      <w:tr><w:tc><w:p><w:r><w:t>1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2</w:t></w:r></w:p></w:tc></w:tr>
    </w:tbl>
    <w:p><w:r><w:t></w:t></w:r></w:p>
  </w:body>
</w:document>`

func TestPreviewDOCX(t *testing.T) {
	p := filepath.Join(t.TempDir(), "doc.docx")
	makeZip(t, p, map[string]string{"word/document.xml": docxDoc})
	r, err := Preview(p, Options{})
	if err != nil {
		t.Fatalf("Preview 失败：%v", err)
	}
	if r.Kind != KindDoc {
		t.Fatalf("kind=%q，期望 doc", r.Kind)
	}
	if len(r.Blocks) != 4 {
		t.Fatalf("块数=%d，期望 4（标题+段落+中文标题+表格），实际 %+v", len(r.Blocks), r.Blocks)
	}
	if r.Blocks[0].Type != "heading" || r.Blocks[0].Level != 1 || r.Blocks[0].Text != "第一章" {
		t.Errorf("Heading1 解析错误：%+v", r.Blocks[0])
	}
	if r.Blocks[1].Type != "p" || r.Blocks[1].Text != "正文第一段，续写。" {
		t.Errorf("段落拼接错误：%+v", r.Blocks[1])
	}
	if r.Blocks[2].Type != "heading" || r.Blocks[2].Level != 2 {
		t.Errorf("中文版标题样式未识别：%+v", r.Blocks[2])
	}
	if r.Blocks[3].Type != "table" || len(r.Blocks[3].Rows) != 2 {
		t.Errorf("表格解析错误：%+v", r.Blocks[3])
	}
	if r.Blocks[3].Rows[1][0] != "1" {
		t.Errorf("表格单元格错误：%+v", r.Blocks[3].Rows)
	}
}

// 中文版 Word 把标题样式写成 "1"/"2"，不认就等于把标题当正文。
func TestDOCXChineseHeadingStyle(t *testing.T) {
	if b := paragraphBlock("标题", "2"); b.Type != "heading" || b.Level != 2 {
		t.Errorf("样式 \"2\" 应识别为二级标题，实际 %+v", b)
	}
	if b := paragraphBlock("标题", "Title"); b.Type != "heading" || b.Level != 1 {
		t.Errorf("Title 应识别为一级标题，实际 %+v", b)
	}
	if b := paragraphBlock("正文", ""); b.Type != "p" {
		t.Errorf("无样式应为段落，实际 %+v", b)
	}
}

// 损坏/改名的 office 文件必须给出可行动的错误，而不是裸的 zip 错误。
func TestOfficeErrorIsActionable(t *testing.T) {
	p := writeTemp(t, "fake.xlsx", "this is not a zip")
	_, err := Preview(p, Options{})
	if err == nil {
		t.Fatal("非法 xlsx 应报错")
	}
	if !strings.Contains(err.Error(), "外部打开") {
		t.Errorf("错误应引导外部打开，实际 %v", err)
	}
	if strings.Contains(err.Error(), "zip: not a valid zip file") {
		t.Errorf("不应直接暴露 zip 原始错误：%v", err)
	}
}

// colIndex 是表格错位的根源，单独覆盖。
func TestColIndex(t *testing.T) {
	cases := map[string]int{
		"A1": 0, "B2": 1, "Z9": 25, "AA1": 26, "AB3": 27, "": -1, "12": -1,
	}
	for in, want := range cases {
		if got := colIndex(in); got != want {
			t.Errorf("colIndex(%q)=%d，期望 %d", in, got, want)
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}