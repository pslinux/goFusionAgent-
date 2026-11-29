package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"fusionagent/internal/agents"
	"fusionagent/internal/config"
	"fusionagent/internal/db"
	"fusionagent/internal/terminal"
)

// handleTerminals 列出所有终端会话
func (s *Server) handleTerminals(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]interface{}{
		"shell":    s.terms.Shell(),
		"sessions": s.terms.List(),
	})
}

// handleTerminal 负责终端 WebSocket 连接；同一 id 重连时复用已有 PTY 会话
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/terminal/"), "/")
	if id == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "缺少 terminal id"})
		return
	}

	// HTTP DELETE：显式关闭并回收会话
	if r.Method == http.MethodDelete {
		s.terms.Close(id)
		writeJSON(w, 200, map[string]interface{}{"closed": id})
		return
	}
	// 注意（v3.0.0）：终端输出的「右侧预览」与「用默认应用打开」接口已移除。
	// 右侧面板改为浏览左侧文件（/api/file/*），终端缓冲不再对外暴露成「预览」。

	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()

	sess, ok := s.terms.Get(id)
	if !ok {
		spec, err := s.buildTerminalSpec(id, r.URL.Query())
		if err != nil {
			_ = ws.WriteJSON(terminal.Message{Type: "error", Data: err.Error()})
			return
		}
		sess, _, err = s.terms.Create(spec)
		if err != nil {
			_ = ws.WriteJSON(terminal.Message{Type: "error", Data: err.Error()})
			return
		}
		// 审计 + 会话落库：便于「会话历史」与问题回溯
		s.auditReq(r, "terminal.create", id, map[string]interface{}{
			"agentId": spec.AgentID, "model": spec.Model, "dir": spec.Dir,
		}, "ok", 0)
		if s.db != nil {
			_ = s.db.UpsertSessionStart(db.TerminalSession{
				ID: id, AgentID: spec.AgentID, AgentName: spec.AgentName,
				Model: spec.Model, Provider: spec.Provider, Dir: spec.Dir,
				Title: filepath.Base(spec.Dir), IP: clientIP(r), User: auditActor(r),
			})
		}
	}

	subID, backlog, stream := sess.Subscribe()
	defer sess.Unsubscribe(subID)

	// 会话轮次采集：把「用户输入 → Agent 反馈」配对落库，供「会话历史」与掉线续接
	rec := s.recorderFor(id)

	var writeMu sync.Mutex
	send := func(m terminal.Message) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return ws.WriteJSON(m)
	}

	// 先回放历史，避免刷新页面后终端空白
	for _, m := range backlog {
		if err := send(m); err != nil {
			return
		}
	}

	done := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done) }) }
	defer stop()

	go func() {
		for {
			select {
			case m := <-stream:
				// 采集 Agent 反馈（仅 output 类型）
				if m.Type == "output" {
					rec.OnOutput(m.Data)
				}
				if err := send(m); err != nil {
					stop()
					return
				}
			case <-done:
				return
			}
		}
	}()

	// 读取浏览器输入
	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			// 前端断开（刷新/切页）不销毁会话，保留 PTY 供重连。
			// 同时把「进行中的轮次」标记为 detached：这样重连后能看出
			// 这一轮是掉线期间由 Agent 自己跑完的（用户需求）。
			rec.MarkDetached()
			return
		}
		var in struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			continue
		}
		switch in.Type {
		case "input":
			// 先采集（识别回车提交的问题），再写入 PTY
			rec.OnInput(in.Data)
			_ = sess.Write(in.Data)
		case "resize":
			_ = sess.Resize(in.Cols, in.Rows)
		case "close":
			dropRecorder(id)
			s.terms.Close(id)
			return
		}
	}
}

// withPermissionArgs 把「默认 Agent 权限」翻译成该 Agent 的启动参数并拼到用户参数之后。
//
// 单独抽出来的原因：终端启动与「启动参数预览」（/api/agents/{id}/launch-env）
// 必须用同一份计算，否则界面显示的与实际跑的不是一回事。
func withPermissionArgs(cfg *config.Config, agent config.Agent) string {
	extra := agents.PermissionArgs(agent.ID, agent.Args, cfg.Permissions)
	if extra == "" {
		return agent.Args
	}
	return strings.TrimSpace(agent.Args + " " + extra)
}

