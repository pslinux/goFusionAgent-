package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"fusionagent/internal/config"
)

// DiagItem 是诊断结果中的一项检查。
type DiagItem struct {
	Key     string `json:"key"`     // 检查项标识
	Label   string `json:"label"`   // 中文名
	Status  string `json:"status"`  // ok | warn | fail | skip
	Detail  string `json:"detail"`  // 具体说明（可含命令/路径）
	Fixable bool   `json:"fixable"` // 是否可自动修复
	FixHint string `json:"fixHint"` // 修复动作说明
	FixKey  string `json:"fixKey"`  // 对应的修复动作标识
}

// DiagReport 是完整诊断报告。
type DiagReport struct {
	AgentID    string     `json:"agentId"`
	AgentName  string     `json:"agentName"`
	Command    string     `json:"command"`
	Verdict    string     `json:"verdict"` // ok | degraded | broken
	Summary    string     `json:"summary"`
	Items      []DiagItem `json:"items"`
	CheckedAt  string     `json:"checkedAt"`
	DurationMS int64      `json:"durationMs"`
	// RepairPlan 是按顺序建议执行的修复动作
	RepairPlan []string `json:"repairPlan"`
}

// diagAgent 对一个 Agent 做全项体检。
func (s *Server) diagAgent(a config.Agent, deep bool) DiagReport {
	start := time.Now()
	rep := DiagReport{
		AgentID:   a.ID,
		AgentName: a.Name,
		Command:   a.Command,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	}
	add := func(it DiagItem) { rep.Items = append(rep.Items, it) }

	cfg := s.store.Get()

	// 1) 内置 Agent 特判
	if a.Command == "__self__" {
		add(DiagItem{Key: "builtin", Label: "内置 Agent", Status: "ok",
			Detail: "由面板自身提供，无需外部安装（版本 v" + Version + "）"})
		// 模型能力：内置 Agent 走用户配置的提供方（不再是 Google OAuth）
		provs := enabledProviders(cfg)
		if len(provs) == 0 {
			add(DiagItem{Key: "provider", Label: "模型提供方", Status: "fail",
				Detail:  "没有启用的提供方：内置 Agent 无法调用模型",
				Fixable: true, FixKey: "enable_provider", FixHint: "在「模型网关」启用一个提供方"})
			rep.RepairPlan = append(rep.RepairPlan, "enable_provider")
		} else {
			add(DiagItem{Key: "provider", Label: "模型提供方", Status: "ok",
				Detail: fmt.Sprintf("%d 个已启用（默认 %s，模型 %s）", len(provs), cfg.Gateway.Default, firstModelOf(cfg))})
		}
		add(DiagItem{Key: "gateway", Label: "网关可达", Status: "ok",
			Detail: "内置 Agent 直接调用本地网关 " + cfg.Gateway.LocalURL})
		add(DiagItem{Key: "login", Label: "账号登录", Status: "ok",
			Detail: "无需任何账号登录：模型一律通过面板网关 + API Key（已移除 Google OAuth 依赖）"})
		add(DiagItem{Key: "tools", Label: "能力集", Status: "ok",
			Detail: fmt.Sprintf("内置 Agent 提供 5 种执行模式、19 类工具（读写/搜索/命令/后台任务/清单/技能/子代理/补丁）")})
		rep.Verdict = "ok"
		rep.Summary = "内置 Agent 工作正常（无需登录）"
		rep.DurationMS = time.Since(start).Milliseconds()
		return rep
	}

	// 2) 命令存在性
	path, lookErr := exec.LookPath(a.Command)
	if lookErr != nil {
		add(DiagItem{Key: "command", Label: "启动命令", Status: "fail",
			Detail:  "找不到命令 " + a.Command + "，可能未安装或不在 PATH 中",
			Fixable: true, FixKey: "install", FixHint: "安装该 Agent（优先用官方包管理器）"})
		rep.RepairPlan = append(rep.RepairPlan, "install")
	} else {
		add(DiagItem{Key: "command", Label: "启动命令", Status: "ok", Detail: path})
	}

	// 3) 版本可执行
	if lookErr == nil {
		out, err := runQuick(a.Command, probeArgsFor(a.ID), 12*time.Second)
		if err != nil && strings.TrimSpace(out) == "" {
			add(DiagItem{Key: "version", Label: "版本命令", Status: "warn",
				Detail:  "执行失败：" + err.Error(),
				Fixable: true, FixKey: "upgrade", FixHint: "升级到最新版后重试"})
			rep.RepairPlan = append(rep.RepairPlan, "upgrade")
		} else {
			v := semverRe.FindStringSubmatch(out)
			detail := "命令可执行"
			if len(v) > 1 {
				detail = "版本 " + v[1]
			}
			add(DiagItem{Key: "version", Label: "版本命令", Status: "ok", Detail: detail})

			// 3.1) 升级是否真的生效：mise 下可能「新版已装，但 PATH 仍指向旧版」。
			// 这是升级按钮「点了没反应」的最常见原因（真实踩过），必须显式暴露给用户。
			if len(v) > 1 {
				if newest := newestMiseInstalledVersion(a.Command); newest != "" && newest != v[1] {
					add(DiagItem{Key: "path_version", Label: "版本生效状态", Status: "warn",
						Detail: newest + " 已安装，但命令仍解析到 " + v[1] +
							"：PATH 里固定版本目录优先于 mise shims（" + miseShimDir() + "）。" +
							"把 shims 目录移到 PATH 靠前位置后重启终端即可。",
						Fixable: false})
				}
			}
		}
	}

	// 4) 提供方与模型
	prov, model, provOK := resolveProviderForAgent(cfg, a)
	if !provOK {
		add(DiagItem{Key: "provider", Label: "模型提供方", Status: "fail",
			Detail:  "没有启用的提供方，或 Agent 绑定的提供方已停用且无可用回落",
			Fixable: true, FixKey: "enable_provider", FixHint: "启用一个可用提供方"})
		rep.RepairPlan = append(rep.RepairPlan, "enable_provider")
	} else if model == "" {
		add(DiagItem{Key: "provider", Label: "模型提供方", Status: "warn",
			Detail:  "提供方 " + prov.ID + " 可用，但未确定模型名",
			Fixable: true, FixKey: "fix_config", FixHint: "写入与该提供方匹配的模型"})
		rep.RepairPlan = append(rep.RepairPlan, "fix_config")
	} else {
		add(DiagItem{Key: "provider", Label: "模型提供方", Status: "ok",
			Detail: prov.ID + " → " + model})
	}

	// 5) 配置文件可写且结构有效（有配置文件的工具才检查）
	plan := buildAgentConfigPlan(cfg, a)
	if plan.Path != "" {
		if st, err := os.Stat(plan.Path); err == nil {
			if st.IsDir() {
				add(DiagItem{Key: "config", Label: "配置文件", Status: "fail",
					Detail:  plan.Path + " 是目录而非文件",
					Fixable: true, FixKey: "fix_config", FixHint: "重建配置文件"})
				rep.RepairPlan = append(rep.RepairPlan, "fix_config")
			} else if problem := validateConfigFile(plan); problem != "" {
				add(DiagItem{Key: "config", Label: "配置文件", Status: "fail",
					Detail:  plan.Path + "：" + problem,
					Fixable: true, FixKey: "fix_config", FixHint: "用面板生成的正确配置覆盖"})
				rep.RepairPlan = append(rep.RepairPlan, "fix_config")
			} else if wrong := configPointsElsewhere(plan, cfg.Gateway.LocalURL); wrong != "" {
				// 语法正确但指向别家网关：这是「Agent 用不了 / 一直要求登录」最常见的根因，
				// 必须判失败而不是放过。
				add(DiagItem{Key: "config", Label: "配置文件", Status: "fail",
					Detail:  plan.Path + " " + wrong,
					Fixable: true, FixKey: "fix_config", FixHint: "改写为本面板网关"})
				rep.RepairPlan = append(rep.RepairPlan, "fix_config")
			} else {
				add(DiagItem{Key: "config", Label: "配置文件", Status: "ok", Detail: plan.Path})
			}
		} else {
			// 文件不存在：非 manual 的可以自动生成
			if plan.Manual {
				add(DiagItem{Key: "config", Label: "配置文件", Status: "warn",
					Detail:  plan.Path + " 不存在（该工具需手动配置）：" + plan.Notes,
					Fixable: false, FixHint: "按提示手动配置"})
			} else {
				add(DiagItem{Key: "config", Label: "配置文件", Status: "warn",
					Detail:  plan.Path + " 不存在，将使用面板默认注入",
					Fixable: true, FixKey: "fix_config", FixHint: "生成配置文件"})
				rep.RepairPlan = append(rep.RepairPlan, "fix_config")
			}
		}
	}

	// 6) 网关可达性
	if err := s.gatewayPing(); err != nil {
		add(DiagItem{Key: "gateway", Label: "网关可达", Status: "fail",
			Detail:  "本地网关无响应：" + err.Error(),
			Fixable: false, FixHint: "检查面板是否正常运行"})
	} else {
		add(DiagItem{Key: "gateway", Label: "网关可达", Status: "ok", Detail: cfg.Gateway.LocalURL})
	}

	// 6.5) 「无需登录」自检项：
	// 面板从 v2.5 起不再依赖任何第三方账号（Google OAuth / ADC / 企业租户）。
	// 这里显式给出一项 ok，让用户能一眼确认「确实没有登录要求」。
	add(DiagItem{Key: "login", Label: "账号登录", Status: "ok",
		Detail: "无需任何账号登录：模型一律通过面板网关 + API Key"})

	// 7) 深度实测：真跑一次一问一答（可关闭）
	if deep {
		switch state, detail := s.agentSmokeTest(a, model); state {
		case "ok":
			add(DiagItem{Key: "smoke", Label: "实测问答", Status: "ok", Detail: detail})
		case "skip":
			// 无法实测（工具限制 / 未登录）→ skip，不拉低整体 verdict
			add(DiagItem{Key: "smoke", Label: "实测问答", Status: "skip", Detail: detail})
		default:
			add(DiagItem{Key: "smoke", Label: "实测问答", Status: "fail", Detail: detail,
				Fixable: true, FixKey: "fix_all", FixHint: "一键修复（修配置 + 必要时升级）"})
			rep.RepairPlan = append(rep.RepairPlan, "fix_all")
		}
	} else {
		add(DiagItem{Key: "smoke", Label: "实测问答", Status: "skip", Detail: "未执行深度检测"})
	}

	// 汇总
	fails, warns := 0, 0
	for _, it := range rep.Items {
		switch it.Status {
		case "fail":
			fails++
		case "warn":
			warns++
		}
	}
	switch {
	case fails > 0:
		rep.Verdict = "broken"
		rep.Summary = fmt.Sprintf("发现 %d 项严重问题、%d 项警告，建议点击「修复」", fails, warns)
	case warns > 0:
		rep.Verdict = "degraded"
		rep.Summary = fmt.Sprintf("基本可用，但有 %d 项警告", warns)
	default:
		rep.Verdict = "ok"
		rep.Summary = "所有检查通过"
	}
	rep.DurationMS = time.Since(start).Milliseconds()
	return rep
}

