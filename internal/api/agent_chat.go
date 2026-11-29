package api

// 内置 Agent 的面板侧服务：把 agentcore 的会话能力暴露为 HTTP/SSE。
//
// 对应 Antigravity CLI 的「Remote Control 浏览器视图」：
//   - 网页里直接对话，事件流（文本 / 思考 / 工具卡片 / 用量）实时推送
//   - 权限确认通过 POST /api/agent/approve 回传
//   - 会话可列举、续接、分叉、压缩、检查点回退、导出
//
// 与 CLI 的差别只在「谁来确认权限」：CLI 读 stdin，网页发一个请求。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/agentcore"
	"fusionagent/internal/config"
)

// agentChat 是一次「网页会话」的服务端状态。
type agentChat struct {
	mu      sync.Mutex
	Session *agentcore.Session
	Runtime *agentcore.Runtime
	Agent   *agentcore.Agent

	// 待确认请求：id → chan
	pending map[string]chan approvalReply
	seq     int

	// 事件广播：多个浏览器窗口可同时看同一会话
	subs map[chan agentcore.Event]struct{}
	// 事件历史（供刷新后回放最后 N 条）
	history []agentcore.Event

	busy       bool
	lastActive time.Time
}

type approvalReply struct {
	allow    bool
	remember bool
	// allowAll 表示用户在确认卡片上选了「全部同意（本会话）」：
	// 之后同类与**不同类**的操作都不再问（高危除外，除非同时选 allowAllDanger）。
	allowAll       bool
	allowAllDanger bool
}

// agentChatHub 管理所有网页会话（按 sessionID 索引）。
type agentChatHub struct {
	mu      sync.Mutex
	items   map[string]*agentChat
	store   *agentcore.SessionStore
	onClose func()
}

func newAgentChatHub() *agentChatHub {
	return &agentChatHub{items: map[string]*agentChat{}, store: agentcore.DefaultSessionStore()}
}

func (h *agentChatHub) get(id string) (*agentChat, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.items[id]
	return c, ok
}

func (h *agentChatHub) put(c *agentChat) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items[c.Session.ID] = c
}

func (h *agentChatHub) CloseAll() {
	h.mu.Lock()
	items := make([]*agentChat, 0, len(h.items))
	for _, c := range h.items {
		items = append(items, c)
	}
	h.items = map[string]*agentChat{}
	h.mu.Unlock()
	for _, c := range items {
		c.close()
	}
}

// chatbotApprover 通过 SSE 推送确认请求，等待网页回复。
type chatbotApprover struct{ c *agentChat }

func (a *chatbotApprover) Approve(req agentcore.ApprovalRequest) (bool, bool, error) {
	c := a.c
	id := c.nextApprovalID()
	ch := make(chan approvalReply, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()

	c.broadcast(agentcore.Event{
		Type: "approval",
		Tool: &agentcore.ToolCall{ID: id, Name: req.Tool, Args: mustJSON(map[string]any{
			"title": req.Title, "detail": req.Detail, "diff": req.Diff,
			"risk": req.Risk, "ruleHit": req.RuleHit,
		})},
		Text: req.Title,
	})

	select {
	case reply := <-ch:
		// 「全部同意」在运行时上生效：它是会话级开关，不只是这一条回复。
		// 放在这里而不是 resolveApproval 里，是因为只有真正消费了这次确认，
		// 开关才应该生效（用户点了「拒绝」不应该顺带打开放行）。
		if reply.allow && reply.allowAll {
			c.Runtime.SetAllowAll(true, reply.allowAllDanger)
		}
		return reply.allow, reply.remember, nil
	case <-time.After(10 * time.Minute):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return false, false, fmt.Errorf("确认超时（10 分钟）：已按拒绝处理")
	}
}

func (c *agentChat) nextApprovalID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	return fmt.Sprintf("ap-%d", c.seq)
}

func (c *agentChat) resolveApproval(id string, allow, remember bool) bool {
	return c.resolveApprovalFull(id, allow, remember, false, false)
}

// resolveApprovalFull 是带「全部同意」的版本。
//
// 为什么保留 resolveApproval：已有调用点（与旧前端）只传两个字段，
// 语义必须仍然是「允许一次 / 本次会话都允许」，不能因为升级而行为漂移。
func (c *agentChat) resolveApprovalFull(id string, allow, remember, allowAll, allowAllDanger bool) bool {
	c.mu.Lock()
	ch, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
	}
	c.mu.Unlock()
	if ok {
		ch <- approvalReply{allow: allow, remember: remember, allowAll: allowAll, allowAllDanger: allowAllDanger}
	}
	return ok
}

func (c *agentChat) subscribe() chan agentcore.Event {
	ch := make(chan agentcore.Event, 256)
	c.mu.Lock()
	c.subs[ch] = struct{}{}
	hist := append([]agentcore.Event{}, c.history...)
	c.mu.Unlock()
	for _, e := range hist {
		select {
		case ch <- e:
		default:
		}
	}
	return ch
}

func (c *agentChat) unsubscribe(ch chan agentcore.Event) {
	c.mu.Lock()
	delete(c.subs, ch)
	c.mu.Unlock()
	close(ch)
}

