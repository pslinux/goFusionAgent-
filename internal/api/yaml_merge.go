// 轻量 YAML「顶层键」合并器：只替换我们声明的顶层段，其它段原样保留。
//
// 为什么需要它：Hermes 的 config.yaml 除了 model 段，还有 display / onboarding 等
// 用户配置。整体覆盖会清掉这些内容（与 D-053 同类问题）。实现刻意保持极简：
// 按顶层键切块，声明了的键整块替换，没声明的原样保留，不做嵌套解析。
package api

import "strings"

// yamlBlock 是一个顶层键对应的文本块（含键行与其下所有缩进行）。
type yamlBlock struct {
	key  string // 空表示块前内容（注释/空行）
	text string
}

// mergeYAMLTopLevel 把 snippet 中出现的顶层键替换进 existing。
func mergeYAMLTopLevel(existing, snippet string) string {
	if strings.TrimSpace(existing) == "" {
		return snippet
	}

	newBlocks := splitYAMLTopLevel(snippet)
	newByKey := map[string]string{}
	for _, b := range newBlocks {
		if b.key != "" {
			newByKey[b.key] = b.text
		}
	}

	var out []yamlBlock
	used := map[string]bool{}

	for _, ob := range splitYAMLTopLevel(existing) {
		if ob.key != "" {
			if nb, ok := newByKey[ob.key]; ok {
				if !used[ob.key] {
					out = append(out, yamlBlock{key: ob.key, text: nb})
					used[ob.key] = true
				}
				continue // 同名旧块只留替换后的那份
			}
		}
		out = append(out, ob)
	}

	// 追加旧文件里没有的新键（顺序按 snippet）
	for _, nb := range newBlocks {
		if nb.key == "" || used[nb.key] {
			continue
		}
		out = append(out, nb)
		used[nb.key] = true
	}

	var sb strings.Builder
	for i, b := range out {
		if i > 0 {
			cur := sb.String()
			if !strings.HasSuffix(cur, "\n") {
				sb.WriteString("\n")
			}
			// 块之间空一行，避免不同段粘连
			if !strings.HasSuffix(sb.String(), "\n\n") {
				sb.WriteString("\n")
			}
		}
		sb.WriteString(strings.TrimRight(b.text, "\n"))
		sb.WriteString("\n")
	}
	return sb.String()
}

// splitYAMLTopLevel 按「行首无缩进的 key:」切块。
func splitYAMLTopLevel(s string) []yamlBlock {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")

	var blocks []yamlBlock
	curKey := ""
	var cur []string

	flush := func() {
		if len(cur) == 0 {
			return
		}
		blocks = append(blocks, yamlBlock{key: curKey, text: strings.Join(cur, "\n")})
		cur = nil
	}

	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			cur = append(cur, ln)
			continue
		}
		// 顶层键：行首非空白、非注释、非列表项，且含 ':'
		if ln[0] != ' ' && ln[0] != '\t' && ln[0] != '#' && ln[0] != '-' {
			if i := strings.Index(ln, ":"); i > 0 {
				flush()
				curKey = strings.TrimSpace(ln[:i])
				cur = []string{ln}
				continue
			}
		}
		cur = append(cur, ln)
	}
	flush()

	// 去掉尾部纯空行块
	for len(blocks) > 0 && blocks[len(blocks)-1].key == "" &&
		strings.TrimSpace(blocks[len(blocks)-1].text) == "" {
		blocks = blocks[:len(blocks)-1]
	}
	return blocks
}

// splitYAMLByKey 把 YAML 解析成「顶层键 → 该键下的行」映射（供诊断取值）。
func splitYAMLByKey(s string) map[string][]string {
	m := map[string][]string{}
	cur := ""
	for _, ln := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		if ln[0] != ' ' && ln[0] != '\t' && ln[0] != '#' && ln[0] != '-' {
			if i := strings.Index(ln, ":"); i > 0 {
				cur = strings.TrimSpace(ln[:i])
				m[cur] = append(m[cur], ln[i+1:])
				continue
			}
		}
		if cur != "" {
			m[cur] = append(m[cur], ln)
		}
	}
	return m
}