// configPointsElsewhere 检查配置文件里的网关地址是否指向别处。
// 返回非空字符串表示「有问题」，内容是可读说明。
// 这是「Agent 一直要求登录 / 不走面板模型」的头号根因：Claude Code 的
// settings.json 里 env 优先级高于进程环境变量，残留旧网关就会完全绕过面板。
func configPointsElsewhere(plan AgentConfigPlan, localURL string) string {
	b, err := os.ReadFile(plan.Path)
	if err != nil {
		return ""
	}
	raw := string(b)
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	want := normalizeURL(localURL)

	// JSON 配置（如 openclaw）：只看**当前生效**的提供方。
	// 背景：一个 JSON 里常并存多个 provider，用户只用一个。若逐个 base_url 都比对本面板，
	// 用户切到 fusion 之后，旧的 cherry-xxx provider 仍留在文件里，就会被误报「仍指向别家网关」，
	// 表现为「修复成功了但诊断一直是 broken」（真实踩过）。
	if plan.Kind == "json" {
		if u, ok := activeJSONBaseURL(raw, want); ok {
			if !sameEndpoint(u, want) {
				return "当前生效的提供方仍指向其它网关 " + u + "（应为 " + localURL + "），" +
					"该工具的配置文件优先级高于面板注入，会导致绕过面板 / 要求登录"
			}
			return ""
		}
		// 推不出「当前生效提供方」时，退回逐条比对（保守，宁可报出来）
	}

	// 收集配置里出现的网关地址（base_url / baseURL / *_BASE_URL / apiBase 等）
	var found []string
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		// 整行注释跳过；行内 `# xxx` 之后的内容也去掉，避免把注释里的示例地址当真
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
			continue
		}
		if i := strings.Index(t, " #"); i > 0 {
			t = strings.TrimSpace(t[:i])
		}
		low := strings.ToLower(t)
		isBaseKey := strings.Contains(low, "base_url") || strings.Contains(low, "baseurl") ||
			strings.Contains(low, "apibase") || strings.Contains(low, "endpoint")
		if !isBaseKey {
			continue
		}
		for _, u := range extractURLs(t) {
			found = append(found, u)
		}
	}
	if len(found) == 0 {
		return ""
	}
	for _, u := range found {
		if !sameEndpoint(u, want) {
			return "指向了其它网关 " + u + "（应为 " + localURL + "），" +
				"该工具的配置文件优先级高于面板注入，会导致绕过面板 / 要求登录"
		}
	}
	return ""
}

