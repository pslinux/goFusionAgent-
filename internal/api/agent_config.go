package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"fusionagent/internal/config"
)

// AgentConfigPlan 描述某个 Agent 需要写入的配置文件
type AgentConfigPlan struct {
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Path      string `json:"path"`    // 目标文件绝对路径
	Kind      string `json:"kind"`    // json | toml | yaml | env
	Snippet   string `json:"snippet"` // 建议写入的内容
	Exists    bool   `json:"exists"`  // 文件是否已存在
	Notes     string `json:"notes"`   // 说明 / 需要用户注意的点
	Manual    bool   `json:"manual"`  // true 表示面板不自动写，只给指引
	// Prune 是需要从既有 JSON 里删除的键路径（如 openclaw 的 plugins.installs）。
	// 只有当该键在新的工具版本里已废弃、且存在就会让整份配置被判无效时才用。
	Prune []string          `json:"prune,omitempty"`
	Extra map[string]string `json:"extra"` // 其它需要告诉前端的键值
}

// handleAgentConfig 生成（或写入）各 Agent 指向本面板网关的配置
// GET  /api/agents/:id/config      预览（不落盘）
// POST /api/agents/:id/config      实际写入
func (s *Server) handleAgentConfig(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/agents/")
	id := strings.TrimSuffix(strings.Trim(rest, "/"), "/config")
	if id == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "缺少 agent id"})
		return
	}
	a, ok := s.agents.Get(id)
	if !ok {
		writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
		return
	}
	cfg := s.store.Get()
	plan := buildAgentConfigPlan(cfg, a)

	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, plan)
	case http.MethodPost:
		if plan.Manual {
			writeJSON(w, 400, map[string]interface{}{
				"error": "该工具没有可安全自动写入的配置文件，请按指引手动配置",
				"plan":  plan,
			})
			return
		}
		if err := writeAgentConfig(plan); err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": "写入失败: " + err.Error(), "plan": plan})
			return
		}
		out := plan
		out.Exists = true
		writeJSON(w, 200, map[string]interface{}{"ok": true, "written": plan.Path, "plan": out})
	default:
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
	}
}

