package agentcore

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 本文件补齐与 agy 1.5.10 对齐、且不依赖 Google 账号/云服务的斜杠命令：
//
//	/new /resume /fork /name /title /usage /context /diff /copy
//	/permissions /hooks /settings /search /codesearch /open /home /changelog
//	/agents /plugin
//
// 每个 handler 都返回 (output, handled)。约定与 agent.go 的 handleSlash 一致：
// 第一个返回值是要打印的文本，第二个表示是否已消费该输入。

// slashExtra 处理扩展命令；未命中返回 handled=false 让主表继续判断。
func (a *Agent) slashExtra(name, rest string) (string, bool) {
	switch name {
	case "/new":
		return a.slashNew(rest), true
	case "/resume":
		return a.slashResume(rest), true
	case "/fork":
		return a.slashFork(rest), true
	case "/name", "/title":
		return a.slashName(name, rest), true
	case "/usage":
		return a.slashUsage(rest), true
	case "/context":
		return a.slashContext(rest), true
	case "/diff":
		return a.slashDiff(rest), true
	case "/copy":
		return a.slashCopy(rest), true
	case "/permissions":
		return a.slashPermissions(rest), true
	case "/hooks":
		return a.slashHooks(rest), true
	case "/settings":
		return a.slashSettings(rest), true
	case "/search", "/codesearch", "/cs":
		return a.slashCodeSearch(rest), true
	case "/open":
		return a.slashOpen(rest), true
	case "/home":
		return "用户级目录：" + Home(), true
	case "/changelog":
		return a.slashChangelog(rest), true
	case "/agents":
		return a.slashAgents(rest), true
	case "/plugin", "/plugins":
		return a.slashPlugin(rest), true
	case "/thinking":
		return a.slashThinking(rest), true
	case "/steps":
		return a.slashSteps(rest), true
	}
	return "", false
}

// ---------- 思考流与步骤清单（吸收 agy 1.5.14 / 1.5.16） ----------

// slashThinking 开关实时思考流（agy: /thinking [on|off]，落盘为 showThinking）。
//
// 默认关闭：思考内容归档进会话、可在面板折叠查看，但不往终端刷屏 ——
// 长任务里思考会占掉整屏，把真正要看的工具输出挤走。
func (a *Agent) slashThinking(rest string) string {
	s := a.Runtime.Settings
	arg := strings.ToLower(strings.TrimSpace(rest))
	onOffText := func(b bool) string {
		if b {
			return "开"
		}
		return "关"
	}
	switch arg {
	case "":
		return fmt.Sprintf("思考流：%s（/thinking on|off 切换；仅影响终端显示，面板始终可展开）", onOffText(s.ShowThinking))
	case "on", "true", "1", "yes":
		s.ShowThinking = true
		return "思考流已开启：本轮之后模型会边想边输出。"
	case "off", "false", "0", "no":
		s.ShowThinking = false
		return "思考流已关闭：思考仍会归档进会话，可用面板展开查看。"
	}
	return "用法：/thinking [on|off]"
}

// slashSteps 查看/清空本轮步骤清单。
//
// 之所以要能清空：模型换了任务却沿用上一轮清单时，N/M 会显示成 7/9，
// 用户会以为这一轮已经做完了大半。
func (a *Agent) slashSteps(rest string) string {
	switch strings.ToLower(strings.TrimSpace(rest)) {
	case "clear", "reset":
		a.Runtime.ClearSteps()
		return "步骤清单已清空。"
	case "":
		if len(a.Runtime.Steps()) == 0 {
			return "步骤清单为空（多步任务中模型会用 update_steps 维护它）。"
		}
		return a.Runtime.renderSteps()
	}
	return "用法：/steps [clear]"
}

// ---------- 会话生命周期 ----------

// slashNew 新建会话（agy: /new 开会话）。
//
// 与 /session new 的区别：这里是顶层命令，语义就是「换一个干净会话」，
// 不保留当前上下文；/session new 属于会话管理子命令，行为一致但入口不同。
func (a *Agent) slashNew(rest string) string {
	sess := a.Session
	ns := NewSession(sess.WorkDir, sess.Model, sess.Mode)
	title := strings.TrimSpace(rest)
	if title != "" {
		ns.SetTitle(title)
	}
	a.store().Attach(ns)
	_ = a.store().Save(ns)
	sess.Adopt(ns)
	if title != "" {
		return "已新建会话：" + ns.ID + "（" + title + "）"
	}
	return "已新建会话：" + ns.ID
}

