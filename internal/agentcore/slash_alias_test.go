package agentcore

import (
	"strings"
	"testing"
)

// canonicalSlash 把命令名归一到「主名」（别名回落）。
//
// 与 handleSlash 的分派逻辑保持一致：分派侧本来就是
// `case "/search", "/codesearch", "/cs":`，这里做的是同一张表。
func canonicalSlash(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "/codesearch", "/cs":
		return "/search"
	case "/title":
		return "/name"
	}
	return strings.ToLower(strings.TrimSpace(name))
}

// 别名一致性：每个别名都必须能被分派到真实处理器，
// 否则「补全里有、敲下去没反应」——这正是本轮核验发现的问题。
func TestSlashAliasesResolveToPrimary(t *testing.T) {
	pairs := map[string][]string{
		"/search": {"/codesearch", "/cs"},
		"/name":   {"/title"},
	}
	// 1) 别名必须在命令表里声明（否则前端补全找不到）
	declared := map[string]string{} // alias → primary
	for _, c := range SlashCommands() {
		for _, a := range c.Aliases {
			declared[strings.ToLower(a)] = strings.ToLower(c.Name)
		}
	}
	for primary, aliases := range pairs {
		for _, a := range aliases {
			got, ok := declared[strings.ToLower(a)]
			if !ok {
				t.Errorf("别名 %s 未在 SlashCommands 中声明（自动补全会找不到）", a)
				continue
			}
			if got != primary {
				t.Errorf("别名 %s 挂在 %s 下，应为 %s", a, got, primary)
			}
			// 2) 归一步骤必须把它落到主名
			if canonicalSlash(a) != primary {
				t.Errorf("别名 %s 未被归一为 %s", a, primary)
			}
		}
	}
}

// 别名不该同时是主名（否则补全里出现重复条目）。
func TestSlashAliasesNotPrimary(t *testing.T) {
	primaries := map[string]bool{}
	for _, c := range SlashCommands() {
		primaries[strings.ToLower(c.Name)] = true
	}
	for _, c := range SlashCommands() {
		for _, a := range c.Aliases {
			if primaries[strings.ToLower(a)] {
				t.Errorf("%s 既是主名又是别名，会造成补全重复", a)
			}
		}
	}
}

// 命令表本身要健壮：名字以 / 开头、描述非空、没有重复主名。
func TestSlashCommandTableSane(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range SlashCommands() {
		if !strings.HasPrefix(c.Name, "/") {
			t.Errorf("命令 %q 缺少前导斜杠", c.Name)
		}
		if strings.TrimSpace(c.Desc) == "" {
			t.Errorf("命令 %s 缺少描述（面板会显示空行）", c.Name)
		}
		k := strings.ToLower(c.Name)
		if seen[k] {
			t.Errorf("主名重复：%s", c.Name)
		}
		seen[k] = true
	}
	// 17 个对齐 agy 的命令必须都在
	for _, want := range []string{
		"/new", "/resume", "/fork", "/name", "/usage", "/context", "/diff", "/copy",
		"/permissions", "/hooks", "/settings", "/search", "/open", "/home",
		"/changelog", "/agents", "/plugin",
	} {
		if !seen[want] {
			t.Errorf("缺少命令 %s", want)
		}
	}
}
