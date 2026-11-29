package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"fusionagent/internal/agentcore"
)

// 性能探针：测「真实规模」下的耗时，为迭代 5 提供事实依据。
// 只读、不写盘。
func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}

	// 1) 大目录列表（/api/tree 的后端逻辑）
	dirs := []string{root, os.TempDir(), filepath.Join(os.Getenv("USERPROFILE"), ".vscode")}
	for _, d := range dirs {
		st, err := os.Stat(d)
		if err != nil || !st.IsDir() {
			continue
		}
		t0 := time.Now()
		entries, _ := os.ReadDir(d)
		dur := time.Since(t0)
		fmt.Printf("ReadDir %-60s %5d 项  %v\n", d, len(entries), dur.Round(time.Microsecond))
	}

	// 2) 技能发现（每次 /api/skills 或开终端都会跑）
	t0 := time.Now()
	set := agentcore.LoadSkills(root, nil)
	fmt.Printf("LoadSkills(%s)  %d 个技能  %v\n", root, len(set.Items), time.Since(t0).Round(time.Millisecond))

	// 3) 技能导入扫描（最重的路径：递归 + 读 front matter）
	t0 = time.Now()
	srcs := agentcore.SkillImportSources()
	dur := time.Since(t0)
	total := 0
	for _, s := range srcs {
		total += s.SkillNum
	}
	fmt.Printf("SkillImportSources  6 类 / 共 %d 个技能  %v\n", total, dur.Round(time.Millisecond))

	// 4) 斜杠命令表（前端每次输入 / 都要过滤）
	cmds := agentcore.SlashCommands()
	t0 = time.Now()
	for i := 0; i < 1000; i++ {
		cnt := 0
		for _, c := range cmds {
			if len(c.Name) > 0 {
				cnt++
			}
		}
	}
	fmt.Printf("SlashCommands 过滤 ×1000  %v\n", time.Since(t0).Round(time.Microsecond))

	// 5) 内置工具清单
	names := agentcore.BuiltinToolNames()
	sort.Strings(names)
	fmt.Printf("BuiltinToolNames  %d 个  %v\n", len(names), time.Duration(0))
}