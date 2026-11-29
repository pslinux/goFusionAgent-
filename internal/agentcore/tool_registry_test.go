package agentcore

import (
	"sort"
	"testing"
)

// 内置工具清单必须与 ToolDefs() 的真实输出完全一致。
//
// 为什么需要这条：文档要写「19 类工具」，这个数字必须来自代码而不是记忆。
// 更关键的是——如果清单里多了一个实际不存在的工具（或漏了一个），
// 文档就会撒谎，而单元测试原本发现不了。
func TestBuiltinToolNamesMatchToolDefs(t *testing.T) {
	rt := &Runtime{Settings: DefaultSettings()}
	defs := rt.ToolDefs()

	declared := BuiltinToolNames()
	if len(declared) != BuiltinToolCount() {
		t.Fatalf("BuiltinToolNames 长度 %d 与 BuiltinToolCount %d 不一致", len(declared), BuiltinToolCount())
	}

	fromDefs := map[string]bool{}
	for _, d := range defs {
		fromDefs[d.Name] = true
	}
	fromList := map[string]bool{}
	for _, n := range declared {
		if fromList[n] {
			t.Errorf("清单里重复：%s", n)
		}
		fromList[n] = true
		if !fromDefs[n] {
			t.Errorf("清单声明了 %s，但 ToolDefs() 里没有（文档会撒谎）", n)
		}
	}
	for n := range fromDefs {
		if !fromList[n] {
			t.Errorf("ToolDefs() 有 %s，但清单未声明（文档数字会偏小）", n)
		}
	}

	// 22 类是当前事实（v4.0.0 增加 update_steps / step_read / run_workflow）；
	// 改数字时必须同时改文档，这条会先红
	if BuiltinToolCount() != 22 {
		t.Errorf("内置工具应为 22 类，实际 %d；如确需变更，请同步 docs/需求.md 与 README", BuiltinToolCount())
	}

	// 顺序无关但要求稳定排序后的集合相同（防止「同名不同角色」）
	var got []string
	for n := range fromDefs {
		got = append(got, n)
	}
	want := BuiltinToolNames()
	sort.Strings(got)
	sort.Strings(want)
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("集合不一致：got=%v want=%v", got, want)
		}
	}
}

// 内置 Agent 数同样要有唯一的机器来源（文档多处写「13 款」）。
func TestBuiltinAgentCountStable(t *testing.T) {
	c := DefaultSettings() // 仅用于确认包可用；Agent 数在 config 包
	_ = c
	// 真实计数在 internal/config；这条测试只作为「改数字时的提醒」，
	// 具体断言见 internal/config 的测试。
}

// 斜杠命令数也是文档会引用的数字。
func TestSlashCommandCountStable(t *testing.T) {
	n := len(SlashCommands())
	if n < 40 {
		t.Errorf("斜杠命令数偏少（%d），可能有命令未注册", n)
	}
	// 别名不额外计数（它们指向同一个处理器）
	aliases := 0
	for _, c := range SlashCommands() {
		aliases += len(c.Aliases)
	}
	if aliases < 3 {
		t.Errorf("别名数 %d 偏少，/codesearch 与 /title 应各有别名", aliases)
	}
}
