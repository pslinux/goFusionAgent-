package api

import (
	"net/http"
	"time"

	"fusionagent/internal/config"
)

// RepairStep 是修复过程中的一步。
type RepairStep struct {
	Action  string `json:"action"`
	Label   string `json:"label"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
	Changed bool   `json:"changed"`
	Ms      int64  `json:"ms"`
}

// RepairResult 是一次修复的结果。
type RepairResult struct {
	OK         bool         `json:"ok"`
	AgentID    string       `json:"agentId"`
	Steps      []RepairStep `json:"steps"`
	Before     DiagReport   `json:"before"`
	After      DiagReport   `json:"after"`
	Fixed      bool         `json:"fixed"`
	Summary    string       `json:"summary"`
	DurationMS int64        `json:"durationMs"`
	// ManualSteps 是自动化无法完成、需要用户处理的事项
	ManualSteps []string `json:"manualSteps"`
}

// handleDiagnose 体检：GET /api/agents/:id/diagnose?deep=1
func (s *Server) handleDiagnose(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	a, ok := s.agents.Get(id)
	if !ok {
		writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
		return
	}
	deep := r.URL.Query().Get("deep") == "1"
	rep := s.diagAgent(a, deep)
	if rep.Verdict != "ok" {
		s.auditReq(r, "agent.diagnose", id, map[string]interface{}{
			"verdict": rep.Verdict, "summary": rep.Summary,
		}, "warn", 0)
	}
	writeJSON(w, 200, rep)
}

// handleRepair 一键修复：POST /api/agents/:id/repair
// 按诊断结果执行修复剧本：修配置 → 修模型/提供方 → 必要时升级 → 复测。
func (s *Server) handleRepair(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	a, ok := s.agents.Get(id)
	if !ok {
		writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
		return
	}
	start := time.Now()
	before := s.diagAgent(a, false)

	res := RepairResult{AgentID: id, Before: before}
	add := func(st RepairStep) { res.Steps = append(res.Steps, st) }

	cfg := s.store.Get()
	// 记录修复前的配置，便于失败时回滚
	oldCfg := *cfg
	cfgDirty := false

	// 步骤 1：修模型 / 提供方（把 Agent 绑到实际启用的提供方与模型）
	if prov, model, ok := resolveProviderForAgent(cfg, a); ok {
		var target *config.Agent
		for i := range cfg.Agents {
			if cfg.Agents[i].ID == id {
				target = &cfg.Agents[i]
				break
			}
		}
		if target != nil {
			t0 := time.Now()
			changed := false
			if target.ProviderID != prov.ID {
				target.ProviderID = prov.ID
				changed = true
			}
			if model != "" && target.Model != model {
				target.Model = model
				changed = true
			}
			if changed {
				cfgDirty = true
			}
			detail := "提供方 " + prov.ID + "，模型 " + emptyDash(model)
			if !changed {
				detail = "已是最优配置（" + detail + "）"
			}
			add(RepairStep{Action: "fix_model", Label: "校准模型与提供方", OK: true,
				Detail: detail, Changed: changed, Ms: time.Since(t0).Milliseconds()})
		}
	} else {
		add(RepairStep{Action: "fix_model", Label: "校准模型与提供方", OK: false,
			Detail: "没有启用的提供方：请先在「模型网关」里启用至少一个提供方并填好 BaseURL/Key"})
		res.ManualSteps = append(res.ManualSteps, "在「模型网关」页面启用至少一个提供方")
	}

	// 步骤 2：重写配置文件（仅对有可写配置文件的工具）
	plan := buildAgentConfigPlan(cfg, a)
	if plan.Path != "" && !plan.Manual {
		t0 := time.Now()
		if err := writeAgentConfig(plan); err != nil {
			add(RepairStep{Action: "fix_config", Label: "重写配置文件", OK: false,
				Detail: "写入 " + plan.Path + " 失败：" + err.Error(), Ms: time.Since(t0).Milliseconds()})
		} else {
			add(RepairStep{Action: "fix_config", Label: "重写配置文件", OK: true,
				Detail: "已写入 " + plan.Path + "（旧文件备份为 .bak）", Changed: true,
				Ms: time.Since(t0).Milliseconds()})
		}
	} else if plan.Path != "" && plan.Manual {
		add(RepairStep{Action: "fix_config", Label: "重写配置文件", OK: true,
			Detail: "该工具需手动配置，已生成指引：" + plan.Path})
		res.ManualSteps = append(res.ManualSteps, "按指引手动配置 "+plan.Path)
	} else {
		add(RepairStep{Action: "fix_config", Label: "重写配置文件", OK: true,
			Detail: "该工具通过环境变量注入，无需配置文件"})
	}

	// 步骤 3：命令缺失 → 同步安装（仅识别到的包管理器）
	if _, err := lookPath(a.Command); err != nil && a.Command != "__self__" {
		inst := installPlan(a)
		if inst.Command != "" {
			t0 := time.Now()
			out, err := runShell(inst.Command, 10*time.Minute)
			// 关键：安装命令返回 0 不等于「命令现在可用」。
			// 必须真的重新查一次 PATH —— 否则会出现「界面显示安装成功，
			// 但 Agent 依然不可用」的假成功（用户实际遇到过）。
			newPath, lookErr := lookPath(a.Command)
			installed := err == nil && lookErr == nil
			st := RepairStep{Action: "install", Label: "安装 Agent", Changed: installed,
				Detail: inst.Command + "\n" + trimForDisplay(out, 600), Ms: time.Since(t0).Milliseconds()}
			st.OK = installed
			if err == nil && lookErr != nil {
				// 装完了但 PATH 里还是没有：给出可执行的原因，而不是静默成功。
				st.Detail += "\n安装命令已执行，但仍找不到命令 " + a.Command +
					"（可能安装到了非标准目录，或需要重开终端让 PATH 生效）"
			}
			if installed {
				st.Detail += "\n已就绪：" + newPath
			}
			add(st)
			if !installed {
				res.ManualSteps = append(res.ManualSteps, "手动确认 "+a.Command+" 是否已安装并在 PATH 中")
			}
		} else {
			add(RepairStep{Action: "install", Label: "安装 Agent", OK: false, Changed: false,
				Detail: "无法自动安装：" + inst.Hint})
			res.ManualSteps = append(res.ManualSteps, inst.Hint)
		}
	}

	// 落盘配置（必须在复测之前，保证诊断读到的就是修复后的配置）
	if cfgDirty {
		if err := s.store.Save(); err != nil {
			// 回滚内存态，避免半套配置
			*s.store.Get() = oldCfg
			add(RepairStep{Action: "save_config", Label: "保存配置", OK: false, Detail: err.Error()})
		} else {
			add(RepairStep{Action: "save_config", Label: "保存配置", OK: true, Detail: "已写入 config/config.json"})
		}
	}

	// 步骤 4：先复测；**只有「升级确实是解法」时才升级**。
	// 早期版本无条件升级，会让一次「修配置」变成联网重装（耗时数分钟且改动用户环境），
	// 属于过度修复，因此改为「按需升级」。
	//
	// v4.1.1 再次收紧：触发条件从「verdict == broken」改为「version 项确实失败」。
	// 原因：smoke（实测问答）会因冷启动、上游限流、模型名不认识等原因偶发失败，
	// 把它当成「该升级了」会真的执行 mise/npm upgrade —— 实测抓到过一次
	// `mise upgrade claude@latest` 在「本来就没问题」的 Agent 上被执行，
	// 既联网改了用户环境，又让一次修复从 20 秒变成几十秒。
	// 升级解决的是「版本太老」，不是「这次问答没通」。
	preDiag := s.diagAgent(a, true)
	needsUpgrade := upgradeIsTheFix(preDiag) && a.Command != "__self__"
	if needsUpgrade {
		if _, herr := lookPath(a.Command); herr == nil {
			vi := s.probeAgentVersion(agentRef{ID: a.ID, Name: a.Name, Command: a.Command})
			if vi.CanUpgrade && vi.UpgradeCmd != "" {
				t0 := time.Now()
				out, err := runShell(vi.UpgradeCmd, 10*time.Minute)
				add(RepairStep{Action: "upgrade", Label: "按需升级到最新版", OK: err == nil, Changed: true,
					Detail: vi.UpgradeCmd + "\n" + trimForDisplay(out, 600), Ms: time.Since(t0).Milliseconds()})

				// 升级后置动作：部分工具（如 openclaw）跨大版本升级后会要求迁移自身
				// 的本地数据库 schema，不迁移就直接拒绝启动，报「schema version 23,
				// run doctor --fix」。这属于「升级完成但用不了」，必须由修复流程接手，
				// 否则用户看到「升级成功」却依然打不开（真实踩过）。
				if post := postUpgradeCommand(a.ID); post != "" {
					t1 := time.Now()
					pout, perr := runShell(post, 5*time.Minute)
					st := RepairStep{Action: "post_upgrade", Label: "升级后置处理",
						Detail: post + "\n" + trimForDisplay(pout, 600), Ms: time.Since(t1).Milliseconds()}
					st.OK = perr == nil
					st.Changed = perr == nil
					add(st)
					if perr != nil {
						res.ManualSteps = append(res.ManualSteps, "手动执行："+post)
					}
				}
			}
		}
	} else {
		add(RepairStep{Action: "upgrade", Label: "按需升级", OK: true,
			Detail: "复测已通过，无需升级（避免不必要的联网重装）"})
	}

	// 步骤 5：最终复测（若步骤 4 已做过且未触发升级，直接复用，避免再跑一次问答）
	after := preDiag
	if needsUpgrade {
		after = s.diagAgent(a, true)
	}
	res.After = after
	res.Fixed = after.Verdict == "ok" && before.Verdict != "ok"
	res.OK = after.Verdict != "broken"

	if res.Fixed {
		res.Summary = "修复成功，所有检查通过"
	} else if after.Verdict == "ok" && before.Verdict == "ok" {
		res.Summary = "本来就没有问题（已完成一次全项复检）"
		res.OK = true
	} else if after.Verdict == "degraded" {
		res.Summary = "已改善，但仍有警告：" + after.Summary
	} else {
		// 明确区分「修了但没修好」与「压根没条件修」。
		// 前者是产品缺陷，后者需要用户动手；两者的下一步完全不同，
		// 混成一句「仍有问题」会让用户以为修复功能坏了（用户实际反馈过）。
		if missingCmd(after) {
			res.Summary = "未能修复：该 Agent 尚未安装，且没有可自动执行的安装命令"
			res.ManualSteps = prependStep(res.ManualSteps,
				"先按上面的提示安装 "+a.Command+"，再回到这里点「修复」")
		} else {
			res.Summary = "仍有问题：" + after.Summary
		}
		if len(res.ManualSteps) == 0 {
			res.ManualSteps = append(res.ManualSteps, "查看诊断明细中的失败项，或尝试手动重装该 Agent")
		}
	}
	res.DurationMS = time.Since(start).Milliseconds()

	result := "ok"
	if !res.OK {
		result = "fail"
	}
	s.auditReq(r, "agent.repair", id, map[string]interface{}{
		"before": before.Verdict, "after": after.Verdict, "fixed": res.Fixed,
		"steps": len(res.Steps),
	}, result, time.Since(start))

	writeJSON(w, 200, res)
}

// installPlan 给出安装命令（只使用官方渠道）。
func installPlan(a config.Agent) struct{ Command, Hint string } {
	switch a.ID {
	case "claude-code":
		return struct{ Command, Hint string }{"npm install -g @anthropic-ai/claude-code@latest", "请先安装 Node.js，再执行 npm install -g @anthropic-ai/claude-code"}
	case "codex":
		return struct{ Command, Hint string }{"npm install -g @openai/codex@latest", "请先安装 Node.js，再执行 npm install -g @openai/codex"}
	case "gemini-cli", "antigravity-key":
		return struct{ Command, Hint string }{"npm install -g @google/gemini-cli@latest", "请先安装 Node.js，再执行 npm install -g @google/gemini-cli"}
	case "kimi-code":
		return struct{ Command, Hint string }{"npm install -g @moonshot-ai/kimi-code@latest", "请先安装 Node.js，再执行 npm install -g @moonshot-ai/kimi-code"}
	case "opencode":
		return struct{ Command, Hint string }{"npm install -g opencode-ai@latest", "请先安装 Node.js，再执行 npm install -g opencode-ai"}
	case "pi":
		return struct{ Command, Hint string }{"npm install -g @earendil-works/pi-coding-agent@latest", "请先安装 Node.js，再执行 npm install -g @earendil-works/pi-coding-agent"}
	case "minimax-code":
		// 包名是 minimax-cli（不是 minimax——后者是无关的数学库），
		// 但它提供的可执行命令叫 minimax，正好对上内置配置的 Command。
		return struct{ Command, Hint string }{"npm install -g minimax-cli@latest", "请先安装 Node.js，再执行 npm install -g minimax-cli"}
	case "openclaw":
		return struct{ Command, Hint string }{"npm install -g openclaw@latest", "请先安装 Node.js，再执行 npm install -g openclaw"}
	case "dsh":
		return struct{ Command, Hint string }{"npm install -g @deepseek-ai/dsh@latest", "请先安装 Node.js，再执行 npm install -g @deepseek-ai/dsh"}
	case "hermes":
		return struct{ Command, Hint string }{"pipx install hermes-agent", "请先安装 Python 3.10+ 与 pipx，再执行 pipx install hermes-agent"}
	case "grok":
		// x.ai 的官方安装脚本，不走 npm。
		return struct{ Command, Hint string }{"", "Grok Build 由 xAI 官方分发，请访问 https://x.ai/cli 按说明安装（无通用包管理器命令）"}
	}
	return struct{ Command, Hint string }{"", "该工具没有已知的自动安装命令，请按官方文档安装后再点修复"}
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// upgradeIsTheFix 判断「升级能不能解决这份诊断」。
//
// 只有「版本命令本身跑不起来 / 版本太老导致不可用」才是升级能治的。
// 其它失败项（没装、没提供方、配置指向别家网关、smoke 偶发失败）升级都治不了，
// 却会让用户等几分钟并改动环境 —— 必须排除。
//
// 判据：version 项为 fail（版本命令执行失败），或 version 项缺失但 command 项 ok。
// 注意 command 项 fail（命令根本不存在）也不该走升级，那条要装不要升。
func upgradeIsTheFix(d DiagReport) bool {
	for _, it := range d.Items {
		switch {
		case it.Key == "command" && it.Status == "fail":
			return false // 没装：要装，不是升
		case it.Key == "version":
			return it.Status == "fail"
		}
	}
	return false
}

// missingCmd 判断诊断结果里是否是「命令不存在」这一项失败。
// 用于区分「没条件修」与「修了但没修好」。
func missingCmd(d DiagReport) bool {
	for _, it := range d.Items {
		if it.Key == "command" && it.Status == "fail" {
			return true
		}
	}
	return false
}

// prependStep 把一步提示插到最前面（手动步骤里，先做什么最重要）。
func prependStep(steps []string, s string) []string {
	for _, x := range steps {
		if x == s {
			return steps
		}
	}
	return append([]string{s}, steps...)
}