// buildAgentConfigPlan 按 Agent 类型生成对应的配置方案。
// 每个工具读配置的位置不同，这里集中维护，避免用户逐个猜。
func buildAgentConfigPlan(cfg *config.Config, a config.Agent) AgentConfigPlan {
	base := strings.TrimRight(cfg.Gateway.LocalURL, "/")
	token := cfg.Gateway.Token
	model := a.Model
	if model == "" && len(cfg.Gateway.Providers) > 0 {
		// 单模型上游：用它的真实模型名
		for _, p := range cfg.Gateway.Providers {
			if p.Enabled && len(p.Models) == 1 {
				model = p.Models[0]
				break
			}
		}
	}
	home, _ := os.UserHomeDir()
	plan := AgentConfigPlan{AgentID: a.ID, AgentName: a.Name}
	if model == "" {
		model = "deepseek-v4-flash"
	}

	switch a.ID {
	case "claude-code":
		path := filepath.Join(home, ".claude", "settings.json")
		env := map[string]string{
			"ANTHROPIC_BASE_URL":                       base,
			"ANTHROPIC_AUTH_TOKEN":                     token,
			"ANTHROPIC_API_KEY":                        token,
			"ANTHROPIC_MODEL":                          model,
			"ANTHROPIC_DEFAULT_OPUS_MODEL":             model,
			"ANTHROPIC_DEFAULT_SONNET_MODEL":           model,
			"ANTHROPIC_DEFAULT_HAIKU_MODEL":            model,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		}
		plan.Path = path
		plan.Kind = "json"
		plan.Exists = fileExists(path)
		obj := map[string]interface{}{"env": env, "includeCoAuthoredBy": false}
		b, _ := json.MarshalIndent(obj, "", "  ")
		plan.Snippet = string(b)
		plan.Notes = "Claude Code 的 settings.json 中 env 优先级高于进程环境变量，" +
			"若这里残留别家网关地址（如 Cherry 的 23333），面板注入会被忽略并触发登录。写入后需重启终端。"

	case "codex":
		path := filepath.Join(home, ".codex", "config.toml")
		plan.Path = path
		plan.Kind = "toml"
		plan.Exists = fileExists(path)
		plan.Snippet = strings.Join([]string{
			"model = \"" + model + "\"",
			"model_provider = \"fusion\"",
			"",
			"[model_providers.fusion]",
			"name = \"FusionAgent Gateway\"",
			"base_url = \"" + base + "/v1\"",
			"wire_api = \"responses\"",
			"env_key = \"OPENAI_API_KEY\"",
			"",
		}, "\n")
		plan.Notes = "Codex 只读 ~/.codex/config.toml，不认 OPENAI_BASE_URL；新版仅支持 wire_api=\"responses\"。"
		plan.Extra = map[string]string{"OPENAI_API_KEY": token}

	// antigravity-key 复用 gemini-cli 的配置写入（同一个 CLI，只是换了个角色名）。
	case "gemini-cli", "antigravity-key":
		path := filepath.Join(home, ".gemini", ".env")
		plan.Path = path
		plan.Kind = "env"
		plan.Exists = fileExists(path)
		plan.Snippet = strings.Join([]string{
			"GOOGLE_GEMINI_BASE_URL=" + base,
			"GOOGLE_GENAI_BASE_URL=" + base,
			"GEMINI_API_KEY=" + token,
			"GEMINI_MODEL=" + model,
		}, "\n")
		plan.Notes = "Gemini CLI 通过环境变量指向网关（面板启动时会自动注入并覆盖系统同名变量）。" +
			"这里写入 ~/.gemini/.env，使其在面板外直接运行 gemini 时也生效（同名键会被覆盖，其它键保留）。"

	case "opencode":
		path := filepath.Join(home, ".config", "opencode", "opencode.json")
		plan.Path = path
		plan.Kind = "json"
		plan.Exists = fileExists(path)
		obj := map[string]interface{}{
			"$schema": "https://opencode.ai/config.json",
			"provider": map[string]interface{}{
				"fusion": map[string]interface{}{
					"npm":  "@ai-sdk/openai-compatible",
					"name": "FusionAgent Gateway",
					"options": map[string]string{
						"baseURL": base + "/v1",
						"apiKey":  token,
					},
					"models": map[string]interface{}{
						model: map[string]string{"name": model},
					},
				},
			},
			"model": "fusion/" + model,
		}
		b, _ := json.MarshalIndent(obj, "", "  ")
		plan.Snippet = string(b)
		plan.Notes = "OpenCode 不读 OPENAI_BASE_URL，必须在 opencode.json 里声明 provider，否则会用内置默认 provider（如 qwen）。"

	case "pi":
		path := filepath.Join(home, ".pi", "agent", "models.json")
		plan.Path = path
		plan.Kind = "json"
		plan.Exists = fileExists(path)
		obj := map[string]interface{}{
			"providers": map[string]interface{}{
				"fusion": map[string]interface{}{
					"baseUrl": base + "/v1",
					"api":     "openai-completions",
					"apiKey":  token,
					"models": []map[string]interface{}{
						{"id": model, "name": model, "input": []string{"text"}},
					},
				},
			},
		}
		b, _ := json.MarshalIndent(obj, "", "  ")
		plan.Snippet = string(b)
		plan.Notes = "Pi 的 models.json 若已存在其它 provider，写入会覆盖；建议先备份。"

	case "kimi-code":
		path := filepath.Join(home, ".kimi-code", "config.toml")
		plan.Path = path
		plan.Kind = "toml"
		plan.Exists = fileExists(path)
		plan.Snippet = strings.Join([]string{
			"default_model = \"fusion\"",
			"",
			"[providers.fusion]",
			"type = \"openai\"",
			"base_url = \"" + base + "/v1\"",
			"api_key = \"" + token + "\"",
			"",
			"[models.fusion]",
			"provider = \"fusion\"",
			"model = \"" + model + "\"",
			"max_context_size = 1048576",
			"",
		}, "\n")
		plan.Notes = "Kimi Code 读 ~/.kimi-code/config.toml；写入会覆盖 default_model，建议先备份。"

	case "dsh":
		plan.Kind = "env"
		plan.Manual = true
		plan.Snippet = strings.Join([]string{
			"DEEPSEEK_BASE_URL=" + base + "/anthropic",
			"ANTHROPIC_AUTH_TOKEN=" + token,
		}, "\n")
		plan.Notes = "DeepSeek Harness 通过 DEEPSEEK_BASE_URL 指向网关的 /anthropic 前缀；面板启动时会自动注入。"

	case "hermes":
		// Hermes 读 %LOCALAPPDATA%\hermes\config.yaml，其 model 段结构稳定
		// （provider / default / base_url / api_key / api_mode 五个字段）。
		// 之前标成 Manual 只给片段，实测导致：config.yaml 仍指向别家网关，
		// Hermes 的请求完全绕过面板，网关命中数为 0，而面板诊断却显示 ok（真实踩过）。
		// 这里改为自动写入：只替换 model 段的这五个键，其余段（display / onboarding 等）原样保留。
		plan.Kind = "yaml"
		loc := os.Getenv("LOCALAPPDATA")
		if loc == "" {
			loc = filepath.Join(home, "AppData", "Local")
		}
		plan.Path = filepath.Join(loc, "hermes", "config.yaml")
		plan.Exists = fileExists(plan.Path)
		plan.Snippet = strings.Join([]string{
			"model:",
			"  provider: custom",
			"  default: " + model,
			"  base_url: " + base + "/v1",
			"  api_key: " + token,
			"  api_mode: chat_completions",
		}, "\n")
		plan.Notes = "Hermes 读 %LOCALAPPDATA%\\hermes\\config.yaml；面板会只替换 model 段的 provider/default/base_url/api_key/api_mode，其它段原样保留（旧文件备份为 .bak）。"

	case "openclaw":
		// openclaw.json 是标准 JSON，且面板已具备「深合并」能力（D-053），
		// 因此可以自动写入而不破坏用户其它配置。
		// 之前标成 Manual=true 只给片段，导致「修复」点了之后配置仍旧指向别家网关，
		// 用户看到「修复完成」但 Agent 依然不可用（真实踩过）。
		plan.Kind = "json"
		plan.Path = filepath.Join(home, ".openclaw", "openclaw.json")
		plan.Exists = fileExists(plan.Path)
		plan.Snippet = openclawJSONSnippet(base, token, model)
		// openclaw 2026.11.x 把 plugins.installs 标为「retired key」，遇到它会
		// 直接判「Config unavailable; using environment and default agent directory
		// settings」，于是完全忽略我们写的 provider，表现为「配置写对了但 CLI 不走面板」。
		// 深合并会原样保留用户文件里的旧键，所以这里显式清理。
		plan.Prune = []string{"plugins.installs"}
		plan.Notes = "OpenClaw 读 ~/.openclaw/openclaw.json；面板会**深合并**写入 models.providers.fusion 与 agents.defaults.model.primary，" +
			"其它配置原样保留，并清理 openclaw 新版已废弃、会导致整份配置被判无效的键（plugins.installs）（旧文件备份为 .bak）。"

	default:
		plan.Kind = "env"
		plan.Manual = true
		plan.Snippet = strings.Join([]string{
			"OPENAI_BASE_URL=" + base + "/v1",
			"OPENAI_API_KEY=" + token,
			"OPENAI_MODEL=" + model,
		}, "\n")
		plan.Notes = "该 Agent 无已知配置文件；面板启动时会注入网关环境变量。"
	}

	if plan.Path != "" {
		plan.Path = filepath.Clean(plan.Path)
	}
	return plan
}

