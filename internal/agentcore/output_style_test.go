package agentcore

import (
	"regexp"
	"strings"
	"testing"
)

// 用户可见的输出里不得出现彩色 emoji（U+1F300+ 与常见符号区）。
//
// 为什么单独一个测试而不是靠人看：
//   - CLI 横幅、模式提示符、导出的 Markdown 都是「用户第一眼看到的东西」，
//     和面板的单色线性图标必须是同一风格；
//   - 这些字符串散落在 cli.go / session.go 里，改一处漏一处很常见
//     （本轮就是这么漏的：web 侧清零了，Go 侧还留着 5 处）。
//
// 允许的字符：几何形状（▸ › ± » ! ?）与 CJK 标点——它们不是彩色 emoji，
// 在任何等宽字体里宽度稳定。emoji 的主要危害正是宽度不定 + 彩色。
var emojiRE = regexp.MustCompile(`[\x{1F300}-\x{1FAFF}\x{2600}-\x{27BF}]`)

// newTestCLI 造一个能安全调用 printHeader 的最小 CLI。
// printHeader 会读 Session.Model / Runtime.Settings / Runtime.WorkDir，
// 只填 Out 会 nil panic —— 这是测试的构造问题，不是产品缺陷。
func newTestCLI(out *strings.Builder) *CLI {
	return &CLI{
		Out:     out,
		Session: &Session{},
		Runtime: &Runtime{Settings: &Settings{}},
	}
}

func TestUserFacingOutputHasNoEmoji(t *testing.T) {
	// 收集「会被打印/写入文件」的字符串
	samples := map[string]string{}

	// 1) 模式提示符
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModeAuto, ModePlan, ModeYolo} {
		mark := map[Mode]string{
			ModeDefault:     "›",
			ModeAcceptEdits: "±›",
			ModeAuto:        "»›",
			ModePlan:        "?›",
			ModeYolo:        "!›",
		}[m]
		samples["mode:"+string(m)] = mark
	}

	// 2) 导出 Markdown 的固定标题
	s := &Session{Title: "t"}
	md := s.ExportMarkdown()
	samples["export"] = md

	// 3) CLI 横幅（用真实调用路径拿输出，避免抄一份字符串导致测的不是产品行为）
	var sb strings.Builder
	cli := newTestCLI(&sb)
	cli.printHeader()
	samples["header"] = sb.String()

	for name, text := range samples {
		if loc := emojiRE.FindStringIndex(text); loc != nil {
			t.Errorf("%s 里出现彩色 emoji：%q（上下文：%q）",
				name, text[loc[0]:loc[1]], safeSlice(text, loc[0], 40))
		}
	}
}

// 横幅与模式标记必须非空：去 emoji 时最容易顺手把整段删掉。
func TestHeaderAndPromptNotEmpty(t *testing.T) {
	var sb strings.Builder
	cli := newTestCLI(&sb)
	cli.printHeader()
	out := sb.String()
	if strings.TrimSpace(out) == "" {
		t.Fatal("printHeader 输出为空")
	}
	if !strings.Contains(out, "Fusion Agent") {
		t.Errorf("横幅里应含产品名，实际：%q", safeSlice(out, 0, 120))
	}

	var pb strings.Builder
	pcli := newTestCLI(&pb)
	pcli.printPrompt()
	if strings.TrimSpace(pb.String()) == "" {
		t.Error("printPrompt 输出为空")
	}
}

// 导出 Markdown 的三个角色标题仍要能区分（去掉 emoji 后不能变成同一个）
func TestExportRoleHeadersDistinct(t *testing.T) {
	s := &Session{Title: "t"}
	s.Messages = []Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "yo"},
		{Role: "tool", Content: "out", Name: "read_file"},
	}
	md := s.ExportMarkdown()
	for _, want := range []string{"## 用户", "## 助手", "### 工具结果"} {
		if !strings.Contains(md, want) {
			t.Errorf("导出缺少标题 %q", want)
		}
	}
}

func safeSlice(s string, from, n int) string {
	if from >= len(s) {
		return ""
	}
	end := from + n
	if end > len(s) {
		end = len(s)
	}
	return s[from:end]
}