// buildTerminalSpec 依据配置与查询参数组装会话启动参数
func (s *Server) buildTerminalSpec(id string, q url.Values) (terminal.Spec, error) {
	cfg := s.store.Get()

	dir := strings.TrimSpace(q.Get("dir"))
	if dir == "" {
		dir, _ = os.Getwd()
	}
	dir = filepath.Clean(dir)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return terminal.Spec{}, errors.New("目录不存在: " + dir)
	}

	node, hasNode := matchTree(cfg.Tree, dir)

	agentID := q.Get("agentId")
	// explicitAgent 表示用户在面板里明确指定了 Agent。
	// 此时目录绑定的模型/提供方只在与该 Agent 一致时才继承，
	// 否则会出现「选 Codex 却显示 Claude 模型」的错误横幅与错误路由。
	explicitAgent := agentID != ""
	if agentID == "" && hasNode {
		agentID = node.AgentID
	}

	// 显式选择「纯 shell」时不启动任何 Agent，直接给一个可用的交互式命令行，
	// 用于排障与执行普通命令。
	if agentID == config.ShellAgentID {
		spec := terminal.Spec{
			ID:        id,
			Dir:       dir,
			AgentID:   config.ShellAgentID,
			AgentName: "Shell",
			Command:   "", // 空命令 → 平台默认 shell
			Model:     "",
			Provider:  "",
			Cols:      atoiDefault(q.Get("cols"), 120),
			Rows:      atoiDefault(q.Get("rows"), 32),
			Env:       nil,
		}
		return spec, nil
	}

	agent, ok := s.agents.Get(agentID)
	if !ok {
		agent = defaultAgent(cfg)
	}

	inheritNode := hasNode && (!explicitAgent || node.AgentID == "" || node.AgentID == agent.ID)

	model := q.Get("model")
	if model == "" {
		if inheritNode && node.Model != "" {
			model = node.Model
		} else {
			model = agent.Model
		}
	}
	provider := agent.ProviderID
	if inheritNode && node.Provider != "" {
		provider = node.Provider
	}
	// 提供方按最终模型校正：模型属于哪家就路由到哪家，
	// 避免「Agent 绑定 anthropic、模型写 gpt-4o」时网关按错误协议转发。
	if p := providerForModel(cfg, model); p != "" && p != provider {
		if _, exists := findProvider(cfg, provider); !exists || !providerServesModel(cfg, provider, model) {
			provider = p
		}
	}
	// 若最终 provider 不存在或未启用（例如内置 google/anthropic 默认关闭），
	// 实际请求会落到默认提供方；这里同步切换，保证模型映射与真实路由一致。
	if prov, ok := findProvider(cfg, provider); !ok || !prov.Enabled {
		if def, err := defaultEnabledProvider(cfg); err == nil {
			provider = def.ID
		}
	}
	// 模型落位：单一模型上游（如 deepseek-v4-flash）无法承接 claude-sonnet-* /
	// gemini-2.5-pro，必须把注入给 CLI 的模型名换成上游真实模型，
	// 否则横幅显示错误、CLI 也可能在本地就拒绝启动。
	if prov, ok := findProvider(cfg, provider); ok && prov.Enabled {
		if len(prov.Models) == 1 && !providerServesModel(cfg, provider, model) {
			model = prov.Models[0]
		}
	}

	spec := terminal.Spec{
		ID:        id,
		Dir:       dir,
		AgentID:   agent.ID,
		AgentName: agent.Name,
		Command:   agent.Command,
		Args:      withPermissionArgs(cfg, agent),
		Model:     model,
		Provider:  provider,
		Cols:      atoiDefault(q.Get("cols"), 120),
		Rows:      atoiDefault(q.Get("rows"), 32),
		Env:       gatewayEnv(cfg, agent, model),
	}
	// 会话保持注入：打开终端就把「长会话协议」落到工作目录并注入环境变量。
	// 刻意放在网关变量之后：keepalive 自己会追加 FUSION_KEEPALIVE_*，
	// 若顺序反过来，Agent 自定义 env 里同名键会覆盖掉注入结果（难排查）。
	if ka := s.prepareKeepAlive(cfg, agent, model, dir, id); ka != nil {
		spec.Env = append(spec.Env, ka.Env...)
		spec.KeepAlive = ka.Header()
	}
	// 用户提示词规则（顶部入口）同样写进约定文件，并注入 FUSION_RULES*
	if rules := s.preparePromptRules(cfg, agent, dir); rules != nil {
		spec.Env = append(spec.Env, rules.EnvVars()...)
		if spec.KeepAlive != "" {
			spec.KeepAlive += "\r\n" + rules.Header()
		} else {
			spec.KeepAlive = rules.Header()
		}
	}
	// 内置自研 Agent：用面板自身的可执行文件启动 `agent` 子命令，
	// 这样用户不需要额外安装任何东西就能得到一个可用的编程助手。
	if agent.Command == SelfCommand {
		if exe, err := os.Executable(); err == nil {
			spec.Command = exe
			spec.Args = "agent"
			if model != "" {
				spec.Args += " --model " + model
			}
			// 内置 Agent 用 --mode 承接全局权限策略。
			// 「完全允许」必须同时给 --dangerously-skip-permissions：
			// 只给 --mode yolo 时高危命令仍会弹确认（见 runtime.Decide 的第 2 步），
			// 那正是用户抱怨的「反复确认」里最烦的一种。
			if m := agentcoreModeForPermissions(cfg.Permissions); m != "" {
				spec.Args += " --mode " + m
			}
			if cfg.Permissions.AllowDestructive {
				spec.Args += " --dangerously-skip-permissions"
			}
		} else {
			spec.Command = ""
			spec.Args = ""
		}
	}
	return spec, nil
}

