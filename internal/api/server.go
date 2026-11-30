package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"fusionagent/internal/agentcore"
	"fusionagent/internal/agents"
	"fusionagent/internal/config"
	"fusionagent/internal/db"
	"fusionagent/internal/filereader"
	"fusionagent/internal/gateway"
	"fusionagent/internal/store"
	"fusionagent/internal/terminal"
)

// Server 组装所有 HTTP 处理器
type Server struct {
	store    *store.Store
	agents   *agents.Service
	gateway  *gateway.Gateway
	terms    *terminal.Manager
	db       *db.DB
	auth     *authService
	upgrader websocket.Upgrader
	// startedAt 进程启动时间，用于 /api/ready 与版本信息
	startedAt time.Time
	// chats 内置 Agent 的网页会话（Remote Control 形态）
	chats *agentChatHub
	// inspector 默认 Agent 的巡检（「监察史」）运行时状态
	inspector *inspectorState
	// version 由构建时注入（-ldflags）
	version string
	commit  string
	// rootsFn 覆盖「文件预览允许访问的根目录」；nil = 走默认策略。
	// 只在测试里设置：让越权断言不依赖运行机器的盘符/家目录布局。
	rootsFn fileRootsFn
	// artifacts 是「Agent 生成的文件」台账（内置 Agent 写文件时记录）。
	artifacts *artifactLedger
	// verCache 是「批量版本探测」的短时缓存（13 个 CLI 串行 spawn 要 15~32 秒）。
	verCache agentVersionCache
	// probeVersionFn 仅测试用：替换单次版本探测，便于断言缓存/并发而不依赖真实 CLI。
	probeVersionFn func(agentRef) AgentVersionInfo
}

func New(st *store.Store, ag *agents.Service, gw *gateway.Gateway, terms *terminal.Manager, database *db.DB) *Server {
	s := &Server{
		store:   st,
		agents:  ag,
		gateway: gw,
		terms:   terms,
		db:      database,
		auth:    newAuthService(st, database),
		upgrader: websocket.Upgrader{
			CheckOrigin:     originAllowed,
			ReadBufferSize:  32 * 1024,
			WriteBufferSize: 32 * 1024,
		},
		startedAt: time.Now(),
		version:   Version,
		commit:    Commit,
		chats:     newAgentChatHub(),
		artifacts: newArtifactLedger(),
	}
	// 审计按日归档：启动时先补跑一次（服务可能跨日停机），随后每天 00:05 自动执行。
	s.startAuditRotation()
	// 让 agentcore 知道面板版本：会话保持协议里会写「由哪个版本注入」，
	// 排查「升级后提示词还是旧的」时靠这一行定位。
	agentcore.SetPanelVersion(Version)
	// 巡检调度：默认 Agent 兼任「监察史」（默认 10 分钟一次，可在面板改）
	s.ApplyInspector()
	return s
}