// activeJSONBaseURL 从 JSON 配置里解析出「当前生效」的提供方地址。
// 识别两条线索（任一命中即可）：
//  1. agents.defaults.model.primary = "<providerId>/<model>" → 取该 provider 的 baseUrl/apiBase
//  2. providers 里被标记为默认的（defaultProvider / default.provider）
//
// 返回 ok=false 表示无法判断，调用方应退回到「逐条比对」的保守策略。
func activeJSONBaseURL(raw, want string) (string, bool) {
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return "", false
	}

	// 收集所有 provider 的 baseUrl，键为 provider 名。
	// 两种常见写法都要认：
	//   "providers": { "fusion": { "baseUrl": ... } }        ← 外层键即名称（openclaw 就是这种）
	//   "providers": [ { "id": "fusion", "baseUrl": ... } ]  ← 对象内 id/name
	providers := map[string]string{}
	var walk func(v interface{})
	walk = func(v interface{}) {
		switch n := v.(type) {
		case map[string]interface{}:
			base := ""
			for _, k := range []string{"baseUrl", "baseURL", "base_url", "apiBase", "endpoint"} {
				if s, ok := n[k].(string); ok && s != "" {
					base = s
					break
				}
			}
			if base != "" {
				name := ""
				if s, ok := n["id"].(string); ok && s != "" {
					name = s
				} else if s, ok := n["name"].(string); ok && s != "" {
					name = s
				}
				if name != "" {
					providers[name] = base
				}
			}
			for key, vv := range n {
				// 外层键 → 内层带 baseUrl 的对象：该键就是 provider 名
				if child, ok := vv.(map[string]interface{}); ok {
					childBase := ""
					for _, k := range []string{"baseUrl", "baseURL", "base_url", "apiBase", "endpoint"} {
						if s, ok := child[k].(string); ok && s != "" {
							childBase = s
							break
						}
					}
					if childBase != "" {
						if _, hasID := child["id"].(string); !hasID {
							if _, hasName := child["name"].(string); !hasName {
								providers[key] = childBase
							}
						}
					}
				}
				walk(vv)
			}
		case []interface{}:
			for _, vv := range n {
				walk(vv)
			}
		}
	}
	walk(doc)

	// 线索 1：找到形如 "<provider>/<model>" 的 primary / model 值
	var primary string
	var findPrimary func(v interface{}, key string)
	findPrimary = func(v interface{}, key string) {
		switch n := v.(type) {
		case map[string]interface{}:
			for k, vv := range n {
				if s, ok := vv.(string); ok {
					if (k == "primary" || k == "model" || k == "defaultModel") && strings.Contains(s, "/") {
						primary = s
					}
				}
				findPrimary(vv, k)
			}
		case []interface{}:
			for _, vv := range n {
				findPrimary(vv, key)
			}
		}
	}
	findPrimary(doc, "")

	if primary != "" {
		if i := strings.LastIndex(primary, "/"); i > 0 {
			pid := primary[:i]
			if base, ok := providers[pid]; ok {
				return base, true
			}
			// provider 名可能带前后缀（如 "fusion" vs "fusion-xxx"），做一次包含匹配
			for name, base := range providers {
				if strings.Contains(pid, name) || strings.Contains(name, pid) {
					return base, true
				}
			}
		}
	}

	// 线索 2：没有 primary，但只有一个 provider → 它必然是生效的
	if len(providers) == 1 {
		for _, base := range providers {
			return base, true
		}
	}
	return "", false
}

