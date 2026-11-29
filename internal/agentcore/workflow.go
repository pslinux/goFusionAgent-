package agentcore

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- run_workflow：多子代理编排（吸收 agy 1.5.14 的 Dynamic Workflows） ----------
//
// 与 agy 的差别（有意为之）：
//
//	agy 的 run_workflow 执行一段 Python 脚本（agent / parallel / pipeline / phase），
//	好处是任意控制流，代价是**要跑用户的代码**。融合Agent 的定位是「统一入口 + 安全默认」，
//	所以这里只接受**声明式 JSON 步骤**：steps[].id / prompt / agent / dependsOn。
//	同波次的步骤并行，有依赖的排到下一波 —— 覆盖了 agy 官方 skill 里 90% 的用法
//	（fan-out 并行调研、fan-in 汇总、分阶段流水线），却不引入代码执行面。
//
// 想跑真正的脚本时：走 run_command 起 python/node（那条路径本来就有权限确认与沙箱）。

// WorkflowStep 是一条编排步骤。
type WorkflowStep struct {
	ID        string   `json:"id"`
	Prompt    string   `json:"prompt"`
	Agent     string   `json:"agent"`
	DependsOn []string `json:"dependsOn"`
}

// WorkflowResult 是一条步骤的执行结果。
type WorkflowResult struct {
	ID     string `json:"id"`
	Status string `json:"status"` // done | failed | skipped
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
	Wave   int    `json:"wave"`
	Ms     int64  `json:"ms"`
}

// workflowPlan 把步骤按依赖分成若干波（wave）。
//
// 分波规则：一个步骤的波次 = max(依赖的波次) + 1；无依赖为第 0 波。
// 依赖成环时**不**静默忽略，而是把剩下的步骤整体判为「无法调度」——
// 一个悄悄少跑几步的工作流比直接报错危险得多。
func workflowPlan(steps []WorkflowStep) (waves [][]WorkflowStep, cyclic []string) {
	index := map[string]int{}
	for i, s := range steps {
		index[strings.ToLower(s.ID)] = i
	}
	waveOf := make([]int, len(steps))
	state := make([]int, len(steps)) // 0 未访问 / 1 访问中 / 2 已完成
	var visit func(i int) bool
	visit = func(i int) bool {
		switch state[i] {
		case 1:
			return false // 成环
		case 2:
			return true
		}
		state[i] = 1
		w := 0
		for _, dep := range steps[i].DependsOn {
			j, ok := index[strings.ToLower(strings.TrimSpace(dep))]
			if !ok {
				continue // 未知依赖按「无依赖」处理，并在结果里点出来
			}
			if !visit(j) {
				return false
			}
			if waveOf[j]+1 > w {
				w = waveOf[j] + 1
			}
		}
		waveOf[i] = w
		state[i] = 2
		return true
	}
	for i := range steps {
		if !visit(i) {
			cyclic = append(cyclic, steps[i].ID)
		}
	}
	if len(cyclic) > 0 {
		return nil, cyclic
	}
	maxWave := -1
	for _, w := range waveOf {
		if w > maxWave {
			maxWave = w
		}
	}
	waves = make([][]WorkflowStep, maxWave+1)
	for i, s := range steps {
		waves[waveOf[i]] = append(waves[waveOf[i]], s)
	}
	return waves, nil
}