// Version / Commit 由构建脚本注入（scripts/release.*）。
// 默认值跟 README 的版本号保持一致，避免 /api/version 与文档对不上。
//
// v2.7.0：会话保持提示词注入（打开终端即注入，默认开启、可关闭）+ 会话删除（单条/批量）。
// v2.7.1：顶部提示词规则（对所有对话生效）+ 终端全屏 + 工具面板 + 技能导入（VS Code / CodeBuddy）。
// v2.8.0：右侧终端预览（md/txt + 外部打开）、左侧工作区式目录、提示词规则并入 Agent 关联、
// 默认 Agent 巡检（「监察史」：默认 10 分钟、周期可配）。
// v2.9.0：需求核验与 10 轮迭代（别名补全、接口契约、可访问性、请求超时与防重入、
// 大目录截断、错误提示可行动、配置 .bak 与原子写、文档数字一致性）。
// v2.9.1：修复「右侧预览输出混乱」——根因是终端 TUI 用交替屏幕（CSI ?1049h）
// 与光标重绘，必须按会话真实 cols/rows 回放虚拟屏幕（硬换行 + 滚动 + CJK 双宽），
// 否则早期宽帧与后续窄帧叠加成乱码；前端改为默认 TXT + 不折行 + 适应宽度缩放。
// v3.0.0：**推翻右侧面板的语义**——它显示的是「左侧目录里选中的文件」（md/txt/代码/
// csv/xlsx/docx/图片），不是终端输出。移除 /api/terminal/{id}/preview|open；
// 新增 /api/file/{preview,raw,open,list} + internal/filereader（标准库解 OOXML）。
// 详情见 docs/过程.md §0.100、docs/审计.md D-267~D-276。
// v3.2.0：左侧新增「Agent 生成」分组——Agent 写文件即入台账（/api/artifacts），
// 点一下就在右侧预览（用户需求「左侧生成的文件；右侧可以选择左侧文件支持预览」）。
// v3.3.0：右侧预览增强——「打开方式」下拉（/api/file/open-with，只认白名单 id）、
// 刷新按钮、「所在目录」文件树（/api/file/tree）、右键六项（含 /api/file/reveal
// 与 /api/file/download「另存为」）、可拖动浮窗。能力对齐 DeepSeek Harness 目录树。
// v3.4.0：会话级「全部同意」——用户在确认卡片或顶栏一次点下，常规操作不再逐个询问
// （`/api/agent/permissions`；高危命令仍需再点一次「连高危也放行」，沿用 D-279 的边界）。
// v3.5.0：文档自洽性轮次——找回被误删的验收项、重排 §7 小节、矩阵补缺；
// 新增 scripts/audit-requirements.mjs（小节顺序 / 编号缺号 / 矩阵覆盖 / 悬空引用），
// 纳入一键测试第 0c 步；新增第六份文档 docs/提示词-系统工程模板.md。
// v3.6.0：左侧工作区目录改为**完全树形**——递归组件 TreeBranch 按层渲染，
// 目录与文件同层混合，任意深度可展开；展开状态由父级 ctx 持有（跨层共享）；
// 点箭头只展开不改当前目录，全部折叠保留根层；根 = 含当前目录的最深工作区。
// v3.6.1：右侧「所在目录」树真正可用——未选文件时也显示（原被写在 v-else 分支里，
// 所以「看着像没实现」）；点文件夹在正文区列出该目录内容；树高度可拖拽并记忆；
// 滚动条改为全局统一（原来只对 .scroll 生效，其余容器是系统默认浅灰条）；
// 新增 scripts/check-vue-template-refs.mjs 拦「模板调用未定义函数」。
var (
	Version = "4.1.1"
	Commit  = "unknown"
)

// originAllowed 仅允许同源或本机来源的 WebSocket，避免任意网页驱动本机终端
func originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // 非浏览器客户端（CLI / 测试）
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	switch strings.ToLower(u.Hostname()) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// DirItem 目录树节点输出
type DirItem struct {
	Name     string `json:"name"`
	IsDir    bool   `json:"isDir"`
	Path     string `json:"path"`
	Agent    string `json:"agent"`
	Model    string `json:"model"`
	AgentID  string `json:"agentId"`
	Provider string `json:"provider"`
	// 文件才有的字段（v3.6.0）。
	//
	// 为什么必须补：树里现在**文件与目录同层**，文件行要显示大小，
	// 选中文件后右侧还要「按扩展名记住打开方式」（键是 fusionagent.preview.app<ext>）。
	// 少了 ext，记忆键就退化成无扩展名的那一个 —— 表现为「换程序后回到同类文件又变回默认」。
	Size  int64  `json:"size,omitempty"`
	MTime string `json:"mtime,omitempty"`
	// CTime 是创建时间。与 mtime 分开给：Windows/macOS 上两者经常差很远
	// （复制来的文件创建时间新、内容很旧），文件管理器的「详细信息」里也是两列。
	// 某些平台没有真创建时间，此时等于 mtime（见 ctime_*.go）。
	CTime string `json:"ctime,omitempty"`
	Ext   string `json:"ext,omitempty"`
	Kind  string `json:"kind,omitempty"`
	// DirMTime 只用于目录：给「按修改时间排序」提供依据。
	// 为什么目录也带时间：文件管理器里目录确实有时间列，
	// 且「先按目录后按文件」的默认排序下，用户仍想按时间翻最近的改动。
	DirMTime string `json:"dirMtime,omitempty"`
}