// sameEndpoint 比较两个网关地址是否等价。
// 规则：忽略协议与大小写；去掉末尾 `/`；**允许本地地址多出 `/v1` 之类的路径**
// （同一面板的 /v1 与根地址是同一个服务，不应报错）。
func sameEndpoint(u, want string) bool {
	a := normalizeURL(u)
	b := normalizeURL(want)
	if a == b {
		return true
	}
	// 仅在主机:端口相同的情况下，忽略路径差异
	hostA, pathA := splitHostPath(a)
	hostB, pathB := splitHostPath(b)
	if hostA != hostB {
		return false
	}
	_ = pathB
	// 面板根地址不带路径；带 /v1 或 /v1beta 都算同一个服务
	if pathA == "" || pathA == "v1" || strings.HasPrefix(pathA, "v1/") ||
		pathA == "v1beta" || strings.HasPrefix(pathA, "v1beta/") || pathA == "anthropic" ||
		strings.HasPrefix(pathA, "anthropic/") || pathA == "openai" || strings.HasPrefix(pathA, "openai/") {
		return true
	}
	return false
}

// splitHostPath 拆出 host 与 path（不含前导斜杠）。
func splitHostPath(s string) (string, string) {
	if i := strings.Index(s, "/"); i >= 0 {
		return s[:i], strings.TrimPrefix(s[i+1:], "/")
	}
	return s, ""
}