// slashResume 按 ID 或前缀续接（agy: /resume <id>，支持唯一前缀）。
func (a *Agent) slashResume(rest string) string {
	want := strings.TrimSpace(rest)
	items, err := a.store().List()
	if err != nil {
		return "读取会话失败：" + err.Error()
	}
	if want == "" {
		var sb strings.Builder
		sb.WriteString("用法：/resume <id 或唯一前缀>\n\n最近的会话：\n")
		for i, it := range items {
			if i >= 10 {
				break
			}
			mark := " "
			if it.ID == a.Session.ID {
				mark = "*"
			}
			fmt.Fprintf(&sb, "%s %-16s %-30s %d 条\n", mark, it.ID, firstLine(it.Title, 28), it.Messages)
		}
		return strings.TrimRight(sb.String(), "\n")
	}
	// 精确匹配优先；否则按唯一前缀（agy 明确支持前缀匹配）
	var hits []SessionMeta
	for _, it := range items {
		if it.ID == want {
			hits = []SessionMeta{it}
			break
		}
		if strings.HasPrefix(it.ID, want) || strings.HasPrefix(strings.TrimPrefix(it.ID, "s-"), want) {
			hits = append(hits, it)
		}
	}
	switch len(hits) {
	case 0:
		return "找不到会话：" + want
	case 1:
		loaded, err := a.store().Load(hits[0].ID)
		if err != nil {
			return "会话损坏，无法载入：" + err.Error()
		}
		a.store().Attach(loaded)
		a.Session.Adopt(loaded)
		return "已切到会话：" + loaded.ID + "（" + loaded.Title + "）"
	default:
		var sb strings.Builder
		fmt.Fprintf(&sb, "前缀 %q 匹配到 %d 个会话，请写全：\n", want, len(hits))
		for i, h := range hits {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&sb, "  %-16s %s\n", h.ID, firstLine(h.Title, 30))
		}
		return strings.TrimRight(sb.String(), "\n")
	}
}

// slashFork 分叉当前会话（agy: /fork，两路互不干扰地继续）。
func (a *Agent) slashFork(rest string) string {
	sess := a.Session
	f := sess.Fork()
	if t := strings.TrimSpace(rest); t != "" {
		f.SetTitle(t)
	}
	a.store().Attach(f)
	_ = a.store().Save(f)
	sess.Adopt(f)
	return "已分叉为新会话：" + f.ID + "（父会话 " + f.ParentID + "）"
}

// slashName 查看/设置会话标题（agy: /name、/title，取值 on/off 有特殊含义）。
//
// agy 里 /title 带 on/off 是控制「是否显示标题栏」的开关；本地没有标题栏，
// 因此把 on/off 解释成「显示/隐藏当前标题」不成立，这里明确说明并落到
// 会话名修改上，避免用户以为设置成功了却毫无变化。
func (a *Agent) slashName(name, rest string) string {
	sess := a.Session
	arg := strings.TrimSpace(rest)
	if arg == "" {
		return "当前会话名：" + sess.Title + "\n用法：/name <新名字>"
	}
	sess.SetTitle(arg)
	_ = sess.Save()
	return "会话名已改为：" + arg
}

// ---------- 用量与上下文 ----------

// slashUsage 展示会话用量（agy: /usage，本地无配额概念，展示 token 与轮次）。
func (a *Agent) slashUsage(rest string) string {
	sess := a.Session
	total := sess.PromptTokens + sess.CompletionTokens
	var sb strings.Builder
	sb.WriteString("用量统计\n")
	fmt.Fprintf(&sb, "  会话：%s\n", sess.ID)
	fmt.Fprintf(&sb, "  模型：%s\n", sess.Model)
	fmt.Fprintf(&sb, "  轮次：%d\n", sess.Turns)
	fmt.Fprintf(&sb, "  输入：%d\n", sess.PromptTokens)
	fmt.Fprintf(&sb, "  输出：%d\n", sess.CompletionTokens)
	fmt.Fprintf(&sb, "  合计：%d\n", total)
	if sess.Turns > 0 {
		fmt.Fprintf(&sb, "  平均每轮：入 %d / 出 %d\n",
			sess.PromptTokens/sess.Turns, sess.CompletionTokens/sess.Turns)
	}
	fmt.Fprintf(&sb, "  消息：%d 条\n", sess.Len())
	if len(sess.Compactions) > 0 {
		fmt.Fprintf(&sb, "  压缩：%d 次（最近 %s）\n",
			len(sess.Compactions), sess.Compactions[len(sess.Compactions)-1].At)
	}
	// 与磁盘上的历史对比，便于判断「这轮用了多少」
	if all, err := a.store().List(); err == nil && len(all) > 0 {
		var hist int
		for _, it := range all {
			hist += it.Turns
		}
		fmt.Fprintf(&sb, "\n  历史累计（%d 个会话）：%d 轮\n", len(all), hist)
	}
	return strings.TrimRight(sb.String(), "\n")
}

