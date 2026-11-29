package agentcore

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ---------- 步骤清单（吸收 agy 1.5.16 的 update_steps 实时清单） ----------

// Step 是一条可勾选的执行步骤。
//
// 与 Todo 的分工（这是 v4.0.0 的设计决定，不要合并两者）：
//   - Todo 是「用户可见的待办清单」，模型自己维护，条目可以随意增删；
//   - Step 是「本轮计划的步骤」，由 update_steps 写入，编号稳定、只做状态流转，
//     界面上的进度（N/M steps）与终端状态行都以它为准。
//
// 为什么要拆开：agy 1.5.16 把状态行改成「完成/总数 + 最多 7 行清单」，
// 若沿用 todo 的覆盖式写入，「插一条新待办」会让已经跑完的步骤序号全体漂移，
// 进度看起来倒退。Step 用 Key 做身份、按 Key 合并，序号才不会跳。
type Step struct {
	Key    string `json:"key,omitempty"`
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // pending | in_progress | done | skipped | failed
	Note   string `json:"note,omitempty"`
}

// StepView 是给界面/状态行的渲染结果（N/M + 清单 + 折叠行）。
type StepView struct {
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Failed    int    `json:"failed"`
	Skipped   int    `json:"skipped"`
	Running   int    `json:"running"`
	Current   string `json:"current,omitempty"`
	Label     string `json:"label"`     // 例如 "3/7 steps · 1 failed"
	Earlier   int    `json:"earlier"`   // 前面折叠了多少条
	More      int    `json:"more"`      // 后面还有多少条
	AllDone   bool   `json:"allDone"`   // 全部结束（含失败/跳过）
	Checklist []Step `json:"checklist"` // 最多 7 条，供状态行展示
}

// maxVisibleSteps 是状态行里最多显示的步骤数（对齐 agy：7 条，多出的折叠）。
const maxVisibleSteps = 7

// isValidStepStatus 归一化步骤状态；未知状态按 pending 处理，不静默丢弃。
func isValidStepStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "done", "completed", "complete", "ok", "finished":
		return "done"
	case "in_progress", "in-progress", "running", "doing", "active", "current":
		return "in_progress"
	case "skipped", "skip":
		return "skipped"
	case "failed", "error", "fail":
		return "failed"
	default:
		return "pending"
	}
}

// normalizeSteps 清理模型传来的步骤列表。
//
// 两条硬约束：
//   - 标题为空的行丢弃（空行占位会让 N/M 的 M 虚高，进度永远到不了 100%）；
//   - 超过 60 步截断（防止模型刷屏把上下文和界面都撑爆）。
func normalizeSteps(in []Step) []Step {
	out := make([]Step, 0, len(in))
	for _, s := range in {
		title := strings.TrimSpace(s.Title)
		if title == "" {
			continue
		}
		out = append(out, Step{
			Key:    strings.TrimSpace(s.Key),
			Title:  title,
			Status: isValidStepStatus(s.Status),
			Note:   strings.TrimSpace(s.Note),
		})
		if len(out) >= 60 {
			break
		}
	}
	return out
}

// mergeSteps 按 Key（没有 Key 时按标题）合并到已有清单：老步骤保持编号与顺序，
// 新步骤追加到末尾，缺失的老步骤原样保留（不会被一次覆盖悄悄抹掉）。
func mergeSteps(old []Step, in []Step) []Step {
	byKey := map[string]int{}
	resolve := func(s Step) string {
		if s.Key != "" {
			return "k:" + strings.ToLower(s.Key)
		}
		return "t:" + strings.ToLower(strings.TrimSpace(s.Title))
	}
	for i, s := range old {
		byKey[resolve(s)] = i
	}
	merged := make([]Step, len(old))
	copy(merged, old)
	for _, s := range in {
		k := resolve(s)
		if i, ok := byKey[k]; ok {
			merged[i].Title = s.Title
			merged[i].Status = s.Status
			merged[i].Note = s.Note
			if s.Key != "" {
				merged[i].Key = s.Key
			}
			continue
		}
		byKey[k] = len(merged)
		merged = append(merged, s)
	}
	for i := range merged {
		merged[i].ID = i + 1
	}
	return merged
}