func (c *agentChat) broadcast(e agentcore.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// 保留最近 400 条，避免长时间会话吃内存
	c.history = append(c.history, e)
	if len(c.history) > 400 {
		c.history = c.history[len(c.history)-400:]
	}
	for ch := range c.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

func (c *agentChat) close() {
	c.Runtime.Close()
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ---------- 设置装配 ----------

// agentSettingsFromPanel 由面板配置构造 agentcore 设置。
//
// 面板是「模型来源」的唯一真相：提供方、Token、默认模型都从这里来；
// 用户级/项目级 settings.json 只补充「行为」（模式、规则、hooks、MCP）。
func (s *Server) agentSettingsFromPanel(model, workDir string) *agentcore.Settings {
	cfg := s.store.Get()
	if model == "" {
		// 注意：Gateway.Default 是「提供方 ID」（如 qhbig），不是模型名。
		// 早期直接把它当模型用，界面上会显示成 "qhbig"，虽然请求能靠
		// 「单模型上游自动改写」歪打正着跑通，但可读性与可预期性都很差。
		// 这里改成：默认提供方的首个模型。
		model = defaultModelOf(cfg)
	}
	provs := []agentcore.Provider{}
	for _, p := range cfg.Gateway.Providers {
		if !p.Enabled || p.BaseURL == "" {
			continue
		}
		proto := p.Protocol
		switch proto {
		case "", "both":
			proto = "openai"
		}
		key := p.APIKey
		if key == "" {
			key = cfg.Gateway.Token
		}
		provs = append(provs, agentcore.Provider{
			ID: p.ID, Name: p.Name, Protocol: proto, BaseURL: p.BaseURL,
			APIKey: key, Models: p.Models, Headers: p.Headers, AuthStyle: p.AuthStyle,
		})
	}
	// 用户/项目级设置优先补充行为项；providers 以面板为准（避免两处配置打架）
	userSettings, _, err := agentcore.LoadSettings(workDir, "")
	base := agentcore.DefaultSettings()
	if err == nil && userSettings != nil {
		base = userSettings
	}
	if len(provs) > 0 {
		base.Providers = provs
	}
	// 提示词规则从面板配置注入到设置：内置 Agent 的系统提示要用它，
	// 而 settings.json 是用户本机文件，面板不该去改它。
	base.PromptRules = cfg.PromptRules.EffectiveText()
	// 默认权限策略：新会话从这里起步（用户可在对话框里临时改，改完覆盖这里）。
	//
	// 为什么在这里而不是 ensureChat 里做：ensureChat 会加载**已有会话**，
	// 旧会话应当保留它自己的模式（用户当时的选择），不能被全局默认值改掉。
	if m := agentcoreModeForPermissions(cfg.Permissions); m != "" {
		if mm, ok := agentcore.ValidMode(m); ok {
			base.Mode = mm
		}
	}
	// 「完全允许」还要放开高危命令，否则 rm -rf / 之类仍会弹确认
	base.AllowDestructive = base.AllowDestructive || cfg.Permissions.AllowDestructive
	if model != "" {
		base.Model = model
	}
	if base.Model == "" && len(base.Providers) > 0 && len(base.Providers[0].Models) > 0 {
		base.Model = base.Providers[0].Models[0]
	}
	return base
}

// defaultModelOf 返回默认提供方的首个模型名。
//
// 面板配置里有两个不同的概念，容易混：
//   - gateway.default 是「提供方 ID」（如 qhbig / openai）
//   - 用户实际要的模型名在 providers[].models（如 deepseek-v4-flash）
//
// 内置 Agent 需要的是后者。之前直接把前者当模型名用，界面上就会显示 "qhbig"。
func defaultModelOf(cfg *config.Config) string {
	// 1) 默认提供方
	for _, p := range cfg.Gateway.Providers {
		if p.ID == cfg.Gateway.Default && p.Enabled && len(p.Models) > 0 {
			return p.Models[0]
		}
	}
	// 2) 首个已启用提供方
	for _, p := range cfg.Gateway.Providers {
		if p.Enabled && p.BaseURL != "" && len(p.Models) > 0 {
			return p.Models[0]
		}
	}
	return ""
}

// ensureChat 取得（或创建）一个网页会话。
func (s *Server) ensureChat(sessionID, workDir, model string) (*agentChat, error) {
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(workDir); err == nil {
		workDir = abs
	}
	if sessionID != "" {
		if c, ok := s.chats.get(sessionID); ok {
			return c, nil
		}
	}

	settings := s.agentSettingsFromPanel(model, workDir)
	var sess *agentcore.Session
	if sessionID != "" {
		loaded, err := s.chats.store.Load(sessionID)
		if err != nil {
			return nil, fmt.Errorf("会话不存在：%s", sessionID)
		}
		sess = loaded
		if model != "" {
			sess.SetModel(model)
		}
		if workDir != "" {
			sess.SetWorkDir(workDir)
		}
	} else {
		sess = agentcore.NewSession(workDir, settings.Model, settings.Mode)
	}
	s.chats.store.Attach(sess)

	c := &agentChat{
		Session: sess,
		pending: map[string]chan approvalReply{},
		subs:    map[chan agentcore.Event]struct{}{},
	}
	settings.Mode = sess.Mode
	rt := agentcore.NewRuntime(settings, sess.WorkDir, &chatbotApprover{c: c})
	// 必须把会话交给 Runtime：步骤清单等「跟会话走」的状态要写回会话，
	// 否则刷新页面/切会话后进度条会凭空消失（Runtime 是一次连接的对象）。
	rt.Session = sess
	// 恢复上次的步骤清单：切换会话回来时要能看到做到哪一步。
	if len(sess.Steps) > 0 {
		rt.RestoreSteps(sess.Steps)
	}
	rt.Emit = c.broadcast
	ag := agentcore.NewAgent(sess, rt)
	ag.Emit = c.broadcast
	ag.OnTool = func(phase string, call agentcore.ToolCall, res string, err error) {
		if phase != "start" {
			// 工具成功结束后才记账：失败的写操作文件没变，
			// 记进去会让「Agent 生成」里出现一个还是旧内容的文件。
			if phase == "done" && err == nil {
				s.recordArtifacts(c, call)
			}
			return
		}
		c.broadcast(agentcore.Event{Type: "tool", Tool: &call})
	}

	c.Runtime = rt
	c.Agent = ag
	s.chats.put(c)
	return c, nil
}

// ---------- HTTP 处理 ----------

// handleAgentChat 处理内置 Agent 的全部面板接口。
//
// 路由（前缀 /api/agent/）：
//
//	GET  sessions                     会话列表
//	POST sessions                     新建会话 {dir, model} → {sessionId}
//	DELETE sessions                   批量删除 {"ids":[...]} → {deleted,missing,failed}
//	GET  sessions/{id}                会话详情（含消息与统计）
//	POST sessions/{id}/resume         绑定并返回会话
//	POST sessions/{id}/fork           分叉
//	POST sessions/{id}/compact        压缩
//	POST sessions/{id}/checkpoint     打检查点
//	POST sessions/{id}/rewind         回退
//	POST sessions/{id}/rename         重命名
//	DELETE sessions/{id}              删除
//	GET  sessions/{id}/export?format= 导出 md/json
//	POST chat                         SSE 流式对话 {sessionId?, dir?, model?, prompt, images}
//	POST slash                        执行斜杠命令 {sessionId?, line}
//	POST approve                      权限确认 {sessionId, id, allow, remember}
//	GET  state                        当前状态（模型/模式/清单/后台任务/MCP/skills）
//	GET  tools                        工具清单
//	POST settings                     更新模式/规则等
func (s *Server) handleAgentChat(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/agent/")
	path = strings.Trim(path, "/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, 200, map[string]any{
			"ok": true, "endpoints": []string{
				"sessions", "chat", "slash", "approve", "state", "tools", "settings",
			},
			"note": "内置 Fusion Agent（已吸收 Antigravity CLI 1.5.10 能力，无需 Google 登录）",
		})
		return
	}

	switch parts[0] {
	case "chat":
		s.handleAgentChatStream(w, r)
	case "slash":
		s.handleAgentSlash(w, r)
	case "approve":
		s.handleAgentApprove(w, r)
	case "permissions":
		// 会话级「全部同意」开关（v3.4.0）：GET 读、POST 写。
		// 注意与 /api/permissions（全局默认 Agent 权限策略）不是一回事：
		// 那个是持久策略，这个是「本次会话别烦我」。
		s.handleAgentPermissions(w, r)
	case "state":
		s.handleAgentState(w, r)
	case "tools":
		s.handleAgentTools(w, r)
	case "settings":
		s.handleAgentSettings(w, r)
	case "bootstrap":
		s.handleAgentBootstrap(w, r)
	case "sessions":
		if len(parts) == 1 {
			s.handleAgentSessions(w, r)
			return
		}
		s.handleAgentSessionItem(w, r, parts[1], parts[2:])
	default:
		writeJSON(w, 404, map[string]any{"error": "未知接口：" + path})
	}
}