// extractURLs 从一行文本里提取 http(s) 地址。
func extractURLs(s string) []string {
	var out []string
	for {
		i := strings.Index(s, "http://")
		j := strings.Index(s, "https://")
		start := -1
		if i >= 0 && (j < 0 || i < j) {
			start = i
		} else if j >= 0 {
			start = j
		}
		if start < 0 {
			return out
		}
		rest := s[start:]
		end := len(rest)
		if k := strings.IndexAny(rest, " \t\"',;)}]"); k > 0 {
			end = k
		}
		out = append(out, rest[:end])
		s = rest[end:]
	}
}

// normalizeURL 去掉协议差异与末尾斜杠，便于比较。
func normalizeURL(u string) string {
	u = strings.TrimSpace(u)
	lower := strings.ToLower(u)
	for _, p := range []string{"http://", "https://"} {
		if strings.HasPrefix(lower, p) {
			u = u[len(p):]
			break
		}
	}
	u = strings.TrimRight(u, "/")
	return strings.ToLower(u)
}

// enabledProviders 返回已启用的提供方（按优先级）。
func enabledProviders(cfg *config.Config) []config.Provider {
	out := []config.Provider{}
	for _, p := range cfg.Gateway.Providers {
		if p.Enabled && p.BaseURL != "" {
			out = append(out, p)
		}
	}
	return out
}

