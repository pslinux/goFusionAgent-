// 用真实办公文件验证解析器（不是自己构造的样本）。
//
// 项目已有教训（docs/过程.md §0.99）：自己造的样本只能证明「代码符合我的假设」，
// 真实文件才会暴露合并单元格、富文本、多 run、超大表格这些情况。
//
// 用法：go run ./scripts/real-file-probe <file...>
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fusionagent/internal/filereader"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("用法: go run ./scripts/real-file-probe <file...>")
		os.Exit(2)
	}
	bad := 0
	for _, p := range os.Args[1:] {
		res, err := filereader.Preview(p, filereader.Options{})
		name := filepath.Base(p)
		if err != nil {
			fmt.Printf("✗ %-40s %v\n", name, err)
			bad++
			continue
		}
		switch res.Kind {
		case filereader.KindSheet:
			total, maxc := 0, 0
			for _, s := range res.Sheets {
				total += len(s.Rows)
				for _, r := range s.Rows {
					if len(r) > maxc {
						maxc = len(r)
					}
				}
			}
			fmt.Printf("✓ %-40s xlsx  工作表=%d 行合计=%d 最宽=%d 列\n", name, len(res.Sheets), total, maxc)
			if len(res.Sheets) == 0 {
				fmt.Println("    ✗ 没有解析出任何工作表")
				bad++
				continue
			}
			for _, s := range res.Sheets {
				if len(s.Rows) == 0 {
					fmt.Printf("    ! 工作表「%s」没有数据行（可能是空表，也可能解析失败）\n", s.Name)
					continue
				}
				// 打印表头，人眼可判断「解析出来的到底是不是表格内容」
				head := s.Rows[0]
				if len(head) > 6 {
					head = head[:6]
				}
				fmt.Printf("    表「%s」首行：%s\n", s.Name, strings.Join(head, " | "))
			}
		case filereader.KindDoc:
			heads, paras, tables := 0, 0, 0
			for _, b := range res.Blocks {
				switch b.Type {
				case "heading":
					heads++
				case "p":
					paras++
				case "table":
					tables++
				}
			}
			fmt.Printf("✓ %-40s docx  标题=%d 段落=%d 表格=%d\n", name, heads, paras, tables)
			if len(res.Blocks) == 0 {
				// 空文档（只有样式没有正文）是合法结果，不算失败：
				// 前端会显示「这份文档里没有可显示的正文」。
				fmt.Println("    · 没有正文（空文档或只有页眉/页脚）")
				continue
			}
			// 打印前 3 个块的类型与首 40 字：能一眼看出「是不是文档内容」
			for i, b := range res.Blocks {
				if i >= 3 {
					break
				}
				t := b.Text
				if len([]rune(t)) > 40 {
					t = string([]rune(t)[:40]) + "…"
				}
				fmt.Printf("    [%d] %s L%d %q\n", i, b.Type, b.Level, t)
			}
		default:
			fmt.Printf("· %-40s %s\n", name, res.Kind)
		}
	}
	if bad > 0 {
		fmt.Printf("\n%d 个文件解析失败\n", bad)
		os.Exit(1)
	}
	fmt.Println("\n全部通过")
}