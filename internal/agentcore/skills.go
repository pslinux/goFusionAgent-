package agentcore

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Skill 是一份可加载的说明文档（SKILL.md），用来给 Agent 注入专门的工作流。
//
// 与 agy 的 skills 一致：
//   - 发现位置：<workdir>/.fusion/skills/<name>/SKILL.md、~/.fusion/skills/<name>/SKILL.md、
//     ~/.agents/skills/<name>/SKILL.md（跨工具约定，agy 1.5.16 起），
//     以及用户自建目录（settings.extraDirs 下的 .fusion/skills）
//   - SKILL.md 可用 YAML front matter 声明 name / description
//   - 没有 name 时用目录名（agy 1.5.10 修过的坑：否则全部叫 SKILL，只加载第一个）
type Skill struct {
	Name        string
	Description string
	Path        string
	Source      string // project | user
}

// SkillSet 是已发现的技能集合。
type SkillSet struct {
	Items  []Skill
	ByKey  map[string]Skill
	Loaded bool
}

// LoadSkills 发现技能（不读取全文，按需 View）。
func LoadSkills(workDir string, s *Settings) *SkillSet {
	set := &SkillSet{ByKey: map[string]Skill{}}
	// 顺序即优先级：项目级 > 用户级 > 额外目录 > 插件（同名先到先得）。
	roots := []struct{ dir, source string }{
		{filepath.Join(workDir, ".fusion", "skills"), "project"},
		{filepath.Join(workDir, ".agent", "skills"), "project2"},
		{filepath.Join(Home(), "skills"), "user"},
		// 跨工具约定目录：agy 1.5.16 起会在这里发现 Agent Skills，
		// 用户从别的工具搬过来的技能不用再拷一遍。
		// 顺序放在 ~/.fusion 之后：同名时融合Agent 自己的配置优先。
	}
	if d := AgentsSkillsDir(); d != "" {
		roots = append(roots, struct{ dir, source string }{d, "agents"})
	}
	// 插件自带的技能排在用户级之后、额外目录之前：同名时用户显式配置优先
	if s != nil {
		for _, extra := range s.ExtraDirs {
			roots = append(roots, struct{ dir, source string }{filepath.Join(extra, ".fusion", "skills"), "extra"})
		}
	}
	roots = append(roots, PluginSkillRoots()...)
	seen := map[string]bool{}
	for _, r := range roots {
		key := strings.ToLower(filepath.Clean(r.dir))
		if seen[key] {
			continue
		}
		seen[key] = true
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			md := filepath.Join(r.dir, e.Name(), "SKILL.md")
			if _, err := os.Stat(md); err != nil {
				continue
			}
			name, desc := skillFrontMatter(md)
			if name == "" {
				name = e.Name()
			}
			sk := Skill{Name: name, Description: desc, Path: md, Source: r.source}
			if _, dup := set.ByKey[strings.ToLower(name)]; dup {
				continue // 项目级优先（roots 顺序已保证）
			}
			set.ByKey[strings.ToLower(name)] = sk
			set.Items = append(set.Items, sk)
		}
	}
	sort.Slice(set.Items, func(i, j int) bool { return set.Items[i].Name < set.Items[j].Name })
	set.Loaded = true
	return set
}

// skillFrontMatter 只解析开头几行的 --- 块里的 name / description。
func skillFrontMatter(path string) (name, desc string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 1<<16)
	inBlock := false
	lines := 0
	for sc.Scan() {
		lines++
		line := strings.TrimSpace(sc.Text())
		if lines == 1 && line != "---" {
			return "", ""
		}
		if line == "---" {
			if inBlock {
				break
			}
			inBlock = true
			continue
		}
		if !inBlock {
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			key := strings.ToLower(strings.TrimSpace(k))
			val := strings.Trim(strings.TrimSpace(v), `"'`)
			switch key {
			case "name":
				name = val
			case "description":
				desc = val
			}
		}
		if lines > 40 {
			break
		}
	}
	return name, desc
}

// Render 返回技能清单文本。
func (s *SkillSet) Render() string {
	if s == nil || len(s.Items) == 0 {
		return "（没有可用的 skill。放一份 <workdir>/.fusion/skills/<名字>/SKILL.md 即可新增）"
	}
	var sb strings.Builder
	sb.WriteString("可用 skills（用 skill_view 读取全文）：\n")
	for _, it := range s.Items {
		line := "- " + it.Name
		if it.Description != "" {
			line += " — " + it.Description
		}
		sb.WriteString(fmt.Sprintf("%s  [%s]\n", line, it.Source))
	}
	return sb.String()
}

// View 读取某个技能的 SKILL.md 全文。
func (s *SkillSet) View(name string) (string, error) {
	if s == nil {
		return "", errSkillNone
	}
	key := strings.ToLower(strings.TrimSpace(name))
	sk, ok := s.ByKey[key]
	if !ok {
		// 允许用模糊包含匹配，减少模型拼写失败
		for k, v := range s.ByKey {
			if strings.Contains(k, key) || strings.Contains(key, k) {
				sk, ok = v, true
				break
			}
		}
	}
	if !ok {
		return "", errSkillNotFound(name)
	}
	b, err := os.ReadFile(sk.Path)
	if err != nil {
		return "", err
	}
	text := string(b)
	if len(text) > 60000 {
		text = text[:60000] + "\n…（技能内容过长已截断）"
	}
	return "# skill: " + sk.Name + "\n\n" + text, nil
}

// Names 返回技能名列表（用于系统提示摘要）。
func (s *SkillSet) Names() []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(s.Items))
	for _, it := range s.Items {
		out = append(out, it.Name)
	}
	return out
}

type skillErr string

func (e skillErr) Error() string { return string(e) }

var errSkillNone = skillErr("当前没有加载任何 skill")

func errSkillNotFound(n string) error { return skillErr("未找到 skill：" + n) }