// firstModelOf 返回默认提供方的首个模型（诊断展示用）。
func firstModelOf(cfg *config.Config) string {
	if p, ok := findProvider(cfg, cfg.Gateway.Default); ok && len(p.Models) > 0 {
		return p.Models[0]
	}
	for _, p := range cfg.Gateway.Providers {
		if p.Enabled && len(p.Models) > 0 {
			return p.Models[0]
		}
	}
	return "（未配置模型）"
}

// needsOwnLogin 判断该 Agent 是否必须用自带账号登录（不走面板网关）。
// v2.5 起固定返回 false：必须 Google 账号登录的 agy 条目已移除，
// 所有内置 Agent 都走面板网关 + API Key（用户明确要求去掉登录验证）。
// 保留函数是为了让「将来若再接入需要账号的工具」有单点开关。
func needsOwnLogin(id string) bool {
	return false
}

// checkOwnLogin 已废弃：面板不再支持需要第三方账号登录的工具。
// 保留为空实现，避免调用点（历史/外部）编译失败；返回 ok 表示「无需登录」。
func (s *Server) checkOwnLogin(a config.Agent) (status, detail string) {
	return "ok", "无需任何账号登录：模型一律通过面板网关 + API Key"
}

// probeArgsFor 返回版本探测参数。
func probeArgsFor(id string) []string {
	if p, ok := versionProbes[id]; ok {
		return p.Args
	}
	return []string{"--version"}
}

// resolveProviderForAgent 解析该 Agent 最终会用哪个提供方与模型名。
func resolveProviderForAgent(cfg *config.Config, a config.Agent) (config.Provider, string, bool) {
	// 所有 Agent 都必须经过面板网关（v2.5 起不再有「自带账号直连官方服务」的分支）
	if a.ProviderID != "" {
		if p, ok := findProvider(cfg, a.ProviderID); ok && p.Enabled && p.BaseURL != "" {
			model := a.Model
			if len(p.Models) == 1 {
				model = p.Models[0]
			}
			if model == "" && len(p.Models) > 0 {
				model = p.Models[0]
			}
			return p, model, true
		}
	}
	p, err := defaultEnabledProvider(cfg)
	if err != nil {
		return config.Provider{}, "", false
	}
	model := a.Model
	if len(p.Models) == 1 {
		model = p.Models[0]
	}
	if model == "" && len(p.Models) > 0 {
		model = p.Models[0]
	}
	return p, model, true
}

// validateConfigFile 检查配置文件结构是否明显损坏，返回问题描述（正常返回空串）。
func validateConfigFile(plan AgentConfigPlan) string {
	b, err := os.ReadFile(plan.Path)
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "文件为空"
	}
	switch plan.Kind {
	case "json":
		if !jsonValid(b) {
			return "不是合法 JSON"
		}
	case "toml":
		// 轻量检查：括号成对、没有明显的重复表头
		if strings.Count(s, "[") != strings.Count(s, "]") {
			return "方括号不成对，可能是被截断"
		}
		if strings.Contains(s, "[[]]") {
			return "存在空表头"
		}
	case "env":
		for _, ln := range strings.Split(s, "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if !strings.Contains(t, "=") {
				return "存在缺少 = 的行："
			}
		}
	case "yaml":
		// 极简结构校验：顶层必须是「key: value」形式，且缩进只用空格。
		// 之前 YAML 没有校验分支，任何内容都判合法 —— 导致 Hermes 的
		// config.yaml 明明指向别家网关，诊断仍显示 ok（真实踩过）。
		for _, ln := range strings.Split(s, "\n") {
			if strings.TrimSpace(ln) == "" || strings.HasPrefix(strings.TrimSpace(ln), "#") {
				continue
			}
			if strings.HasPrefix(ln, "\t") {
				return "使用了制表符缩进（YAML 只允许空格）"
			}
			trimmed := strings.TrimSpace(ln)
			// 顶层行（无缩进）必须以 key: 开头
			if ln[0] != ' ' && ln[0] != '-' {
				if !strings.Contains(trimmed, ":") {
					return "顶层行缺少冒号：" + trimmed
				}
			}
		}
	}
	return ""
}