func (s *Server) handleAgentSessions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, err := s.chats.store.List()
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"items": items, "total": len(items)})
	case http.MethodPost:
		var body struct {
			Dir   string `json:"dir"`
			Model string `json:"model"`
			Title string `json:"title"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// 目录必须存在才能建会话：以前直接 200 返回 workDir=D:\no-such-dir，
		// 用户要到第一次让 Agent 读写文件时才发现失败（错误信息还很难懂）。
		// 在入口就拒绝，并说清「怎么做」。
		if d := strings.TrimSpace(body.Dir); d != "" {
			if st, err := os.Stat(d); err != nil || !st.IsDir() {
				writeJSON(w, 400, map[string]any{
					"error": fmt.Sprintf("工作目录不存在或不是目录：%s（先在左侧选择或新建目录）", d),
				})
				return
			}
		}
		c, err := s.ensureChat("", body.Dir, body.Model)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		if body.Title != "" {
			c.Session.SetTitle(body.Title)
		}
		if err := s.chats.store.Save(c.Session); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{
			"sessionId": c.Session.ID, "title": c.Session.Title,
			"model": c.Session.Model, "mode": c.Session.Mode, "workDir": c.Session.WorkDir,
		})
	case http.MethodDelete:
		// 批量删除：DELETE /api/agent/sessions {"ids":["s-x","s-y"]}
		//
		// 单个删除走 /api/agent/sessions/{id}（已在 handleAgentSessionItem 实现）；
		// 这里只补齐「一次删多条」，供侧栏多选后一键清理。
		var body struct {
			IDs []string `json:"ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "请求体需要 JSON：{\"ids\":[\"s-...\"]}"})
			return
		}
		if len(body.IDs) == 0 {
			writeJSON(w, 400, map[string]any{"error": "ids 不能为空"})
			return
		}
		// 先关内存态（含正在回复的），再删磁盘：顺序反了会让运行中的会话
		// 在关闭时把内容重新落盘，出现「删了又回来」。
		res := s.deleteChatSession(body.IDs...)
		requested := len(body.IDs)
		// 空切片会序列化成 null，前端 .length 直接崩；
		// 统一收敛为 [] 是本项目的既定契约（见 publicConfig 的同款处理）。
		deleted := res.Deleted
		if deleted == nil {
			deleted = []string{}
		}
		missing := res.Missing
		if missing == nil {
			missing = []string{}
		}
		failed := res.Failed
		if failed == nil {
			failed = map[string]string{}
		}
		running := res.WasRunning
		if running == nil {
			running = []string{}
		}
		s.auditReq(r, "agent.session.delete_batch", fmt.Sprintf("%d 条", len(deleted)), map[string]any{
			"requested": requested, "deleted": len(deleted),
			"missing": len(missing), "failed": len(failed), "running": len(running),
		}, "ok", 0)
		writeJSON(w, 200, map[string]any{
			"ok": len(failed) == 0, "deleted": deleted, "missing": missing,
			"failed": failed, "count": len(deleted),
			"requested": requested, "wasRunning": running,
		})
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