// Routes 注册所有路由
func (s *Server) Routes(mux *http.ServeMux, webDist string) {
	mux.HandleFunc("/api/tree", s.handleTree)
	mux.HandleFunc("/api/fs/roots", s.handleRoots)
	mux.HandleFunc("/api/fs/mkdir", s.handleMkdir)
	// 选择器单层列举：只回目录 + 祖先链，与 /api/tree 的「树」语义分开
	mux.HandleFunc("/api/fs/browse", s.handleBrowse)
	// 默认 Agent 权限策略（v3.1.0）：一处设置，内置 Agent 与外部 CLI 同时生效
	mux.HandleFunc("/api/permissions", s.handlePermissions)
	// 文件预览：/api/file/{preview,raw,open,list}
	// 左侧点文件、右侧看内容（md / txt / 代码 / csv / xlsx / docx / 图片）
	mux.HandleFunc("/api/file/", s.handleFile)
	// Agent 生成的文件（v3.2.0）：内置 Agent 写文件即入台账，左侧分组 + 右侧预览
	mux.HandleFunc("/api/artifacts", s.handleArtifacts)
	mux.HandleFunc("/api/artifacts/", s.handleArtifacts)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/config/full", s.handleConfigFull)
	// 内置 Fusion Agent（网页端）：对话流、斜杠命令、权限确认、会话管理、设置
	mux.HandleFunc("/api/agent/", s.handleAgentChat)
	mux.HandleFunc("/api/agent", s.handleAgentChat)
	mux.HandleFunc("/api/agents", s.handleAgents)
	// 会话保持：读取协议 / 立即注入（开关在 config.keepAlive）
	mux.HandleFunc("/api/keepalive", s.handleKeepAlive)
	// 提示词规则：读取/立即注入（开关在 config.promptRules）
	mux.HandleFunc("/api/prompt-rules", s.handlePromptRules)
	// 技能：列出 / 导入（支持 VS Code、CodeBuddy 等来源）
	mux.HandleFunc("/api/skills", s.handleSkills)
	mux.HandleFunc("/api/skills/import", s.handleSkillImport)
	mux.HandleFunc("/api/skills/import-sources", s.handleSkillImport)
	// 巡检（监察史）：状态 / 立即巡检 / 周期设置
	mux.HandleFunc("/api/inspector", s.handleInspector)
	mux.HandleFunc("/api/inspector/", s.handleInspector)
	mux.HandleFunc("/api/agents/", s.handleAgentItem)
	mux.HandleFunc("/api/providers", s.handleProviders)
	mux.HandleFunc("/api/providers/test", s.handleProviderTest)
	mux.HandleFunc("/api/gateway/stats", s.handleGatewayStats)
	mux.HandleFunc("/api/terminal/", s.handleTerminal)
	mux.HandleFunc("/api/terminals", s.handleTerminals)
	mux.HandleFunc("/api/export/terminal", s.handleExportTerminal)
	mux.HandleFunc("/api/audit", s.handleAudit)
	mux.HandleFunc("/api/audit/actions", s.handleAuditActions)
	mux.HandleFunc("/api/audit/purge", s.handleAuditPurge)
	mux.HandleFunc("/api/audit/days", s.handleAuditDays)
	mux.HandleFunc("/api/audit/rotate", s.handleAuditRotate)
	mux.HandleFunc("/api/sessions", s.handleSessions)
	mux.HandleFunc("/api/sessions/", s.handleSessionItem)
	mux.HandleFunc("/api/db/stats", s.handleDBStats)
	mux.HandleFunc("/api/version", s.handleVersion)
	mux.HandleFunc("/api/ready", s.handleReady)
	mux.HandleFunc("/api/auth/login", s.handleLogin)
	mux.HandleFunc("/api/auth/logout", s.handleLogout)
	mux.HandleFunc("/api/auth/me", s.handleMe)
	mux.HandleFunc("/api/auth/totp/setup", s.handleTOTPSetup)
	mux.HandleFunc("/api/auth/totp/verify", s.handleTOTPVerify)
	mux.HandleFunc("/api/auth/totp/disable", s.handleTOTPDisable)
	mux.HandleFunc("/api/auth/password", s.handlePasswordChangeSelf)
	mux.HandleFunc("/api/auth/forgot", s.handleForgotPassword)
	mux.HandleFunc("/api/auth/recovery/regenerate", s.handleRegenerateRecovery)
	mux.HandleFunc("/api/auth/sessions", s.handleMySessions)
	mux.HandleFunc("/api/auth/sessions/revoke", s.handleRevokeSession)
	mux.HandleFunc("/api/users", s.handleUsers)
	mux.HandleFunc("/api/users/", s.handleUsers)
	mux.HandleFunc("/api/auth/settings", s.handleAuthSettings)
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]interface{}{"ok": true, "name": "fusionagent"})
	})
	mux.HandleFunc("/v1/", s.gateway.HandleProxy)
	// 部分 Agent 会把 BaseURL 拼成 /anthropic/v1/... 或 /openai/v1/...，
	// 这里兜底识别，避免 404；网关内部按后的 /v1/* 处理。
	mux.HandleFunc("/anthropic/", stripPrefixProxy(s.gateway, "/anthropic"))
	mux.HandleFunc("/openai/", stripPrefixProxy(s.gateway, "/openai"))
	// Gemini 原生协议（Gemini CLI 只走 /v1beta/models/{model}:generateContent）
	mux.HandleFunc("/v1beta/", s.gateway.HandleGemini)

	if webDist != "" {
		mux.Handle("/", http.FileServer(http.Dir(webDist)))
	}
}