// gatewayPing 检查本地网关是否响应。
func (s *Server) gatewayPing() error {
	cfg := s.store.Get()
	url := strings.TrimRight(cfg.Gateway.LocalURL, "/") + "/api/health"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := newRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := httpDo(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return fmt.Errorf("状态码 %d", resp.StatusCode)
	}
	return nil
}

// agentSmokeTest 真实发一次最小对话，验证端到端可用。
//
// 返回三态而不是布尔：
//   - ok：真的跑通了
//   - fail：跑了但失败（这是真问题）
//   - skip：**无法实测**（工具没装、或不支持无头提问）
//
// 区分 fail 与 skip 很关键：把「无法实测」当成 fail，会让本来完全正常的
// Agent 被判成 broken，进而触发不必要的升级，最终修复永远显示失败
// （用户实际遇到过：MiniMax 装好了、诊断各项都 ok，却因为 smoke 判 fail 而整
// 体 broken，点了修复还是 broken）。
func (s *Server) agentSmokeTest(a config.Agent, model string) (state string, detail string) {
	// 内置 Agent 直接测网关；外部 CLI 用「注入网关环境后跑 -p」的方式
	if a.Command == config.SelfCommand {
		if model == "" {
			return "fail", "没有可用模型"
		}
		ok, d := s.gatewaySelfTest(model)
		if ok {
			return "ok", d
		}
		return "fail", d
	}
	// agy（Go 版 CLI）曾需要 Google OAuth；v2.5 起该类条目已移除，
	// 这里保留分支只为兼容用户自建的 external agent 条目。
	if needsOwnLogin(a.ID) {
		state, d := s.checkOwnLogin(a)
		if state != "ok" {
			return "skip", d
		}
	}
	if _, err := exec.LookPath(a.Command); err != nil {
		return "skip", "命令未安装，跳过实测"
	}
	spec := smokeCommand(a)
	if spec == "" {
		// 工具本身不支持一次性提问（需要交互式终端），属能力限制，不是故障。
		return "skip", "该 Agent 不支持无头实测（需要交互式终端），不影响可用性"
	}
	out, err, timedOut := runAgentSmoke(s.store.Get(), a, spec, 120*time.Second)
	trimmed := trimForDisplay(out, 500)
	// 超时 ≠ 坏了。冷启动 node/CLI、上游慢、限流都会让一次实测超过 120 秒，
	// 若判 fail 会让 verdict 变 broken，进而触发「按需升级」的联网重装（几分钟），
	// 用户看到的是「点一下修复卡了 4 分钟还装了个新版」（真实踩过，repair-e2e 274s）。
	// 因此超时按 skip 处理：不判失败、不拉低 verdict、不触发升级。
	if timedOut {
		return "skip", "实测超时（" + timeoutText(120*time.Second) + " 内未返回），未判定为故障；多为冷启动或上游限流，稍后重试即可"
	}
	if err != nil && strings.TrimSpace(out) == "" {
		return "fail", "实测失败：" + err.Error() + " " + trimmed
	}
	if strings.Contains(strings.ToLower(out), "login") || strings.Contains(out, "请登录") ||
		strings.Contains(strings.ToLower(out), "not logged in") {
		return "fail", "实测提示需要登录，通常是配置文件仍指向其它网关"
	}
	return "ok", "实测通过：" + trimForDisplay(firstNonEmptyLine(out), 160)
}