// SetSteps 覆盖或合并本轮步骤清单。
//
// replace=true 时整份替换（模型明确说「这是新的计划」）；
// replace=false 时按 Key 合并（模型只上报变化的那几条，序号不跳）。
func (rt *Runtime) SetSteps(in []Step, replace bool) []Step {
	in = normalizeSteps(in)
	rt.mu.Lock()
	if replace {
		rt.steps = in
	} else {
		rt.steps = mergeSteps(rt.steps, in)
	}
	for i := range rt.steps {
		rt.steps[i].ID = i + 1
	}
	out := make([]Step, len(rt.steps))
	copy(out, rt.steps)
	rt.mu.Unlock()
	// 写回会话：否则刷新/切会话后进度条消失（E2E 真 DOM 断言抓到过）。
	rt.persistSteps(out)
	return out
}

// Steps 返回当前步骤清单副本。
func (rt *Runtime) Steps() []Step {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]Step, len(rt.steps))
	copy(out, rt.steps)
	return out
}

// ClearSteps 清空清单（新一轮计划开始时用）。
func (rt *Runtime) ClearSteps() {
	rt.mu.Lock()
	rt.steps = nil
	rt.mu.Unlock()
	rt.persistSteps(nil)
}

// RestoreSteps 从会话里恢复步骤清单（新建 Runtime 时调用）。
//
// 不走 SetSteps：那里会做 merge/normalize，恢复时应当**原样**放回 ——
// 已经持久化的状态再"归一"一次，只会把上次的 ID/顺序改掉。
func (rt *Runtime) RestoreSteps(in []Step) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.steps = make([]Step, len(in))
	copy(rt.steps, in)
	for i := range rt.steps {
		rt.steps[i].ID = i + 1
	}
}

// persist 把步骤清单写回会话（有会话才写）。
//
// 必须在**持锁之外**调用 Session.Append 一类的方法吗？不需要：Session 自己带锁，
// 且这里只写 Steps 字段，不与 rt.mu 形成环（调用点都在释放 rt.mu 之后）。
func (rt *Runtime) persistSteps(steps []Step) {
	if rt == nil || rt.Session == nil {
		return
	}
	rt.Session.SetSteps(steps)
}

// StepProgress 汇总进度，并生成状态行可用的「可见窗口」。
//
// 窗口规则（与 agy 一致的心智模型：你只关心「正在做什么」和「还剩几件」）：
//   - 还没跑完时，窗口以第一个未完成步骤为中心；
//   - 全部结束后显示最后 7 条（这样收尾时能看到完整结果）。
func (rt *Runtime) StepProgress() StepView {
	steps := rt.Steps()
	v := StepView{Total: len(steps), Checklist: []Step{}}
	if len(steps) == 0 {
		// 空清单也算「已结束」：否则前端 `v-if="total>0 && !allDone"` 在
		// 清空后仍会认为有进度要显示，出现一条空进度条。
		// （实测抓到的：断言 `total==0 && allDone==true` 第一次跑就红。）
		v.AllDone = true
		return v
	}
	firstOpen := -1
	for i, s := range steps {
		switch s.Status {
		case "done":
			v.Done++
		case "failed":
			v.Failed++
		case "skipped":
			v.Skipped++
		case "in_progress":
			v.Running++
			if v.Current == "" {
				v.Current = s.Title
			}
		}
		if firstOpen < 0 && s.Status != "done" && s.Status != "skipped" {
			firstOpen = i
		}
	}
	v.AllDone = v.Done+v.Failed+v.Skipped == len(steps)
	if v.Current == "" && !v.AllDone && firstOpen >= 0 {
		v.Current = steps[firstOpen].Title
	}

	v.Label = fmt.Sprintf("%d/%d steps", v.Done, len(steps))
	if v.Failed > 0 {
		v.Label += fmt.Sprintf(" · %d failed", v.Failed)
	}
	if v.Skipped > 0 {
		v.Label += fmt.Sprintf(" · %d skipped", v.Skipped)
	}

	start := 0
	if len(steps) > maxVisibleSteps {
		if firstOpen < 0 {
			start = len(steps) - maxVisibleSteps
		} else {
			start = firstOpen - 1 // 留一条「刚刚做完」在前面，便于对照
			if start < 0 {
				start = 0
			}
			if start+maxVisibleSteps > len(steps) {
				start = len(steps) - maxVisibleSteps
			}
		}
	}
	end := start + maxVisibleSteps
	if end > len(steps) {
		end = len(steps)
	}
	v.Earlier = start
	v.More = len(steps) - end
	v.Checklist = steps[start:end]
	return v
}