// deleteResult 汇总一次删除动作的真实结果。
//
// 为什么单条与批量共用：删除是破坏性动作，两条路径若各写一遍，
// 「内存态没关」「删了又落盘」「不存在算不算失败」这些细节迟早会分叉。
type deleteResult struct {
	Deleted    []string
	Missing    []string
	Failed     map[string]string
	WasRunning []string
}

// deleteChatSession 删除一个网页会话：先停内存态（含在跑的回复），再删磁盘。
//
// 顺序不能反：会话里每轮结束都会 Save，若先删文件再关内存，
// 正在回复的那一轮结束时会把它重新写回磁盘，出现「删了又回来」。
func (s *Server) deleteChatSession(ids ...string) deleteResult {
	res := deleteResult{Failed: map[string]string{}}
	for _, id := range ids {
		if c, ok := s.chats.get(id); ok {
			if c.isBusy() {
				res.WasRunning = append(res.WasRunning, id)
			}
			// 解绑存储后再关：running 的那一轮结束时就不会把文件写回来
			c.Session.Detach()
			c.close()
			s.chats.mu.Lock()
			delete(s.chats.items, id)
			s.chats.mu.Unlock()
		}
	}
	deleted, missing, failed := s.chats.store.DeleteMany(ids)
	res.Deleted = deleted
	res.Missing = missing
	for k, v := range failed {
		res.Failed[k] = v
	}
	return res
}