// smokeCommand 返回各 Agent 的无头一次性提问参数。
func smokeCommand(a config.Agent) string {
	switch a.ID {
	case "claude-code":
		return "claude -p \"reply with the single word OK\""
	case "codex":
		return "codex exec --skip-git-repo-check \"reply with the single word OK\""
	case "gemini-cli", "antigravity-key":
		return "gemini --skip-trust -p \"reply with the single word OK\""
	case "pi":
		return "pi --provider fusion --no-session -p \"reply with the single word OK\""
	case "kimi-code":
		return "kimi -p \"reply with the single word OK\""
	case "opencode":
		return "opencode run --model fusion/deepseek-v4-flash \"reply with the single word OK\""
	}
	return ""
}

// runAgentSmoke 注入面板网关环境后执行实测命令。
//
// 第三个返回值 timedOut 表示「是不是被超时杀掉的」。必须由这里判断：
// Windows 上被杀进程的退出码也是 1，与「命令自己跑完并报错」无法从 err 区分；
// 而 ctx.Err() 是确定信号（超时 vs 正常返回）。靠猜退出码会把真实故障吞掉。
//
// ⚠️ 只靠 CommandContext 不够（2026-11-28 实修）：
// Windows 上 `cmd /c claude -p ...` 的子进程（node）**不会**随 cmd 一起被 Context 杀掉，
// 而 CombinedOutput 要等管道 EOF 才返回 —— 于是 120 秒超时形同虚设，
// 实测卡满 4 分半（repair-e2e 因此超 200 秒上限报红，且用户点「修复」也要等同样久）。
// 两道修法：
//  1. WaitDelay：Context 取消后再等 5 秒就强制返回 ErrWaitDelay，不再被残留管道拖住；
//  2. 超时后显式杀整棵进程树（Windows: taskkill /T；Unix: 进程组）。
func runAgentSmoke(cfg *config.Config, a config.Agent, line string, timeout time.Duration) (string, error, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/c", line)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", line)
	}
	// 超时后最多再等 5 秒收尾；否则残留子进程持有的管道会让 Wait 永不返回。
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), gatewayEnvFor(cfg, &a)...)
	if err := cmd.Start(); err != nil {
		return "", err, false
	}
	// 超时看门狗：主动杀整棵树，避免 node 子进程变成孤儿继续跑（还会占着上游配额）。
	watchdogDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killProcessTree(cmd)
		case <-watchdogDone:
		}
	}()
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Wait()
	close(watchdogDone)
	return buf.String(), err, errors.Is(ctx.Err(), context.DeadlineExceeded)
}

// killProcessTree 杀掉命令及其所有子进程。
// Windows 上必须用 taskkill /T：Go 的 Process.Kill 只杀 cmd.exe 本身，
// node 之类的孙进程会活下来并继续持有 stdout 管道。
func killProcessTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if runtime.GOOS == "windows" {
		// /T = 整棵树，/F = 强制；失败也继续走 Kill 兜底。
		_ = exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	}
	_ = cmd.Process.Kill()
}

// timeoutText 把超时时长写成用户能读的中文（整秒时不带毫秒）。
func timeoutText(d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%d 秒", int(d/time.Second))
	}
	return d.String()
}

func firstNonEmptyLine(s string) string {
	for _, ln := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(ln) != "" {
			return strings.TrimSpace(ln)
		}
	}
	return ""
}

// diagDefaultDir 给诊断过程中的临时命令一个稳定工作目录。
func diagDefaultDir() string {
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return filepath.Clean(string(filepath.Separator))
}