// renderSteps 渲染完整清单（工具返回值用：模型需要看到全部，而不是 7 条窗口）。
func (rt *Runtime) renderSteps() string {
	steps := rt.Steps()
	if len(steps) == 0 {
		return "（步骤清单为空）"
	}
	v := rt.StepProgress()
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n", v.Label)
	mark := map[string]string{
		"pending": "[ ]", "in_progress": "[~]", "done": "[x]", "skipped": "[-]", "failed": "[!]",
	}
	for _, s := range steps {
		m := mark[s.Status]
		if m == "" {
			m = "[ ]"
		}
		fmt.Fprintf(&sb, "%s %d. %s", m, s.ID, s.Title)
		if s.Note != "" {
			fmt.Fprintf(&sb, " — %s", oneLine(s.Note, 120))
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

// ---------- 全局技能目录（吸收 agy 1.5.16 的 ~/.agents/skills） ----------

// AgentsSkillsDir 返回跨工具约定的用户级技能目录 `~/.agents/skills`。
//
// 为什么单独抽出来：agy 1.5.16 起会在这里发现 Agent Skills，
// 而我们的 `~/.fusion/skills` 只有融合Agent 自己认。两者都读，
// 用户从别的工具搬来的技能就不用再拷一遍。
func AgentsSkillsDir() string {
	base, err := os.UserHomeDir()
	if err != nil || base == "" {
		return ""
	}
	return filepath.Join(base, ".agents", "skills")
}

// SkillSourceLegend 返回技能来源的可读名（界面与 /skills 用）。
func SkillSourceLegend() map[string]string {
	return map[string]string{
		"project":  "项目 .fusion/skills",
		"project2": "项目 .agent/skills",
		"user":     "用户 ~/.fusion/skills",
		"agents":   "用户 ~/.agents/skills",
		"extra":    "--add-dir 额外目录",
		"plugin":   "已启用插件",
	}
}

// listSkillDirs 列出某个根下的技能目录名（用于诊断与状态接口）。
func listSkillDirs(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), "SKILL.md")); err != nil {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// SkillRoots 返回实际参与加载的技能根目录（含来源标签），供面板诊断展示。
func SkillRoots(workDir string, s *Settings) []map[string]string {
	roots := []struct{ dir, source string }{
		{filepath.Join(workDir, ".fusion", "skills"), "project"},
		{filepath.Join(workDir, ".agent", "skills"), "project2"},
		{filepath.Join(Home(), "skills"), "user"},
	}
	if d := AgentsSkillsDir(); d != "" {
		roots = append(roots, struct{ dir, source string }{d, "agents"})
	}
	if s != nil {
		for _, extra := range s.ExtraDirs {
			roots = append(roots, struct{ dir, source string }{filepath.Join(extra, ".fusion", "skills"), "extra"})
		}
	}
	for _, r := range PluginSkillRoots() {
		roots = append(roots, struct{ dir, source string }{r.dir, "plugin"})
	}
	legend := SkillSourceLegend()
	out := make([]map[string]string, 0, len(roots))
	for _, r := range roots {
		out = append(out, map[string]string{
			"dir": r.dir, "source": r.source,
			"label": legend[r.source], "count": strconv.Itoa(len(listSkillDirs(r.dir))),
		})
	}
	return out
}

// KeepAliveStatePath 返回当前工作目录的状态文件路径。
//
// 只**读**它（面板与 CLI 各自注入），不写：协议规定 STATE.md 是唯一状态源，
// 工具不得替用户覆盖 —— 步骤清单是过程量，混进状态文件会让「下一步」被冲掉。
func KeepAliveStatePath(workDir string) string {
	return filepath.Join(workDir, ".fusion", "keepalive", "STATE.md")
}
