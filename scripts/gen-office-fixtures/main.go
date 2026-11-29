// 生成 e2e 用的 office 样本文件（xlsx / docx）。
//
// 为什么不手工塞二进制：仓库里躺一堆无法阅读的二进制没人敢改。
// 这里用最小合法 OOXML 现场生成，样本的「内容是什么」写在源码里，一目了然。
//
// 用法：go run ./scripts/gen-office-fixtures
package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
)

const xlsxWorkbook = `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
          xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets><sheet name="销售" sheetId="1" r:id="rId1"/></sheets>
</workbook>`

const xlsxRels = `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`

const xlsxShared = `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>产品</t></si><si><t>数量</t></si><si><t>单价</t></si>
  <si><t>键盘</t></si><si><t>鼠标</t></si>
</sst>`

// 三行数据：表头 + 两行；第 3 行故意留空 B 列，验证「空单元格不错位」。
const xlsxSheet = `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c></row>
    <row r="2"><c r="A2" t="s"><v>3</v></c><c r="B2"><v>7</v></c><c r="C2"><v>199</v></c></row>
    <row r="3"><c r="A3" t="s"><v>4</v></c><c r="C3"><v>89</v></c></row>
  </sheetData>
</worksheet>`

const docxDoc = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>季度报告</w:t></w:r></w:p>
    <w:p><w:r><w:t>本季度销量</w:t></w:r><w:r><w:t>稳中有升。</w:t></w:r></w:p>
    <w:p><w:pPr><w:pStyle w:val="2"/></w:pPr><w:r><w:t>分项</w:t></w:r></w:p>
    <w:tbl>
      <w:tr><w:tc><w:p><w:r><w:t>产品</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>数量</w:t></w:r></w:p></w:tc></w:tr>
      <w:tr><w:tc><w:p><w:r><w:t>键盘</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>7</w:t></w:r></w:p></w:tc></w:tr>
    </w:tbl>
  </w:body>
</w:document>`

func writeZip(path string, entries map[string]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return err
		}
	}
	return zw.Close()
}

func main() {
	dir := "web/e2e/fixtures"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	if err := writeZip(filepath.Join(dir, "sample.xlsx"), map[string]string{
		"xl/workbook.xml":            xlsxWorkbook,
		"xl/_rels/workbook.xml.rels": xlsxRels,
		"xl/sharedStrings.xml":       xlsxShared,
		"xl/worksheets/sheet1.xml":   xlsxSheet,
	}); err != nil {
		panic(err)
	}
	if err := writeZip(filepath.Join(dir, "sample.docx"), map[string]string{
		"word/document.xml": docxDoc,
	}); err != nil {
		panic(err)
	}
	fmt.Println("fixtures written to", dir)
}