// stripPrefixProxy 去掉 Agent 自行拼接的前缀后交给网关处理，
// 使 /anthropic/v1/messages、/openai/v1/chat/completions 这类地址也能用。
func stripPrefixProxy(gw *gateway.Gateway, prefix string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if rest == "" || !strings.HasPrefix(rest, "/") {
			rest = "/" + rest
		}
		clone := r.Clone(r.Context())
		clone.URL.Path = rest
		gw.HandleProxy(w, clone)
	}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// handleTree 返回指定目录的子项列表
// maxTreeItems 是单次目录列表返回条数上限。
//
// 为什么必须有：实测一个含 10516 项的目录（如 %TEMP%）返回 2.4MB JSON，
// 后端只要 53ms，但浏览器要解析 2.4MB 并渲染 1 万行 DOM——界面会卡死数秒，
// 用户以为面板挂了。
//
// 1200 是「肉眼可翻完」与「不卡」的折中：正常项目目录远小于它。
const maxTreeItems = 1200

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir, _ = os.Getwd()
	}
	dir = filepath.Clean(dir)
	all := r.URL.Query().Get("all") == "1"
	// q：按名字过滤（大目录里先缩小范围，比滚 1 万行更实用）
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	entries, err := os.ReadDir(dir)
	if err != nil {
		// 把 Go 的系统错误翻译成用户能行动的中文：
		// 原文 "open D:\x: The system cannot find the file specified." 既不中文
		// 也不告诉用户下一步做什么（选别的目录？新建？）。
		msg := "无法读取目录：" + dir
		switch {
		case os.IsNotExist(err):
			msg = "目录不存在：" + dir + "（可能已被删除或重命名；请在左侧重新选择）"
		case os.IsPermission(err):
			msg = "没有权限访问：" + dir + "（换一个目录，或以更高权限运行面板）"
		default:
			// 保留原始原因，但放在可读句子后面（不要只丢一句英文）
			msg = "无法读取目录：" + dir + "（" + err.Error() + "）"
		}
		writeJSON(w, 400, map[string]interface{}{"error": msg, "current": dir})
		return
	}
	cfg := s.store.Get()
	// 先全部收集并排序，再截断。
	//
	// 顺序很重要（测试抓到过）：如果在收集阶段就「超过 1200 就跳过」，
	// 那么名字靠后、但应该排在最前的子目录会先被丢掉——
	// 用户看到的是「这个目录里没有子目录」，而实际上有。
	allItems := make([]DirItem, 0, len(entries))
	total := 0
	for _, e := range entries {
		name := e.Name()
		if !all && strings.HasPrefix(name, ".") {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		total++
		it := DirItem{Name: name, IsDir: e.IsDir(), Path: filepath.Join(dir, name)}
		if e.IsDir() {
			if n, ok := matchTree(cfg.Tree, it.Path); ok && filepath.Clean(n.Path) == it.Path {
				it.AgentID = n.AgentID
				it.Agent = n.Agent
				it.Model = n.Model
				it.Provider = n.Provider
			}
			// 目录也带修改时间：文件管理器的「修改时间」列对目录同样适用，
			// 且「按时间排序」在不展开子项时也要有依据。
			// 目录不取大小（递归统计会在深树上卡住接口），前端对目录显示 "—"。
			if info, err := e.Info(); err == nil {
				it.DirMTime = info.ModTime().Format(time.RFC3339)
				it.CTime = createdTime(info).Format(time.RFC3339)
			}
		} else {
			// 文件补齐大小 / 时间 / 扩展名 / 类别：
			// 树里要显示大小，右侧要按扩展名记住打开方式（缺 ext 就记错键）。
			if info, err := e.Info(); err == nil {
				it.Size = info.Size()
				it.MTime = info.ModTime().Format(time.RFC3339)
				it.CTime = createdTime(info).Format(time.RFC3339)
			}
			it.Ext = strings.ToLower(filepath.Ext(name))
			it.Kind = filereader.KindFor(name)
		}
		allItems = append(allItems, it)
	}
	sort.Slice(allItems, func(i, j int) bool {
		if allItems[i].IsDir != allItems[j].IsDir {
			return allItems[i].IsDir
		}
		return strings.ToLower(allItems[i].Name) < strings.ToLower(allItems[j].Name)
	})
	truncated := false
	items := allItems
	if len(items) > maxTreeItems {
		items = items[:maxTreeItems]
		truncated = true
	}

	bind, hasBind := matchTree(cfg.Tree, dir)
	ctx := map[string]interface{}{
		"current": dir,
		"parent":  parentDir(dir),
		"items":   items,
		"bound":   hasBind,
		// total / truncated 让前端能明确告知「还有 N 项未显示」，
		// 而不是让用户以为目录里只有这些。
		"total":     total,
		"truncated": truncated,
		"limit":     maxTreeItems,
	}
	if hasBind {
		ctx["agent"] = map[string]string{
			"agentId":  bind.AgentID,
			"agent":    bind.Agent,
			"model":    bind.Model,
			"provider": bind.Provider,
		}
	} else {
		def := defaultAgent(cfg)
		ctx["agent"] = map[string]string{
			"agentId": def.ID,
			"agent":   def.Name,
			"model":   def.Model,
		}
	}
	writeJSON(w, 200, ctx)
}