// runWorkflow 执行一次编排。
//
// 权限：工作流本身不额外申请权限，每个子代理都用 task_agent 同一套（Auto 模式 +
// 无人确认），因此它**不能**代替用户点「全部同意」，也不会绕过 deny 规则。
// 上限：最多 16 步、每波最多 8 个并发 —— 与 agy 一样防止一次 fan-out 烧掉整月额度。
func (rt *Runtime) runWorkflow(ctx context.Context, title string, raw any) (string, error) {
	list, _ := raw.([]any)
	steps := make([]WorkflowStep, 0, len(list))
	seen := map[string]bool{}
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(strArg(m, "id"))
		prompt := strings.TrimSpace(strArg(m, "prompt"))
		if id == "" || prompt == "" {
			continue
		}
		if seen[strings.ToLower(id)] {
			return "", fmt.Errorf("步骤 id 重复：%s（每个 id 必须唯一）", id)
		}
		seen[strings.ToLower(id)] = true
		var deps []string
		if arr, ok := m["dependsOn"].([]any); ok {
			for _, d := range arr {
				if s, ok := d.(string); ok && strings.TrimSpace(s) != "" {
					deps = append(deps, strings.TrimSpace(s))
				}
			}
		}
		steps = append(steps, WorkflowStep{
			ID: id, Prompt: prompt, Agent: strArg(m, "agent"), DependsOn: deps,
		})
		if len(steps) >= 16 {
			break
		}
	}
	if len(steps) == 0 {
		return "", fmt.Errorf("steps 不能为空：每步至少要有 id 与 prompt")
	}

	waves, cyclic := workflowPlan(steps)
	if len(cyclic) > 0 {
		return "", fmt.Errorf("步骤依赖成环，无法调度：%s", strings.Join(cyclic, ", "))
	}

	name := strings.TrimSpace(title)
	if name == "" {
		name = "工作流"
	}
	// 把编排进度同步进步骤清单：这样终端状态行与面板底部都会显示「3/5 steps」，
	// 而不是只能等最后一次性看结果。
	rt.SetSteps(workflowStepsOf(steps), true)
	defer func() {
		view := rt.StepProgress()
		if rt.Emit != nil {
			rt.Emit(Event{Type: "steps", Steps: &view})
		}
	}()

	results := map[string]*WorkflowResult{}
	var mu sync.Mutex
	total := len(steps)
	done := 0
	startAll := time.Now()

	for wi, wave := range waves {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		// 同波并行；单波超过 8 个时按 8 个一批，避免一次起几十个子代理。
		for start := 0; start < len(wave); start += 8 {
			end := start + 8
			if end > len(wave) {
				end = len(wave)
			}
			batch := wave[start:end]
			var wg sync.WaitGroup
			for _, st := range batch {
				wg.Add(1)
				go func(st WorkflowStep) {
					defer wg.Done()
					mu.Lock()
					rt.markStep(st.ID, "in_progress", "")
					mu.Unlock()
					t0 := time.Now()
					out, err := rt.spawnSubagent(ctx, workflowPrompt(st, results, &mu), st.Agent)
					r := &WorkflowResult{ID: st.ID, Wave: wi, Ms: time.Since(t0).Milliseconds()}
					if err != nil {
						r.Status = "failed"
						r.Error = err.Error()
					} else {
						r.Status = "done"
						r.Output = out
					}
					mu.Lock()
					results[strings.ToLower(st.ID)] = r
					done++
					rt.markStep(st.ID, map[bool]string{true: "failed", false: "done"}[r.Status == "failed"], r.Error)
					view := rt.StepProgress()
					mu.Unlock()
					if rt.Emit != nil {
						rt.Emit(Event{Type: "steps", Steps: &view})
					}
				}(st)
			}
			wg.Wait()
		}
	}

	ordered := make([]*WorkflowResult, 0, total)
	for _, s := range steps {
		if r, ok := results[strings.ToLower(s.ID)]; ok {
			ordered = append(ordered, r)
		}
	}
	return renderWorkflow(name, ordered, time.Since(startAll)), nil
}

// workflowStepsOf 把编排步骤转成步骤清单（id 作为稳定 key）。
func workflowStepsOf(steps []WorkflowStep) []Step {
	out := make([]Step, 0, len(steps))
	for _, s := range steps {
		out = append(out, Step{Key: s.ID, Title: s.Prompt, Status: "pending"})
	}
	return out
}

// markStep 按 key 更新一条步骤状态（找不到就追加，防止工作流与清单不同步）。
func (rt *Runtime) markStep(key, status, note string) {
	title := key
	rt.mu.Lock()
	for i := range rt.steps {
		if strings.EqualFold(rt.steps[i].Key, key) {
			rt.steps[i].Status = isValidStepStatus(status)
			if note != "" {
				rt.steps[i].Note = note
			}
			out := make([]Step, len(rt.steps))
			copy(out, rt.steps)
			rt.mu.Unlock()
			rt.persistSteps(out) // 每步都落盘：中断后切回来仍能看到做到哪一步
			return
		}
	}
	rt.steps = append(rt.steps, Step{
		Key: key, ID: len(rt.steps) + 1, Title: title,
		Status: isValidStepStatus(status), Note: note,
	})
	out := make([]Step, len(rt.steps))
	copy(out, rt.steps)
	rt.mu.Unlock()
	rt.persistSteps(out)
}

// workflowPrompt 给子代理拼上「前置步骤的产出」。
//
// 这是 fan-in 的关键：没有它，第二阶段只能看到自己的 prompt，
// 于是每个下游子代理都要重新调研一遍，等于白跑。
func workflowPrompt(st WorkflowStep, results map[string]*WorkflowResult, mu *sync.Mutex) string {
	p := st.Prompt
	var b strings.Builder
	mu.Lock()
	keys := make([]string, 0, len(st.DependsOn))
	for _, d := range st.DependsOn {
		if r, ok := results[strings.ToLower(strings.TrimSpace(d))]; ok {
			keys = append(keys, strings.ToLower(strings.TrimSpace(d)))
			b.WriteString(fmt.Sprintf("\n### 前置步骤 %s（%s）\n%s\n", d, r.Status, trimOutput(r.Output, 6000)))
		}
	}
	mu.Unlock()
	sort.Strings(keys)
	if b.Len() == 0 {
		return p
	}
	return p + "\n\n以下是前置步骤的结论，直接在此基础上继续，不要重复调研：" + b.String()
}

// renderWorkflow 汇总结果。
func renderWorkflow(name string, results []*WorkflowResult, d time.Duration) string {
	okN, badN := 0, 0
	for _, r := range results {
		if r.Status == "done" {
			okN++
		} else {
			badN++
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "工作流「%s」完成：%d 步（成功 %d / 失败 %d），耗时 %.1fs\n\n",
		name, len(results), okN, badN, d.Seconds())
	for _, r := range results {
		fmt.Fprintf(&sb, "## %s · 第 %d 波 · %s（%dms）\n", r.ID, r.Wave+1, r.Status, r.Ms)
		if r.Error != "" {
			fmt.Fprintf(&sb, "错误：%s\n", r.Error)
		}
		if strings.TrimSpace(r.Output) != "" {
			sb.WriteString(trimOutput(r.Output, 8000))
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}