// agentcoreModeForPermissions 把面板权限策略映射成 agentcore 的模式名。
//
// 为什么不让 agentcore 直接认 "full"：
//
//	模式名是对外契约（CLI 的 --mode、/mode、会话落盘的 mode 字段都用到它），
//	面板这层的 "full" 是产品语言，两者语义相同但受众不同。
//	映射放在边界上，内部保持既有五个模式，不引入第二套词表。
func agentcoreModeForPermissions(p config.Permissions) string {
	if p.IsFullAccess() {
		return "yolo"
	}
	switch strings.ToLower(strings.TrimSpace(p.Mode)) {
	case "accept-edits":
		return "accept-edits"
	case "auto":
		return "auto"
	case "plan":
		return "plan"
	default:
		return "default"
	}
}

// SelfCommand 是内置自研 Agent 的命令占位符（不指向真实外部程序）。
const SelfCommand = "__self__"

// gatewayEnv 生成注入给 Agent 子进程的环境变量，使各 CLI 自动走本地面板网关
func gatewayEnv(cfg *config.Config, agent config.Agent, model string) []string {
	out := []string{}
	if cfg.Gateway.InjectEnv && cfg.Gateway.LocalURL != "" {
		base := strings.TrimRight(cfg.Gateway.LocalURL, "/")
		token := cfg.Gateway.Token
		out = append(out,
			"OPENAI_BASE_URL="+base+"/v1",
			"OPENAI_API_BASE="+base+"/v1",
			"OPENAI_API_KEY="+token,
			"ANTHROPIC_BASE_URL="+base,
			"ANTHROPIC_AUTH_TOKEN="+token,
			"ANTHROPIC_API_KEY="+token,
			// Gemini CLI 走 /v1beta/models/...，Base 必须是网关根（不带 /v1）。
			// 必须显式覆盖：用户系统里常已配置别家网关（如 Cherry 的 23333），
			// 不覆盖就会绕过本面板直连外部服务，并报 providerId:apiModelId 之类错误。
			// 注意只设 GEMINI_API_KEY（不要同时设 GOOGLE_API_KEY，否则 CLI 会告警）。
			"GOOGLE_GEMINI_BASE_URL="+base,
			"GOOGLE_GENAI_BASE_URL="+base,
			"GEMINI_API_KEY="+token,
			// 清空可能从系统继承的冲突变量，避免 CLI 用外部 Key 覆盖我们的令牌
			"GOOGLE_API_KEY=",
			"GOOGLE_GENAI_API_KEY=",
			"FUSION_GATEWAY="+base+"/v1",
			// FUSION_PANEL 是面板根地址（供内置 Agent 拉取提供方、调用 /repair）。
			// 与 FUSION_GATEWAY 的区别：后者已带 /v1，只适合模型请求。
			"FUSION_PANEL="+base,
			"FUSION_TOKEN="+token,
			"FUSION_AGENT_ID="+agent.ID,
			"FUSION_AGENT_MODEL="+model,
		)
		if model != "" {
			out = append(out, "GEMINI_MODEL="+model)
		}
		if agent.ProviderID != "" {
			out = append(out, "FUSION_PROVIDER_ID="+agent.ProviderID)
		}
		// Claude Code 等 Anthropic 系 CLI 优先读 ANTHROPIC_MODEL。
		// 这里只要模型非空就注入：单一模型上游（如 deepseek-v4-flash）需要
		// 让 CLI 直接请求它，而不是它自己的默认模型名。
		if model != "" {
			out = append(out, "ANTHROPIC_MODEL="+model)
			// 同步覆盖各档位，避免 CLI 内部按档位回落到不存在的模型
			out = append(out,
				"ANTHROPIC_DEFAULT_OPUS_MODEL="+model,
				"ANTHROPIC_DEFAULT_SONNET_MODEL="+model,
				"ANTHROPIC_DEFAULT_HAIKU_MODEL="+model,
			)
		}
	}
	for k, v := range agent.Env {
		if strings.TrimSpace(k) == "" {
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

// defaultEnabledProvider 返回默认（或首个启用）提供方，与网关路由保持一致
func defaultEnabledProvider(cfg *config.Config) (config.Provider, error) {
	if p, ok := findProvider(cfg, cfg.Gateway.Default); ok && p.Enabled && p.BaseURL != "" {
		return p, nil
	}
	best := config.Provider{}
	found := false
	for _, p := range cfg.Gateway.Providers {
		if !p.Enabled || p.BaseURL == "" {
			continue
		}
		if !found || p.Priority < best.Priority {
			best, found = p, true
		}
	}
	if !found {
		return config.Provider{}, errors.New("没有启用的模型提供方")
	}
	return best, nil
}

// findProvider 按 ID 找提供方
func findProvider(cfg *config.Config, id string) (config.Provider, bool) {
	for _, p := range cfg.Gateway.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return config.Provider{}, false
}

// providerServesModel 判断提供方是否声明了该模型（provider/model 前缀形式也算）
func providerServesModel(cfg *config.Config, id, model string) bool {
	p, ok := findProvider(cfg, id)
	if !ok {
		return false
	}
	for _, m := range p.Models {
		if m == model {
			return true
		}
	}
	return false
}

// providerForModel 按模型名反查提供方（忽略 provider/model 前缀）
func providerForModel(cfg *config.Config, model string) string {
	if model == "" {
		return ""
	}
	name := model
	if i := strings.Index(name, "/"); i > 0 {
		if _, ok := findProvider(cfg, name[:i]); ok {
			return name[:i]
		}
		name = name[i+1:]
	}
	best := ""
	bestPriority := 1 << 30
	for _, p := range cfg.Gateway.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if m == name && p.Priority < bestPriority {
				best, bestPriority = p.ID, p.Priority
			}
		}
	}
	return best
}

func defaultAgent(cfg *config.Config) config.Agent {
	for _, a := range cfg.Agents {
		if a.Builtin {
			return a
		}
	}
	if len(cfg.Agents) > 0 {
		return cfg.Agents[0]
	}
	return config.Agent{ID: "", Name: "Shell"}
}

// matchTree 目录最长前缀匹配（按路径段比较，避免 D:\proj 误匹配 D:\proj2）
func matchTree(tree []config.TreeNode, dir string) (config.TreeNode, bool) {
	var best config.TreeNode
	bestLen := -1
	for _, n := range tree {
		if n.Path == "" {
			continue
		}
		if !pathWithin(dir, n.Path) {
			continue
		}
		if l := len(filepath.Clean(n.Path)); l > bestLen {
			best = n
			bestLen = l
		}
	}
	return best, bestLen >= 0
}

// pathWithin 判断 dir 是否等于 root 或位于 root 之下
func pathWithin(dir, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(dir))
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return def
		}
		n = n*10 + int(r-'0')
		if n > 10000 {
			return def
		}
	}
	if n <= 0 {
		return def
	}
	return n
}