// parentDir 处理根目录（如 Windows 的 C:\）避免反复回到自身
func parentDir(dir string) string {
	p := filepath.Dir(dir)
	if p == dir {
		return dir
	}
	return p
}

// handleRoots 返回可快速跳转的根目录（Windows 盘符 / Unix 根与家目录）
func (s *Server) handleRoots(w http.ResponseWriter, r *http.Request) {
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	roots := []map[string]string{}
	if home != "" {
		roots = append(roots, map[string]string{"name": "主目录", "path": home})
	}
	roots = append(roots, map[string]string{"name": "工作目录", "path": cwd})
	if os.PathSeparator == '\\' {
		for c := 'A'; c <= 'Z'; c++ {
			p := string(c) + ":\\"
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				roots = append(roots, map[string]string{"name": string(c) + ":", "path": p})
			}
		}
	} else {
		roots = append(roots, map[string]string{"name": "/", "path": "/"})
	}
	writeJSON(w, 200, map[string]interface{}{"roots": roots})
}

// handleConfig 读取/保存顶层配置（含目录树绑定）
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, publicConfig(s.store.Get()))
	case http.MethodPost, http.MethodPut:
		cfg := s.store.Get()
		var body struct {
			Tree []config.TreeNode `json:"tree"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
			return
		}
		for i := range body.Tree {
			body.Tree[i].Path = filepath.Clean(body.Tree[i].Path)
		}
		cfg.Tree = body.Tree
		if err := s.store.Save(); err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		writeJSON(w, 200, cfg)
	default:
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
	}
}