// slashContext 展示上下文构成（agy: /context 列出被引用文件与占用）。
func (a *Agent) slashContext(rest string) string {
	rt := a.Runtime
	s := rt.Settings
	sess := a.Session
	msgs := sess.Snapshot()

	var users, assistants, tools int
	chars := 0
	for _, m := range msgs {
		chars += len([]rune(m.Content))
		switch m.Role {
		case "user":
			users++
		case "assistant":
			assistants++
		case "tool":
			tools++
		}
	}
	var sb strings.Builder
	sb.WriteString("上下文构成\n")
	fmt.Fprintf(&sb, "  消息：%d 条（用户 %d / 助手 %d / 工具 %d）\n", len(msgs), users, assistants, tools)
	fmt.Fprintf(&sb, "  字符数：约 %d（中文按 1 字 ≈ 1 token 粗估）\n", chars)
	if sess.Len() > 0 {
		fmt.Fprintf(&sb, "  平均每条：%d 字符\n", chars/sess.Len())
	}
	fmt.Fprintf(&sb, "  压缩阈值：%.0f%%\n", s.CompactThreshold*100)
	if s.AutoCompact {
		sb.WriteString("  自动压缩：开启\n")
	} else {
		sb.WriteString("  自动压缩：关闭\n")
	}
	if len(sess.Compactions) > 0 {
		last := sess.Compactions[len(sess.Compactions)-1]
		fmt.Fprintf(&sb, "  最近压缩：%d → %d 条（%s）\n", last.Before, last.After, last.At)
	}
	// 上下文里出现过的文件（从工具调用里反推，比让用户自己数要可靠）
	files := referencedFiles(msgs)
	if len(files) > 0 {
		sb.WriteString("\n涉及文件：\n")
		for i, f := range files {
			if i >= 25 {
				fmt.Fprintf(&sb, "  … 另有 %d 个\n", len(files)-25)
				break
			}
			sb.WriteString("  " + f + "\n")
		}
	}
	if len(s.ExtraDirs) > 0 {
		sb.WriteString("\n额外允许目录：\n")
		for _, d := range s.ExtraDirs {
			sb.WriteString("  " + d + "\n")
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

// referencedFiles 从消息里收集被读写过的文件路径（去重保序）。
func referencedFiles(msgs []Message) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.Role == "tool" && m.Name != "" {
			if p := jsonField(m.Content, "path"); p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		for _, tc := range m.ToolCalls {
			p := jsonField(tc.Args, "path")
			if p == "" {
				p = jsonField(tc.Args, "file_path")
			}
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// ---------- 差异与复制 ----------

// slashDiff 展示本轮会话里改过文件的差异（agy: /diff）。
//
// 用 git 作为差异来源：只有仓库里且已跟踪/已改动的文件才有意义；
// 不在 git 仓库时明确说明，而不是给一个空结果让用户以为没改动。
func (a *Agent) slashDiff(rest string) string {
	dir := a.Runtime.WorkDir
	if out, err := runGit(dir, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(out) != "true" {
		return "当前目录不是 git 仓库，无法生成差异。\n目录：" + dir +
			"\n（未纳入版本控制的临时文件请用 /context 查看涉及文件）"
	}
	target := strings.TrimSpace(rest)
	args := []string{"diff", "--stat", "--no-color"}
	if target != "" {
		args = append(args, "--", target)
	}
	stat, _ := runGit(dir, args...)
	args = []string{"diff", "--no-color"}
	if target != "" {
		args = append(args, "--", target)
	}
	detail, _ := runGit(dir, args...)

	// 未跟踪文件不会出现在 git diff 里，但用户往往正是想看它们
	untracked, _ := runGit(dir, "ls-files", "--others", "--exclude-standard")

	var sb strings.Builder
	if strings.TrimSpace(stat) == "" && strings.TrimSpace(detail) == "" && strings.TrimSpace(untracked) == "" {
		return "工作区没有未提交的改动。"
	}
	if strings.TrimSpace(stat) != "" {
		sb.WriteString("改动概览：\n")
		sb.WriteString(strings.TrimRight(stat, "\n") + "\n")
	}
	if strings.TrimSpace(detail) != "" {
		sb.WriteString("\n完整差异：\n")
		sb.WriteString(trimOutput(strings.TrimRight(detail, "\n"), 12000))
	}
	if strings.TrimSpace(untracked) != "" {
		sb.WriteString("\n\n未跟踪的新文件：\n")
		for i, f := range strings.Split(strings.TrimSpace(untracked), "\n") {
			if i >= 30 {
				sb.WriteString("  …\n")
				break
			}
			sb.WriteString("  " + f + "\n")
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

// slashCopy 取最后一条助手回答（agy: /copy 复制到剪贴板）。
//
// 本地不写系统剪贴板：跨平台写入需要额外依赖或平台命令，且在
// SSH/容器里常常静默失败。这里把文本打印出来并给出「怎么复制」的提示，
// 保证在任何环境都可用；配合终端本身的选择复制即可。
func (a *Agent) slashCopy(rest string) string {
	msgs := a.Session.Snapshot()
	last := ""
	for _, m := range msgs {
		if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			last = m.Content
		}
	}
	if last == "" {
		return "当前会话还没有助手回答可复制。"
	}
	// 尝试写入剪贴板；失败不影响主流程（在 SSH / 无桌面环境很常见）
	hint := "（已打印，可直接选中复制）"
	if err := copyToClipboard(last); err == nil {
		hint = fmt.Sprintf("（已复制 %d 字符到剪贴板）", len([]rune(last)))
	}
	return hint + "\n\n" + last
}

// copyToClipboard 尽力而为地写入系统剪贴板。
func copyToClipboard(text string) error {
	var cmd *exec.Cmd
	switch {
	case isWindows():
		cmd = exec.Command("cmd", "/c", "clip")
	case isMacOS():
		cmd = exec.Command("pbcopy")
	default:
		// Linux/WSL：xclip/wl-copy 未必存在，找不到就交给调用方降级
		if p, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command(p)
		} else if p, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command(p, "-selection", "clipboard")
		} else {
			return fmt.Errorf("没有可用的剪贴板工具")
		}
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// ---------- 权限与配置 ----------

// slashPermissions 查看/编辑权限规则（agy: /permissions）。
func (a *Agent) slashPermissions(rest string) string {
	s := a.Runtime.Settings
	arg := strings.TrimSpace(rest)
	if arg == "" {
		var sb strings.Builder
		sb.WriteString("权限规则\n")
		fmt.Fprintf(&sb, "  模式：%s\n", s.Mode)
		fmt.Fprintf(&sb, "  沙箱：%v\n", s.Sandbox)
		fmt.Fprintf(&sb, "  允许危险命令：%v\n", s.AllowDestructive)
		render := func(title string, list []string) {
			if len(list) == 0 {
				fmt.Fprintf(&sb, "  %s：（空）\n", title)
				return
			}
			fmt.Fprintf(&sb, "  %s：\n", title)
			for _, r := range list {
				sb.WriteString("    - " + r + "\n")
			}
		}
		render("允许", s.Allow)
		render("禁止", s.Deny)
		render("总是询问", s.Ask)
		sb.WriteString("\n用法：/permissions allow <规则> | deny <规则> | rm <规则> | mode <模式>")
		return sb.String()
	}
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		return "用法：/permissions allow|deny|rm|mode <值>"
	}
	switch fields[0] {
	case "allow", "deny":
		rule := strings.TrimSpace(strings.TrimPrefix(arg, fields[0]))
		if rule == "" {
			return "用法：/permissions " + fields[0] + " <规则，如 write_file:src/*>"
		}
		if fields[0] == "allow" {
			s.Allow = append(s.Allow, rule)
		} else {
			s.Deny = append(s.Deny, rule)
		}
		return "已添加" + map[string]string{"allow": "允许", "deny": "禁止"}[fields[0]] + "规则：" + rule + "（仅本次会话）"
	case "rm", "remove":
		rule := strings.TrimSpace(strings.TrimPrefix(arg, fields[0]))
		removed := false
		s.Allow, removed = removeRule(s.Allow, rule)
		var r2 bool
		s.Deny, r2 = removeRule(s.Deny, rule)
		if !removed && !r2 {
			return "没有匹配的规则：" + rule
		}
		return "已删除规则：" + rule
	case "mode":
		if len(fields) < 2 {
			return "用法：/permissions mode default|accept-edits|auto|plan|yolo"
		}
		m, ok := ValidMode(fields[1])
		if !ok {
			return "未知模式：" + fields[1]
		}
		s.Mode = m
		a.Session.SetMode(m)
		return "模式已切换为 " + string(m)
	}
	return "未知子命令：" + fields[0] + "（allow/deny/rm/mode）"
}

func removeRule(list []string, rule string) ([]string, bool) {
	out := list[:0]
	removed := false
	for _, r := range list {
		if r == rule {
			removed = true
			continue
		}
		out = append(out, r)
	}
	return out, removed
}

// slashHooks 查看/测试钩子（agy: /hooks）。
func (a *Agent) slashHooks(rest string) string {
	s := a.Runtime.Settings
	if s.Hooks == nil || len(s.Hooks) == 0 {
		return "（没有配置 hooks）\n\n在设置文件里加：\n" +
			`  "hooks": { "PreToolUse": [{ "matcher": "write_file", "command": "echo checking" }] }`
	}
	keys := make([]string, 0, len(s.Hooks))
	for k := range s.Hooks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString("已配置 hooks：\n")
	for _, k := range keys {
		fmt.Fprintf(&sb, "  %s：\n", k)
		for _, h := range s.Hooks[k] {
			matcher := h.Matcher
			if matcher == "" {
				matcher = "*"
			}
			timeout := h.Timeout
			if timeout <= 0 {
				timeout = 30
			}
			fmt.Fprintf(&sb, "    - 匹配 %s → %s（超时 %ds）\n", matcher, h.Command, timeout)
		}
	}
	sb.WriteString("\nPreToolUse 返回非零退出码会拒绝该工具调用。")
	return sb.String()
}

// slashSettings 以精简形式展示可调项（agy: /settings 面板）。
func (a *Agent) slashSettings(rest string) string {
	s := a.Runtime.Settings
	arg := strings.TrimSpace(rest)
	if arg != "" {
		// 支持 `/settings <键> <值>` 快速修改少量常用项
		fields := strings.Fields(arg)
		if len(fields) == 2 {
			switch fields[0] {
			case "autoCompact":
				s.AutoCompact = fields[1] == "true" || fields[1] == "on" || fields[1] == "1"
				return fmt.Sprintf("autoCompact = %v", s.AutoCompact)
			case "compactThreshold":
				if v, err := strconv.ParseFloat(fields[1], 64); err == nil && v > 0 && v <= 1 {
					s.CompactThreshold = v
					return fmt.Sprintf("compactThreshold = %.2f", v)
				}
				return "compactThreshold 需要 (0,1] 之间的小数"
			case "temperature":
				if v, err := strconv.ParseFloat(fields[1], 64); err == nil && v >= 0 && v <= 2 {
					s.Temperature = v
					return fmt.Sprintf("temperature = %.2f", v)
				}
				return "temperature 需要 0-2 之间"
			case "maxTokens":
				if v, err := parseInt(fields[1]); err == nil && v >= 0 {
					s.MaxTokens = v
					return fmt.Sprintf("maxTokens = %d", v)
				}
				return "maxTokens 需要非负整数"
			case "compactAt":
				// 与 compactThreshold 并存：显式 token 数优先于比例。
				if tokens, ok := ParseCompactAt(fields[1]); ok {
					s.CompactAt = fields[1]
					return fmt.Sprintf("compactAt = %s（约 %d token 时压缩）", fields[1], tokens)
				}
				if fields[1] == "off" || fields[1] == "0" {
					s.CompactAt = ""
					return "compactAt 已清除：改回按比例压缩"
				}
				return "compactAt 需要 token 数（700000）、K/M（800K / 0.5M）或百分比（80%）；off 表示清除"
			}
			return "未知设置项：" + fields[0] + "（可用 autoCompact / compactThreshold / compactAt / temperature / maxTokens）"
		}
	}
	var sb strings.Builder
	sb.WriteString("当前设置（会话内可改）：\n")
	fmt.Fprintf(&sb, "  model              %s\n", s.Model)
	fmt.Fprintf(&sb, "  mode               %s\n", s.Mode)
	fmt.Fprintf(&sb, "  effort             %s（预算 %d）\n", s.Effort, thinkingBudget(s))
	fmt.Fprintf(&sb, "  maxTurns           %d\n", maxTurns(s))
	fmt.Fprintf(&sb, "  maxTokens          %d\n", s.MaxTokens)
	fmt.Fprintf(&sb, "  temperature        %.2f\n", s.Temperature)
	fmt.Fprintf(&sb, "  autoCompact        %v\n", s.AutoCompact)
	fmt.Fprintf(&sb, "  compactThreshold   %.2f\n", s.CompactThreshold)
	if tokens, ok := ParseCompactAt(s.CompactAt); ok {
		fmt.Fprintf(&sb, "  compactAt          %s（约 %d token）\n", s.CompactAt, tokens)
	} else {
		fmt.Fprintf(&sb, "  compactAt          %s\n", orEmptyDash(s.CompactAt))
	}
	fmt.Fprintf(&sb, "  showThinking       %v\n", s.ShowThinking)
	fmt.Fprintf(&sb, "  sessionLimit       %d\n", s.SessionLimit)
	fmt.Fprintf(&sb, "  sandbox            %v\n", s.Sandbox)
	fmt.Fprintf(&sb, "  allowDestructive   %v\n", s.AllowDestructive)
	fmt.Fprintf(&sb, "  includeHiddenDirs  %v\n", s.IncludeHiddenDirs)
	fmt.Fprintf(&sb, "  statusLine         %s\n", orDash(s.StatusLine.Command))
	sb.WriteString("\n快速修改：/settings autoCompact off | compactThreshold 0.8 | temperature 0.3 | maxTokens 4096")
	return sb.String()
}

func orEmptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（按比例）"
	}
	return s
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（未配置）"
	}
	return s
}

// ---------- 代码搜索 ----------

// slashCodeSearch 在工作区里搜索（agy: /codesearch，含 /cs、/search 别名）。
//
// 语义对齐 agy：默认把查询当正则，-F/--literal 走字面量，f:/file: 限定路径。
// 之所以强调这点：用户输入 `foo.bar` 时期望的是「字面量」，但正则下
// `.` 会匹配任意字符，命中一堆无关文件。
func (a *Agent) slashCodeSearch(rest string) string {
	arg := strings.TrimSpace(rest)
	if arg == "" {
		return "用法：/codesearch [选项] <查询>\n" +
			"  -F, --literal   按字面量匹配（不解释正则）\n" +
			"  f:<glob>        限定路径，如 f:*.go  或 f:internal/**\n" +
			"  例：/codesearch -F TODO  f:internal/agentcore/*.go"
	}
	literal := false
	var globs []string
	var parts []string
	for _, f := range strings.Fields(arg) {
		switch {
		case f == "-F" || f == "--literal":
			literal = true
		case strings.HasPrefix(f, "f:") || strings.HasPrefix(f, "file:"):
			g := strings.TrimPrefix(strings.TrimPrefix(f, "f:"), "file:")
			if g != "" {
				globs = append(globs, g)
			}
		default:
			parts = append(parts, f)
		}
	}
	query := strings.Join(parts, " ")
	if query == "" {
		return "请给出搜索内容。"
	}
	var re *regexp.Regexp
	if !literal {
		var err error
		re, err = regexp.Compile(query)
		if err != nil {
			return "正则无效：" + err.Error() + "\n（想按字面量搜索请加 -F）"
		}
	}
	hits := searchWorkspace(a.Runtime.WorkDir, query, re, globs, a.Runtime.Settings, 80)
	if len(hits) == 0 {
		return fmt.Sprintf("没有匹配：%s%s", query, globHint(globs))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "找到 %d 处匹配（%s%s）：\n", len(hits), query, globHint(globs))
	for _, h := range hits {
		fmt.Fprintf(&sb, "  %s:%d: %s\n", h.File, h.Line, oneLine(h.Text, 160))
	}
	if len(hits) >= 80 {
		sb.WriteString("  …（已截断，请缩小范围）\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func globHint(globs []string) string {
	if len(globs) == 0 {
		return ""
	}
	return "，限定 " + strings.Join(globs, " ")
}

type searchHit struct {
	File string
	Line int
	Text string
}

// searchWorkspace 在工作目录里做文本搜索（跳过 .git、node_modules 与隐藏目录）。
func searchWorkspace(root, query string, re *regexp.Regexp, globs []string,
	s *Settings, limit int) []searchHit {
	var hits []searchHit
	includeHidden := s != nil && s.IncludeHiddenDirs
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if len(hits) >= limit {
			return filepath.SkipAll
		}
		name := info.Name()
		if info.IsDir() {
			if name == ".git" || name == "node_modules" || name == "dist" || name == "__pycache__" {
				return filepath.SkipDir
			}
			if !includeHidden && strings.HasPrefix(name, ".") && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		// 跳过明显的大二进制/构建产物
		if info.Size() > 2<<20 {
			return nil
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".pdf", ".zip", ".gz",
			".exe", ".dll", ".so", ".dylib", ".db", ".wal", ".shm", ".woff", ".woff2", ".ttf":
			return nil
		}
		if len(globs) > 0 {
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			matched := false
			for _, g := range globs {
				if ok, _ := filepath.Match(g, filepath.Base(path)); ok {
					matched = true
					break
				}
				if ok, _ := filepath.Match(g, rel); ok {
					matched = true
					break
				}
				if strings.Contains(rel, strings.TrimSuffix(strings.TrimPrefix(g, "*"), "/*")) && strings.Contains(g, "**") {
					matched = true
					break
				}
			}
			if !matched {
				return nil
			}
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for i, line := range strings.Split(string(b), "\n") {
			if len(hits) >= limit {
				break
			}
			hit := false
			if re != nil {
				hit = re.MatchString(line)
			} else {
				hit = strings.Contains(line, query)
			}
			if hit {
				rel, _ := filepath.Rel(root, path)
				hits = append(hits, searchHit{File: filepath.ToSlash(rel), Line: i + 1, Text: strings.TrimSpace(line)})
			}
		}
		return nil
	})
	return hits
}

// ---------- 外部编辑器与其它 ----------

// slashOpen 用外部编辑器打开文件（agy: /open）。
func (a *Agent) slashOpen(rest string) string {
	arg := strings.TrimSpace(rest)
	if arg == "" {
		return "用法：/open <文件路径>（用 $EDITOR / $VISUAL 指定的编辑器打开）"
	}
	path := arg
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.Runtime.WorkDir, path)
	}
	if _, err := os.Stat(path); err != nil {
		return "文件不存在：" + path
	}
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		return "未设置 $EDITOR / $VISUAL，无法确定要用的编辑器。\n文件：" + path
	}
	// 编辑器带参数（如 "code -w"）时需要拆分；Windows 路径含空格时用引号包裹
	fields := splitEditorCommand(editor)
	if len(fields) == 0 {
		return "无法解析编辑器命令：" + editor
	}
	cmd := exec.Command(fields[0], append(fields[1:], path)...)
	cmd.Dir = a.Runtime.WorkDir
	if err := cmd.Start(); err != nil {
		return "启动编辑器失败：" + err.Error() + "\n命令：" + editor
	}
	go func() { _ = cmd.Wait() }()
	return "已用 " + editor + " 打开：" + path
}

// splitEditorCommand 按空白拆分，但保留被引号包裹的部分（Windows 路径常见）。
func splitEditorCommand(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := rune(0)
	for _, r := range s {
		switch {
		case inQuote != 0:
			if r == inQuote {
				inQuote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			inQuote = r
		case r == ' ' || r == '\t':
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// slashChangelog 展示内置变更记录。
func (a *Agent) slashChangelog(rest string) string {
	return changelogText(60)
}

// slashAgents 列出内置 Agent 与子代理状态（agy: /agents）。
func (a *Agent) slashAgents(rest string) string {
	var sb strings.Builder
	sb.WriteString("当前 Agent：fusion（内置，无需 Google 登录）\n")
	fmt.Fprintf(&sb, "模型：%s    模式：%s\n", a.Session.Model, a.Runtime.Settings.Mode)
	subs := a.subagentSnapshot()
	if len(subs) == 0 {
		sb.WriteString("\n（本次会话还没有子代理任务）\n")
		sb.WriteString("让主代理调用 task_agent 工具即可派生只读子代理（最多一层）。")
		return sb.String()
	}
	sb.WriteString("\n子代理：\n")
	for _, s := range subs {
		state := s.Status
		if state == "" {
			state = "已结束"
		}
		fmt.Fprintf(&sb, "  %-10s %-10s %s\n", s.ID, state, oneLine(s.Prompt, 60))
	}
	return strings.TrimRight(sb.String(), "\n")
}

// subagentSnapshot 返回子代理记录副本（并发安全）。
func (a *Agent) subagentSnapshot() []subagentRun {
	a.subMu.Lock()
	defer a.subMu.Unlock()
	out := make([]subagentRun, 0, len(a.subs))
	for _, s := range a.subs {
		if s == nil {
			continue
		}
		out = append(out, *s)
	}
	return out
}

// slashPlugin 在 REPL 里管理插件（agy: /plugin）。
func (a *Agent) slashPlugin(rest string) string {
	plat := strings.TrimSpace(rest)
	fields := strings.Fields(plat)
	if len(fields) == 0 || fields[0] == "list" {
		items, err := ListPlugins()
		if err != nil {
			return "读取插件失败：" + err.Error()
		}
		if len(items) == 0 {
			return "（没有安装插件）\n\n安装：/plugin install <本地目录>\n" +
				"插件目录需含 plugin.json 与 skills/<名字>/SKILL.md"
		}
		var sb strings.Builder
		sb.WriteString("已安装插件：\n")
		for _, p := range items {
			state := "已禁用"
			if p.Enabled {
				state = "已启用"
			}
			if p.RegistryOnly {
				state = "目录缺失"
			}
			fmt.Fprintf(&sb, "  %-20s %-10s %s  %s\n", p.Name, p.Version, state, oneLine(p.Description, 40))
		}
		sb.WriteString("\n/plugin install|uninstall|enable|disable|validate <名字或目录>")
		return strings.TrimRight(sb.String(), "\n")
	}
	sub := fields[0]
	arg := strings.TrimSpace(strings.TrimPrefix(plat, sub))
	switch sub {
	case "install":
		if arg == "" {
			return "用法：/plugin install <本地目录>"
		}
		p, err := InstallPlugin(arg)
		if err != nil {
			return "安装失败：" + err.Error()
		}
		a.Runtime.skills = LoadSkills(a.Runtime.WorkDir, a.Runtime.Settings)
		return "已安装 " + p.Name + " " + p.Version + "（技能已重新加载）"
	case "uninstall", "remove", "rm":
		if err := UninstallPlugin(arg); err != nil {
			return "卸载失败：" + err.Error()
		}
		a.Runtime.skills = LoadSkills(a.Runtime.WorkDir, a.Runtime.Settings)
		return "已卸载 " + arg
	case "enable", "disable":
		on := sub == "enable"
		if _, err := SetPluginEnabled(arg, on); err != nil {
			return err.Error()
		}
		a.Runtime.skills = LoadSkills(a.Runtime.WorkDir, a.Runtime.Settings)
		if on {
			return "已启用 " + arg + "（技能已重新加载）"
		}
		return "已禁用 " + arg + "（技能已重新加载）"
	case "validate":
		dir := arg
		if dir == "" {
			dir = a.Runtime.WorkDir
		}
		problems, err := ValidatePlugin(dir, true)
		if err != nil {
			return "校验失败：" + err.Error()
		}
		if len(problems) == 0 {
			return "✓ 清单与文件结构正常"
		}
		return "✗ " + strings.Join(problems, "\n✗ ")
	}
	return "未知子命令：" + sub + "（list/install/uninstall/enable/disable/validate）"
}

// changelogText 读取 CHANGELOG.md（不存在时给出可读的替代信息）。
func changelogText(maxLines int) string {
	candidates := []string{"CHANGELOG.md", filepath.Join("docs", "changelog.md")}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "CHANGELOG.md"))
	}
	for _, c := range candidates {
		b, err := os.ReadFile(c)
		if err == nil && len(b) > 0 {
			lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
			if len(lines) > maxLines {
				lines = append(lines[:maxLines], "…（完整内容见 "+c+"）")
			}
			return strings.Join(lines, "\n")
		}
	}
	return "尚未生成 CHANGELOG.md。\n版本演进见 docs/ 下的需求/部署/审计文档，以及仓库根目录的 版本改进-*.txt。"
}

func isWindows() bool { return os.PathSeparator == '\\' }

// isMacOS 用 runtime.GOOS 判断：用文件探测（/System/...）在沙箱或
// 最小镜像里会误判，而这个仅用于选择剪贴板命令，判断错会导致复制失败。
func isMacOS() bool { return runtime.GOOS == "darwin" }

var _ = time.Now
var _ = sort.Strings