// openclawJSONSnippet 生成写入 openclaw.json 的 JSON 片段。
// 结构按 openclaw 自身约定：models.providers.<name> 下写 baseUrl / apiKey / api / models，
// 默认模型用 agents.defaults.model.primary 引用 "<provider>/<model>"。
func openclawJSONSnippet(base, token, model string) string {
	obj := map[string]interface{}{
		"models": map[string]interface{}{
			"providers": map[string]interface{}{
				"fusion": map[string]interface{}{
					"baseUrl": base + "/v1",
					"apiKey":  token,
					"api":     "openai-completions",
					"models": []interface{}{
						// name 是 openclaw 的必填字段：缺了会被它自己的 schema 判为
						// 「Invalid input: expected string, received undefined」，
						// 表现为配置文件明明是我们写的、Agent 却起不来（真实踩过）。
						map[string]interface{}{"id": model, "name": model},
					},
				},
			},
		},
		"agents": map[string]interface{}{
			"defaults": map[string]interface{}{
				"model": map[string]interface{}{
					"primary": "fusion/" + model,
				},
			},
		},
	}
	b, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

// writeAgentConfig 把配置写入磁盘。
//   - json：与已有文件做「深合并」，只覆盖我们声明的键，保留用户其它设置
//     （如 Claude 的 permissions、Pi 的其它 provider、Codex 的 desktop 段）。
//   - toml：按「顶层键 + 受管小节」合并，不动用户其它小节。
//   - yaml / env：无通用合并器，备份后整体写入（这些 Agent 均为 manual，正常不会走到）。
func writeAgentConfig(plan AgentConfigPlan) error {
	if plan.Path == "" {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(plan.Path), 0o755); err != nil {
		return err
	}
	old, readErr := os.ReadFile(plan.Path)
	if readErr == nil {
		// 备份一份，便于回滚
		_ = os.WriteFile(plan.Path+".bak", old, 0o600)
	}
	switch plan.Kind {
	case "json":
		var incoming map[string]interface{}
		if err := json.Unmarshal([]byte(plan.Snippet), &incoming); err != nil {
			return err
		}
		merged := map[string]interface{}{}
		if readErr == nil {
			_ = json.Unmarshal(old, &merged)
		}
		deepMerge(merged, incoming)
		// 清理「存在即判无效」的废弃键。
		// 背景：openclaw 2026.11.x 把 plugins.installs 标为 retired key，
		// 一旦存在就整份配置 unavailable（于是完全忽略我们写的 provider）。
		// 深合并默认保留用户旧键，这里必须显式删掉，否则「修好了配置却还是不走面板」。
		for _, p := range plan.Prune {
			pruneJSONPath(merged, p)
		}
		b, err := json.MarshalIndent(merged, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(plan.Path, b, 0o600)
	case "toml":
		out := plan.Snippet
		if readErr == nil {
			out = mergeTOML(string(old), plan.Snippet)
		}
		return os.WriteFile(plan.Path, []byte(out), 0o600)
	case "yaml":
		// 只替换声明的顶层段，保留 display / onboarding 等用户配置（D-093）
		out := plan.Snippet
		if readErr == nil {
			out = mergeYAMLTopLevel(string(old), plan.Snippet)
		}
		return os.WriteFile(plan.Path, []byte(out), 0o600)
	case "env":
		out := plan.Snippet
		if readErr == nil {
			out = mergeEnv(string(old), plan.Snippet)
		}
		return os.WriteFile(plan.Path, []byte(out), 0o600)
	}
	return os.ErrInvalid
}

// pruneJSONPath 删除形如 "a.b.c" 的键；中间层缺失时静默返回。
// 空父对象会一并删掉（例如 plugins 只剩 installs 被清空时，保留 "plugins": {} 无害，
// 但删掉 plugins 更干净——openclaw 对空对象不敏感，因此这里只在父对象本来就为空时递归清理）。
func pruneJSONPath(obj map[string]interface{}, path string) {
	parts := strings.Split(path, ".")
	if len(parts) == 0 {
		return
	}
	cur := obj
	for i := 0; i < len(parts)-1; i++ {
		next, ok := cur[parts[i]].(map[string]interface{})
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, parts[len(parts)-1])
}

// mergeEnv 按 KEY=VALUE 逐行合并 .env：同名键用新值覆盖，其余行（含注释与空行）保留。
func mergeEnv(existing, snippet string) string {
	incoming := map[string]string{}
	var order []string
	for _, ln := range strings.Split(strings.ReplaceAll(snippet, "\r\n", "\n"), "\n") {
		k, v, ok := splitEnvLine(ln)
		if !ok {
			continue
		}
		if _, seen := incoming[k]; !seen {
			order = append(order, k)
		}
		incoming[k] = v
	}
	var kept []string
	replaced := map[string]bool{}
	for _, ln := range strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n") {
		if k, _, ok := splitEnvLine(ln); ok {
			if nv, want := incoming[k]; want {
				kept = append(kept, k+"="+nv)
				replaced[k] = true
				continue
			}
		}
		kept = append(kept, ln)
	}
	for _, k := range order {
		if !replaced[k] {
			kept = append(kept, k+"="+incoming[k])
		}
	}
	return strings.TrimRight(strings.Join(kept, "\n"), "\n") + "\n"
}

// splitEnvLine 解析 KEY=VALUE；注释与空行返回 false。
func splitEnvLine(ln string) (string, string, bool) {
	t := strings.TrimSpace(ln)
	if t == "" || strings.HasPrefix(t, "#") {
		return "", "", false
	}
	i := strings.Index(t, "=")
	if i <= 0 {
		return "", "", false
	}
	return strings.TrimSpace(t[:i]), strings.TrimSpace(t[i+1:]), true
}

// deepMerge 递归合并对象；数组与标量直接替换（配置里数组整段替换才符合预期）。
func deepMerge(dst, src map[string]interface{}) {
	for k, v := range src {
		if sm, ok := v.(map[string]interface{}); ok {
			if dm, ok2 := dst[k].(map[string]interface{}); ok2 {
				deepMerge(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
}

// mergeTOML 把 snippet 合并进已有 TOML：
//   - snippet 中位于首个 [section] 之前的赋值，视为「顶层键」，在已有文件顶层替换/追加；
//   - snippet 中的每个 [section]，整段替换已有同名小节（从表头到下一个表头）；
//   - 其它小节原样保留。
func mergeTOML(existing, snippet string) string {
	topKeys, keyOrder, sections, secOrder := splitTOML(snippet)

	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")

	// 1) 删除要覆盖的顶层键（含跨行的数组/内联表续行）
	kept := make([]string, 0, len(lines))
	skipCont := 0
	for _, ln := range lines {
		if skipCont > 0 {
			skipCont += bracketDelta(ln)
			if skipCont < 0 {
				skipCont = 0
			}
			continue
		}
		if key, ok := topLevelKey(ln); ok {
			if _, want := topKeys[key]; want {
				if d := bracketDelta(ln); d > 0 {
					skipCont = d
				}
				continue
			}
		}
		kept = append(kept, ln)
	}

	// 2) 删除要覆盖的 [section] 整段
	filtered := make([]string, 0, len(kept))
	dropping := false
	for _, ln := range kept {
		if name, ok := sectionName(ln); ok {
			_, replace := sections[name]
			dropping = replace
			if dropping {
				continue
			}
			filtered = append(filtered, ln)
			continue
		}
		if dropping {
			continue
		}
		filtered = append(filtered, ln)
	}

	// 3) 顶层键必须排在所有表之前
	head := make([]string, 0, len(keyOrder))
	for _, k := range keyOrder {
		head = append(head, topKeys[k])
	}
	body := strings.TrimRight(strings.Join(filtered, "\n"), "\n")

	var b strings.Builder
	if len(head) > 0 {
		b.WriteString(strings.Join(head, "\n"))
		b.WriteString("\n")
	}
	if body != "" {
		b.WriteString(body)
		b.WriteString("\n")
	}
	if len(secOrder) > 0 {
		b.WriteString("\n")
		b.WriteString(joinSections(sections, secOrder))
	}
	return b.String()
}

// splitTOML 把 TOML 文本拆成顶层键与小节，并保留出现顺序。
func splitTOML(src string) (map[string]string, []string, map[string]string, []string) {
	topKeys := map[string]string{}
	var keyOrder []string
	sections := map[string]string{}
	var secOrder []string

	var curName string
	var curLines []string
	flush := func() {
		if curName == "" {
			return
		}
		sections[curName] = strings.Join(curLines, "\n")
		secOrder = append(secOrder, curName)
		curLines = nil
	}
	for _, ln := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if name, ok := sectionName(ln); ok {
			flush()
			curName = name
			curLines = []string{strings.TrimRight(ln, " \t")}
			continue
		}
		if curName != "" {
			curLines = append(curLines, ln)
			continue
		}
		if key, ok := topLevelKey(ln); ok {
			if _, seen := topKeys[key]; !seen {
				keyOrder = append(keyOrder, key)
			}
			topKeys[key] = ln
		}
	}
	flush()
	return topKeys, keyOrder, sections, secOrder
}

// joinSections 按给定顺序拼回小节文本。
func joinSections(sections map[string]string, order []string) string {
	var b strings.Builder
	for i, n := range order {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(strings.TrimRight(sections[n], "\n"))
		b.WriteString("\n")
	}
	return b.String()
}

// topLevelKey 判断一行是否为「顶层 key = value」（不在任何表内）。
func topLevelKey(ln string) (string, bool) {
	t := strings.TrimSpace(ln)
	if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "[") {
		return "", false
	}
	i := strings.Index(t, "=")
	if i <= 0 {
		return "", false
	}
	key := strings.TrimSpace(t[:i])
	key = strings.Trim(key, `"'`)
	if key == "" || strings.ContainsAny(key, " \t") {
		return "", false
	}
	return key, true
}

// sectionName 识别 [a.b] / [[a.b]] 表头。
func sectionName(ln string) (string, bool) {
	t := strings.TrimSpace(ln)
	if !strings.HasPrefix(t, "[") {
		return "", false
	}
	t = strings.TrimPrefix(t, "[")
	t = strings.TrimPrefix(t, "[")
	end := strings.Index(t, "]")
	if end <= 0 {
		return "", false
	}
	return strings.TrimSpace(t[:end]), true
}

// bracketDelta 估算一行的括号增量，用于跳过跨行数组。
func bracketDelta(ln string) int {
	return strings.Count(ln, "[") + strings.Count(ln, "{") -
		strings.Count(ln, "]") - strings.Count(ln, "}")
}

// fileExists 判断路径是否存在且为普通文件。
func fileExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
