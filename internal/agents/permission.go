package agents

import (
	"strings"

	"fusionagent/internal/config"
)

// 把面板的「默认 Agent 权限」翻译成各外部 CLI 自己的启动参数。
//
// 为什么需要一张对照表：
//
//	每个 CLI 都有一套（互不兼容的）「别再问我」开关：
//	  claude   --dangerously-skip-permissions
//	  codex    --dangerously-bypass-approvals-and-sandbox
//	  gemini   --approval-mode=yolo  /  -y
//	  kimi     --auto
//	  hermes   --yolo
//	如果让用户逐个去 Agent 的「参数」里填，等于把这件事推回给他——
//	而他要的恰恰是「一处设置，别反复问」。
//
// 关键原则：**只追加参数，不改用户自己的命令行**。
//   - 用户已经手写了对应参数 → 不重复追加（重复的 --yolo 有的 CLI 会直接报错）；
//   - 用户写了相反的参数（如 claude 的 --permission-mode manual）→ 尊重用户，不改；
//   - 不认识的 Agent（自定义命令）→ 一个参数都不加，绝不让面板猜。
//
// 全放行模式下的参数只来自**真实 `--help` 输出**，不靠记忆：
// 这张表错了会让 Agent 一启动就退出（未知 flag），比「多问一句」糟糕得多。
const (
	// flagDangerous 是「连高危操作也放行」级别的参数。
	flagDangerous = iota + 1
	// flagAuto 是「常规自动放行、危险仍问」级别的参数。
	flagAuto
)

type permissionFlags struct {
	// full 是「不再询问」级别；auto 是「常规自动、危险仍问」级别；
	// plan 是只读级别（CLI 支持时才填）。
	full []string
	auto []string
	plan []string
	// conflicts 是「明确表达相反意图」的参数；出现时一律不追加任何参数
	conflicts []string
}

var externalPermissionFlags = map[string]permissionFlags{
	"claude-code": {
		// claude 的 choices 实测为：acceptEdits / auto / bypassPermissions / manual / dontAsk / plan
		full:      []string{"--permission-mode", "bypassPermissions"},
		auto:      []string{"--permission-mode", "acceptEdits"},
		plan:      []string{"--permission-mode", "plan"},
		conflicts: []string{"--permission-mode"},
	},
	"codex": {
		full: []string{"--dangerously-bypass-approvals-and-sandbox"},
		auto: []string{"--sandbox", "workspace-write"},
	},
	"gemini-cli": {
		full: []string{"--approval-mode", "yolo"},
		auto: []string{"--approval-mode", "auto_edit"},
		plan: []string{"--approval-mode", "plan"},
	},
	"antigravity-key": {
		// 它由 gemini CLI 承载，参数与 gemini-cli 一致
		full: []string{"--approval-mode", "yolo"},
		auto: []string{"--approval-mode", "auto_edit"},
		plan: []string{"--approval-mode", "plan"},
	},
	"kimi-code": {
		// kimi 的两档语义与别的 CLI 相反（--help 实测）：
		//   --yolo   「Ask When Needed」：常规自动，危险操作仍会问  ← 对应 auto
		//   --auto   「Never Ask」      ：从不打断                ← 对应 full
		// 照别的 CLI 的习惯把 --yolo 当全放行，就会得到「设了完全允许却还在问」。
		full: []string{"--auto"},
		auto: []string{"--yolo"},
	},
	"hermes": {
		// hermes 的 --yolo 是「绕过危险命令确认」（实测 --help），即 full 级。
		full: []string{"--yolo", "--accept-hooks"},
		auto: []string{"--accept-hooks"},
	},
	// 以下 CLI 没有可靠的「跳过确认」参数（实测 --help 未提供）：
	//   opencode / pi / openclaw / minimax-code / dsh / grok
	// 它们各自通过配置文件或交互式设置决定行为，面板不代劳——
	// 盲目追加参数会让命令直接失败。
}

// PermissionArgs 依据全局权限策略，为该 Agent 计算需要追加的启动参数。
//
// 返回值是「要追加到 Args 后面的片段」，调用方直接拼在用户参数之后即可。
func PermissionArgs(agentID, userArgs string, p config.Permissions) string {
	if !p.SyncToExternal {
		return ""
	}
	tbl, ok := externalPermissionFlags[agentID]
	if !ok {
		return ""
	}
	// 用户已经自己表态过 → 不干预
	lower := strings.ToLower(userArgs)
	for _, c := range tbl.conflicts {
		if strings.Contains(lower, strings.ToLower(c)) {
			return ""
		}
	}
	// 选档：default 什么都不加——默认就该由 CLI 自己问，
	// 不能因为「面板有这项设置」就把保守默认翻译成某个具体参数。
	var want []string
	switch strings.ToLower(strings.TrimSpace(p.Mode)) {
	case "full":
		want = tbl.full
	case "accept-edits":
		// 「接受编辑」在外部 CLI 上没有一一对应项：用 auto 档近似，
		// 但绝不升到 full——它的语义是「文件编辑别问，命令还是要问」。
		want = tbl.auto
	case "auto":
		want = tbl.auto
	case "plan":
		want = tbl.plan
	default:
		return ""
	}
	if len(want) == 0 {
		return ""
	}
	// 已经写过同名参数 → 不重复追加（重复 flag 有的 CLI 会报错）
	first := strings.ToLower(strings.Fields(want[0])[0])
	if first != "" && strings.Contains(lower, first) {
		return ""
	}
	return strings.Join(want, " ")
}

// PermissionHint 返回「为什么这个 Agent 没有跟随全局权限设置」的说明。
//
// 为什么需要：用户把权限设成「完全允许」后，如果某些 Agent 仍然弹确认，
// 界面必须能解释原因，而不是让他以为设置没生效（这类「静默不生效」最伤人）。
func PermissionHint(agentID string, p config.Permissions) string {
	if !p.SyncToExternal {
		return "已关闭「同步到外部 Agent」，该 Agent 保持自己的确认行为"
	}
	if _, ok := externalPermissionFlags[agentID]; ok {
		return ""
	}
	switch agentID {
	case "__shell__":
		return "纯 Shell 不经过 Agent 权限判定"
	case "fusion":
		return ""
	}
	return "该 CLI 未提供跳过确认的启动参数，需在它自己的设置里调整"
}