func (s *Server) handleAgentSessionItem(w http.ResponseWriter, r *http.Request, id string, rest []string) {
	action := ""
	if len(rest) > 0 {
		action = rest[0]
	}
	switch {
	case action == "" && r.Method == http.MethodGet:
		// 详情：优先内存，其次磁盘
		if c, ok := s.chats.get(id); ok {
			writeSessionDetail(w, c)
			return
		}
		sess, err := s.chats.store.Load(id)
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": "会话不存在"})
			return
		}
		writeJSON(w, 200, map[string]any{
			"sessionId": sess.ID, "title": sess.Title, "model": sess.Model, "mode": sess.Mode,
			"workDir": sess.WorkDir, "messages": sess.Snapshot(), "turns": sess.Turns,
			"promptTokens": sess.PromptTokens, "completionTokens": sess.CompletionTokens,
			"checkpoints": sess.CheckpointList(), "alive": false,
		})

	case action == "" && r.Method == http.MethodDelete:
		res := s.deleteChatSession(id)
		status := "ok"
		if len(res.Failed) > 0 {
			status = "fail"
		}
		s.auditReq(r, "agent.session.delete", id, map[string]any{
			"deleted": len(res.Deleted), "missing": len(res.Missing), "wasRunning": res.WasRunning,
		}, status, 0)
		if len(res.Failed) > 0 {
			writeJSON(w, 500, map[string]any{"error": res.Failed[id], "failed": res.Failed})
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok": true, "deleted": id, "count": len(res.Deleted),
			"wasRunning": res.WasRunning, "missing": len(res.Missing) > 0,
		})

	case action == "resume":
		var body struct {
			Dir   string `json:"dir"`
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		c, err := s.ensureChat(id, body.Dir, body.Model)
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		s.auditReq(r, "agent.session.resume", id, nil, "ok", 0)
		writeSessionDetail(w, c)

	case action == "fork":
		c, err := s.chats.store.Load(id)
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		f := c.Fork()
		s.chats.store.Attach(f)
		if err := s.chats.store.Save(f); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"sessionId": f.ID, "parentId": f.ParentID, "title": f.Title})

	case action == "compact":
		c, err := s.ensureChat(id, "", "")
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		var body struct {
			Keep int `json:"keep"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		msg := c.Session.Compact(body.Keep, "manual")
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "messages": c.Session.Len()})

	case action == "checkpoint":
		c, err := s.ensureChat(id, "", "")
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		var body struct {
			Label string `json:"label"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		label := body.Label
		if label == "" {
			label = "面板检查点 " + time.Now().Format("15:04:05")
		}
		c.Session.Checkpoint(label)
		writeJSON(w, 200, map[string]any{"ok": true, "checkpoints": c.Session.CheckpointList()})

	case action == "rewind":
		c, err := s.ensureChat(id, "", "")
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		var body struct {
			Index int `json:"index"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		msg, err := c.Session.Rewind(body.Index)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "messages": c.Session.Snapshot()})

	case action == "rename":
		c, err := s.ensureChat(id, "", "")
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		var body struct {
			Title string `json:"title"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.TrimSpace(body.Title) == "" {
			writeJSON(w, 400, map[string]any{"error": "标题不能为空"})
			return
		}
		c.Session.SetTitle(body.Title)
		writeJSON(w, 200, map[string]any{"ok": true, "title": c.Session.Title})

	case action == "export":
		c, err := s.ensureChat(id, "", "")
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		if strings.EqualFold(r.URL.Query().Get("format"), "json") {
			writeJSON(w, 200, map[string]any{"ok": true, "content": c.Session.ExportJSON(), "format": "json"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "content": c.Session.ExportMarkdown(), "format": "md"})

	default:
		writeJSON(w, 404, map[string]any{"error": "未知操作：" + action})
	}
}

func writeSessionDetail(w http.ResponseWriter, c *agentChat) {
	writeJSON(w, 200, map[string]any{
		"sessionId": c.Session.ID, "title": c.Session.Title, "model": c.Session.Model,
		"mode": c.Session.Mode, "workDir": c.Session.WorkDir,
		"messages": c.Session.Snapshot(), "turns": c.Session.Turns,
		"promptTokens": c.Session.PromptTokens, "completionTokens": c.Session.CompletionTokens,
		"checkpoints": c.Session.CheckpointList(), "alive": true,
		"settings": map[string]any{
			"mode": c.Runtime.Settings.Mode, "model": c.Runtime.Settings.Model,
			"providers": len(c.Runtime.Settings.Providers),
		},
	})
}

// handleAgentChatStream 是核心：SSE 流式对话。
func (s *Server) handleAgentChatStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	var body struct {
		SessionID string   `json:"sessionId"`
		Dir       string   `json:"dir"`
		Model     string   `json:"model"`
		Prompt    string   `json:"prompt"`
		Images    []string `json:"images"`
		Mode      string   `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.Prompt) == "" && len(body.Images) == 0 {
		writeJSON(w, 400, map[string]any{"error": "prompt 不能为空"})
		return
	}

	c, err := s.ensureChat(body.SessionID, body.Dir, body.Model)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	if body.Mode != "" {
		if m, ok := agentcore.ValidMode(body.Mode); ok {
			c.Runtime.Settings.Mode = m
			c.Session.SetMode(m)
		}
	}

	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		writeJSON(w, 409, map[string]any{"error": "该会话正在回复中，请稍候或先停止"})
		return
	}
	c.busy = true
	c.lastActive = time.Now()
	c.history = nil // 新一轮开始，重置回放缓冲
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, 500, map[string]any{"error": "当前连接不支持流式响应"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)

	ch := c.subscribe()
	defer c.unsubscribe(ch)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// 先告诉前端会话元信息（便于立即渲染标题/模型）
	sendSSE(w, flusher, agentcore.Event{Type: "session", Text: mustJSON(map[string]any{
		"sessionId": c.Session.ID, "title": c.Session.Title,
		"model": c.Session.Model, "mode": c.Runtime.Settings.Mode, "workDir": c.Session.WorkDir,
	})})

	done := make(chan error, 1)
	go func() {
		err := c.Agent.RunTurn(ctx, body.Prompt, body.Images)
		done <- err
	}()

	start := time.Now()
	var runErr error
	// 心跳：长时间静默时保持连接（思考阶段可能几分钟没有事件）
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

loop:
	for {
		select {
		case <-ctx.Done():
			runErr = ctx.Err()
			break loop
		case e, ok := <-ch:
			if !ok {
				break loop
			}
			sendSSE(w, flusher, e)
		case err := <-done:
			runErr = err
			// 把缓冲里剩余事件吐完
			for {
				select {
				case e := <-ch:
					sendSSE(w, flusher, e)
				default:
					break
				}
				break
			}
			break loop
		case <-ticker.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
	// 等 goroutine 收尾（它可能还在写事件）
	if runErr == nil {
		select {
		case err := <-done:
			runErr = err
		case <-time.After(2 * time.Second):
		}
	}

	tail := map[string]any{
		"sessionId": c.Session.ID, "title": c.Session.Title,
		"turns": c.Session.Turns, "promptTokens": c.Session.PromptTokens,
		"completionTokens": c.Session.CompletionTokens,
		"durationMs":       time.Since(start).Milliseconds(),
		"messages":         c.Session.Len(),
	}
	if runErr != nil {
		tail["error"] = runErr.Error()
		sendSSE(w, flusher, agentcore.Event{Type: "error", Message: runErr.Error()})
	}
	sendSSE(w, flusher, agentcore.Event{Type: "end", Text: mustJSON(tail)})
	s.auditReq(r, "agent.chat", c.Session.ID, map[string]any{
		"turns": c.Session.Turns, "messages": c.Session.Len(),
	}, statusFromErr(runErr), time.Since(start))
}

func statusFromErr(err error) string {
	if err == nil {
		return "ok"
	}
	return "fail"
}

func sendSSE(w http.ResponseWriter, f http.Flusher, e agentcore.Event) {
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	fmt.Fprintf(w, "data: %s\n\n", b)
	f.Flush()
}

// handleAgentBootstrap 供「面板外部的本地客户端」拉取模型来源。
//
// 为什么需要它：CLI 侧（fusionagent agent）没有浏览器 cookie，但面板可能
// 开着登录。我们不希望为了「CLI 能读提供方」而放开整个 /api/config。
// 因此单独开一个只读接口：
//   - 只在「请求来自回环地址」且「携带面板令牌（gateway.token）」时返回
//   - 只返回模型路由需要的最小字段：id/name/protocol/baseUrl/models，
//     Key 会用面板令牌替代（CLI 请求网关时用令牌即可，无需上游真 Key）
//
// GET /api/agent/bootstrap?token=xxx
func (s *Server) handleAgentBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	cfg := s.store.Get()
	token := strings.TrimSpace(cfg.Gateway.Token)
	given := strings.TrimSpace(r.URL.Query().Get("token"))
	if given == "" {
		given = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	if token != "" && given != token {
		writeJSON(w, 401, map[string]any{"error": "令牌不匹配（需要面板网关令牌）"})
		return
	}
	// 关键：baseUrl 必须是「本面板网关」而不是上游地址。
	//
	// 早期这里回填的是 p.BaseURL（上游），同时 apiKey 又被换成网关令牌，
	// 于是 CLI 拿着网关令牌直连上游 → 上游返回 401 {"error":"Unauthorized"}，
	// 而面板内对话（走本地网关、用上游真 Key）却完全正常，现象极易被误判为
	// 「Key 失效」。两者的鉴权域不同：网关令牌只对面板有效。
	//
	// 不带 /v1 后缀：agentcore 的 joinPath 会自己补（openai → /v1/chat/completions，
	// gemini → /v1beta/models/...）；若这里写成 .../v1，gemini 会拼成 /v1/v1beta。
	gatewayBase := strings.TrimRight(strings.TrimSpace(cfg.Gateway.LocalURL), "/")
	if gatewayBase == "" {
		gatewayBase = "http://127.0.0.1:8890"
	}

	provs := []map[string]any{}
	for _, p := range cfg.Gateway.Providers {
		if !p.Enabled || p.BaseURL == "" {
			continue
		}
		proto := p.Protocol
		if proto == "" || proto == "both" {
			proto = "openai"
		}
		provs = append(provs, map[string]any{
			"id": p.ID, "name": p.Name, "protocol": proto, "baseUrl": gatewayBase,
			"models": p.Models, "authStyle": p.AuthStyle,
			// 统一回填网关令牌：CLI 只需要能过网关鉴权，不应该拿到上游真 Key
			"apiKey": token,
			// 上游地址仅作展示/排查，客户端不应直连它
			"upstream": p.BaseURL,
		})
	}
	writeJSON(w, 200, map[string]any{
		"providers": provs,
		// default 必须是「模型名」而不是提供方 ID——CLI 直接拿它当 model 用。
		// （gateway.default 是提供方 ID，两者语义不同，早期混用过，界面上会显示 "qhbig"。）
		"default":     defaultModelOf(cfg),
		"defaultProd": cfg.Gateway.Default,
		"token":       token,
		"baseUrl":     gatewayBase,
		"home":        agentcore.Home(),
		"note":        "内置 Fusion Agent 的模型来源（已排除 Google 登录；baseUrl 为面板网关，不是上游）",
	})
}

// handleAgentSlash 执行斜杠命令（面板里也有输入框，需要同样的命令能力）。
func (s *Server) handleAgentSlash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	var body struct {
		SessionID string `json:"sessionId"`
		Dir       string `json:"dir"`
		Model     string `json:"model"`
		Line      string `json:"line"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	c, err := s.ensureChat(body.SessionID, body.Dir, body.Model)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	handled, out, err := c.Agent.HandleSlash(body.Line)
	if err != nil {
		writeJSON(w, 200, map[string]any{"handled": handled, "error": err.Error(), "sessionId": c.Session.ID})
		return
	}
	if !handled {
		writeJSON(w, 200, map[string]any{"handled": false, "error": "未知命令", "sessionId": c.Session.ID})
		return
	}
	if out == "__EXIT__" {
		out = "（网页会话不支持 /exit，请直接关闭页面）"
	}
	writeJSON(w, 200, map[string]any{
		"handled": true, "output": out, "sessionId": c.Session.ID,
		"model": c.Session.Model, "mode": c.Runtime.Settings.Mode,
	})
}

// handleAgentApprove 处理权限确认回传。
func (s *Server) handleAgentApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	var body struct {
		SessionID string `json:"sessionId"`
		ID        string `json:"id"`
		Allow     bool   `json:"allow"`
		Remember  bool   `json:"remember"`
		// AllowAll: 本会话全部同意；AllowAllDanger: 连高危一起放行
		AllowAll       bool `json:"allowAll"`
		AllowAllDanger bool `json:"allowAllDanger"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	c, ok := s.chats.get(body.SessionID)
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "会话不存在或已结束"})
		return
	}
	ok = c.resolveApprovalFull(body.ID, body.Allow, body.Remember, body.AllowAll, body.AllowAllDanger)
	s.auditReq(r, "agent.approve", body.ID, map[string]any{
		"allow": body.Allow, "remember": body.Remember,
		"allowAll": body.AllowAll, "allowAllDanger": body.AllowAllDanger,
	}, map[bool]string{true: "ok", false: "miss"}[ok], 0)
	writeJSON(w, 200, map[string]any{"ok": ok, "permission": c.Runtime.PermissionState()})
}

// handleAgentPermissions 是「全部同意」的显式开关接口（v3.4.0）。
//
//	POST /api/agent/permissions {sessionId, allowAll, allowAllDanger}
//	GET  /api/agent/permissions?sessionId=  → 当前状态
//
// 为什么需要一个独立接口，而不是只靠确认卡片上的按钮：
//   - 用户可能想在开始干活之前就先打开（「这次别打断我」）；
//   - 确认卡片可能已经因为超时消失，但用户仍然想改成全放行；
//   - 前端顶栏要能显示 / 切换状态，需要读写同一个状态源。
func (s *Server) handleAgentPermissions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		id := r.URL.Query().Get("sessionId")
		c, err := s.ensureChat(id, r.URL.Query().Get("dir"), "")
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "sessionId": c.Session.ID, "permission": c.Runtime.PermissionState()})
	case http.MethodPost:
		var body struct {
			SessionID      string `json:"sessionId"`
			Dir            string `json:"dir"`
			AllowAll       bool   `json:"allowAll"`
			AllowAllDanger bool   `json:"allowAllDanger"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		c, err := s.ensureChat(body.SessionID, body.Dir, "")
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		c.Runtime.SetAllowAll(body.AllowAll, body.AllowAllDanger)
		st := c.Runtime.PermissionState()
		s.auditReq(r, "agent.permission.allowall", c.Session.ID, map[string]any{
			"allowAll": st.AllowAll, "allowAllDanger": st.AllowAllDanger,
		}, "ok", 0)
		writeJSON(w, 200, map[string]any{"ok": true, "sessionId": c.Session.ID, "permission": st})
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

// handleAgentState 返回当前状态（供前端渲染侧栏：清单、后台任务、MCP、skills）。
func (s *Server) handleAgentState(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("sessionId")
	c, err := s.ensureChat(id, r.URL.Query().Get("dir"), r.URL.Query().Get("model"))
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	cfg := s.store.Get()
	writeJSON(w, 200, map[string]any{
		"sessionId": c.Session.ID,
		"title":     c.Session.Title,
		"model":     c.Session.Model,
		"mode":      c.Runtime.Settings.Mode,
		"modes":     agentcore.ModeList(),
		// permission 让前端顶栏一进来就能显示「全部同意」的当前状态，
		// 否则用户刷新页面后不知道还开着没有。
		"permission": c.Runtime.PermissionState(),
		"workDir":    c.Session.WorkDir,
		"models":    c.Runtime.Settings.ModelList(),
		"providers": len(c.Runtime.Settings.Providers),
		"todos":     c.Runtime.Todos(),
		// steps 是「本轮执行步骤」（update_steps）。与 todos 分开返回：
		// 前者是界面顶部的 N/M 进度条，后者是底部清单面板。
		"steps": c.Runtime.StepProgress(),
		"tasks":     c.Runtime.Tasks(),
		"skills":    c.Runtime.SkillNames(),
		"skillRoots": agentcore.SkillRoots(c.Session.WorkDir, c.Runtime.Settings),
		"mcp":       c.Runtime.MCPStatus(),
		"turns":     c.Session.Turns,
		"messages":  c.Session.Len(),
		"tokens": map[string]int{
			"prompt": c.Session.PromptTokens, "completion": c.Session.CompletionTokens,
		},
		"checkpoints": c.Session.CheckpointList(),
		"busy":        c.isBusy(),
		"commands":    agentcore.SlashCommands(),
		// v4.0.0：顶部「思考流」开关与「压缩点」输入框都要能回显，
		// 否则用户刷新页面后看不出自己开过没有。
		"showThinking": c.Runtime.Settings.ShowThinking,
		"compactAt":    c.Runtime.Settings.CompactAt,
		"gateway": map[string]any{
			"default": cfg.Gateway.Default, "injectEnv": cfg.Gateway.InjectEnv,
		},
	})
}

func (c *agentChat) isBusy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.busy
}

// handleAgentTools 返回工具清单（面板「能力」页展示）。
func (s *Server) handleAgentTools(w http.ResponseWriter, r *http.Request) {
	c, err := s.ensureChat(r.URL.Query().Get("sessionId"), r.URL.Query().Get("dir"), "")
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	defs := c.Runtime.ToolDefs()
	items := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		items = append(items, map[string]any{
			"name": d.Name, "description": d.Description, "parameters": d.Parameters,
		})
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": len(items)})
}

// handleAgentSettings 读取/更新 Agent 行为设置。
func (s *Server) handleAgentSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		dir := r.URL.Query().Get("dir")
		settings := s.agentSettingsFromPanel(r.URL.Query().Get("model"), dir)
		// 安全：settings 里含 providers[].apiKey，必须脱敏后再回传。
		// 早期直接返回结构体，导致「在浏览器里能读到别人的 Key」——测试抓到了。
		writeJSON(w, 200, map[string]any{
			"settings":  redactSettings(settings),
			"modes":     agentcore.ModeList(),
			"home":      agentcore.Home(),
			"providers": providerSummaries(settings),
		})
	case http.MethodPost:
		var body struct {
			SessionID string   `json:"sessionId"`
			Mode      string   `json:"mode"`
			Model     string   `json:"model"`
			Effort    string   `json:"effort"`
			MaxTurns  int      `json:"maxTurns"`
			Sandbox   *bool    `json:"sandbox"`
			Allow     []string `json:"allow"`
			Deny      []string `json:"deny"`
			Compact   *bool    `json:"autoCompact"`
			Save      bool     `json:"save"`
			// v4.0.0：压缩阈值表达式（"800K" / "80%" / "700000"，空串=按比例）
			// 与思考流开关（对齐 agy 的 /thinking 与 AGY_CLI_AUTO_COMPACT_OVERRIDE）。
			CompactAt    *string `json:"compactAt"`
			ShowThinking *bool   `json:"showThinking"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		c, err := s.ensureChat(body.SessionID, "", body.Model)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		st := c.Runtime.Settings
		if body.Mode != "" {
			if m, ok := agentcore.ValidMode(body.Mode); ok {
				st.Mode = m
				c.Session.SetMode(m)
			} else {
				writeJSON(w, 400, map[string]any{"error": "未知模式：" + body.Mode})
				return
			}
		}
		if body.Model != "" {
			st.Model = body.Model
			c.Session.SetModel(body.Model)
		}
		if body.Effort != "" {
			st.Effort = body.Effort
		}
		if body.MaxTurns > 0 {
			st.MaxTurns = body.MaxTurns
		}
		if body.Sandbox != nil {
			st.Sandbox = *body.Sandbox
		}
		if body.Allow != nil {
			st.Allow = body.Allow
		}
		if body.Deny != nil {
			st.Deny = body.Deny
		}
		if body.Compact != nil {
			st.AutoCompact = *body.Compact
		}
		// 指针类型：区分「没传」与「显式清空」——传空串 compactAt 才是清除，
		// 否则每次保存其它设置都会把用户的阈值表达式冲掉。
		if body.CompactAt != nil {
			v := strings.TrimSpace(*body.CompactAt)
			if v == "" || strings.EqualFold(v, "off") {
				st.CompactAt = ""
			} else if _, ok := agentcore.ParseCompactAt(v); !ok {
				writeJSON(w, 400, map[string]any{"error": "compactAt 格式不对：可用 700000 / 800K / 0.5M / 80%"})
				return
			} else {
				st.CompactAt = v
			}
		}
		if body.ShowThinking != nil {
			st.ShowThinking = *body.ShowThinking
		}
		if body.Save {
			if err := agentcore.SaveUserSettings(st); err != nil {
				writeJSON(w, 500, map[string]any{"error": err.Error()})
				return
			}
		}
		s.auditReq(r, "agent.settings", c.Session.ID,
			map[string]any{"mode": st.Mode, "model": st.Model, "saved": body.Save}, "ok", 0)
		writeJSON(w, 200, map[string]any{
			"ok": true, "mode": st.Mode, "model": st.Model,
			"effort": st.Effort, "maxTurns": st.MaxTurns,
			"sandbox": st.Sandbox, "saved": body.Save,
		})
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

// redactSettings 返回「可用于回传给前端」的设置副本：任何密钥都替换为掩码。
//
// 必须深拷贝：直接改原对象会把内存里的 Key 抹掉，后续请求就再也调不通上游了。
func redactSettings(s *agentcore.Settings) *agentcore.Settings {
	if s == nil {
		return nil
	}
	cp := s.Clone()
	for i := range cp.Providers {
		if cp.Providers[i].APIKey != "" {
			cp.Providers[i].APIKey = "***"
		}
		if cp.Providers[i].Headers != nil {
			hdrs := map[string]string{}
			for k := range cp.Providers[i].Headers {
				if isSensitiveKey(k) {
					hdrs[k] = "***"
					continue
				}
				hdrs[k] = cp.Providers[i].Headers[k]
			}
			cp.Providers[i].Headers = hdrs
		}
	}
	for i := range cp.MCPServers {
		srv := cp.MCPServers[i]
		if srv.Env != nil {
			env := map[string]string{}
			for k, v := range srv.Env {
				if isSensitiveKey(k) {
					env[k] = "***"
					continue
				}
				env[k] = v
			}
			srv.Env = env
		}
		cp.MCPServers[i] = srv
	}
	return cp
}

func isSensitiveKey(k string) bool {
	u := strings.ToLower(k)
	for _, pat := range []string{"key", "token", "secret", "password", "authorization", "cookie", "credential"} {
		if strings.Contains(u, pat) {
			return true
		}
	}
	return false
}

// providerSummaries 给前端「只读」的提供方摘要（永不回传 Key）。
func providerSummaries(s *agentcore.Settings) []map[string]any {
	out := []map[string]any{}
	if s == nil {
		return out
	}
	for _, p := range s.Providers {
		out = append(out, map[string]any{
			"id": p.ID, "name": p.Name, "protocol": p.Protocol,
			"baseUrl": p.BaseURL, "models": p.Models,
			"hasKey": p.APIKey != "",
		})
	}
	return out
}

// 避免 config 未使用（设置装配里只用到 Gateway 字段的类型）
var _ = config.Provider{}
var _ = strconv.Itoa
