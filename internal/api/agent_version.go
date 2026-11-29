package api

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"fusionagent/internal/db"
)

// AgentVersionInfo 描述某个 Agent 的版本与升级方式。
type AgentVersionInfo struct {
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Command   string `json:"command"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	Raw       string `json:"raw"`     // 版本命令原始输出（截断）
	Manager   string `json:"manager"` // npm | mise | winget | brew | builtin | unknown
	// UpgradeCmd 是可用于升级的完整命令行（在 Windows 上以 shell 执行）
	UpgradeCmd string `json:"upgradeCmd"`
	// UpgradeHint 给用户看的人话说明
	UpgradeHint string `json:"upgradeHint"`
	// CanUpgrade 是否支持一键升级
	CanUpgrade bool `json:"canUpgrade"`
	// Latest 为探测到的最新版本（需要联网，可能为空）
	Latest string `json:"latest"`
	// CheckedAt 探测时间
	CheckedAt string `json:"checkedAt"`
	// Note 附加说明（如「该工具无自更新，建议用 npm」）
	Note string `json:"note"`
}

// versionProbe 保存每个 Agent 的版本命令与解析规则。
// 只打印版本、能快速退出的命令才放这里（避免启动 TUI）。
type versionProbe struct {
	Args []string
	// Parse 从输出里提取版本号；nil 时用通用正则
	Parse *regexp.Regexp
}

var versionProbes = map[string]versionProbe{
	"claude-code": {Args: []string{"--version"}},
	"codex":       {Args: []string{"--version"}},
	"gemini-cli":  {Args: []string{"--version"}},
	// antigravity-key 底层就是 gemini CLI（见 config.Default 注释）
	"antigravity-key": {Args: []string{"--version"}},
	"opencode":        {Args: []string{"--version"}},
	"pi":              {Args: []string{"--version"}},
	"kimi-code":       {Args: []string{"--version"}},
	"grok":            {Args: []string{"--version"}},
	"minimax-code":    {Args: []string{"--version"}},
	"openclaw":        {Args: []string{"--version"}},
	"hermes":          {Args: []string{"--version"}},
	"dsh":             {Args: []string{"--version"}},
}

// 通用版本号正则：支持 1.2.3 / v1.2.3 / 1.2.3-beta.4
var semverRe = regexp.MustCompile(`(?i)\bv?(\d+\.\d+(?:\.\d+)?(?:[-+][0-9a-zA-Z.\-]+)?)\b`)

// probeAgentVersion 探测某个 Agent 的安装状态与版本。
func (s *Server) probeAgentVersion(a agentRef) AgentVersionInfo {
	info := AgentVersionInfo{
		AgentID:   a.ID,
		AgentName: a.Name,
		Command:   a.Command,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if a.Command == "__self__" {
		info.Installed = true
		info.Version = Version
		info.Raw = "builtin"
		info.Manager = "builtin"
		info.CanUpgrade = false
		info.Note = "面板内置，随面板一起升级"
		return info
	}
	if a.Command == "" {
		info.Note = "未配置启动命令"
		return info
	}

	// 1) 命令是否存在
	path, err := exec.LookPath(a.Command)
	if err != nil {
		info.Note = "命令未找到（可能未安装）。可点「修复」按官方包管理器自动安装。"
		return info
	}
	info.Installed = true
	info.Manager = detectManager(path)

	// 2) 取版本
	probe, ok := versionProbes[a.ID]
	if !ok {
		probe = versionProbe{Args: []string{"--version"}}
	}
	out, err := runQuick(a.Command, probe.Args, 12*time.Second)
	info.Raw = trimForDisplay(out, 400)
	if err != nil && strings.TrimSpace(out) == "" {
		info.Note = "版本命令执行失败：" + err.Error()
	} else if m := semverRe.FindStringSubmatch(out); len(m) > 1 {
		info.Version = m[1]
	}

	// 3) 推断升级命令
	info.UpgradeCmd, info.UpgradeHint, info.CanUpgrade, info.Note = upgradePlan(a, info.Manager, path, info.Note)

	// 4) 兜底说明：不允许出现「不能升级且没有原因」的静默状态
	if !info.CanUpgrade && strings.TrimSpace(info.Note) == "" {
		if info.UpgradeHint != "" {
			info.Note = info.UpgradeHint
		} else {
			info.Note = "未识别到可用的升级方式（安装来源：" + info.Manager + "），请参考官方文档手动升级"
		}
	}
	return info
}

// agentRef 是 Agent 的最小视图（避免 probe 依赖 config 包类型细节）。
type agentRef struct {
	ID      string
	Name    string
	Command string
}

// detectManager 从可执行文件路径推断安装来源。
func detectManager(path string) string {
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	switch {
	case strings.Contains(p, "mise/installs") || strings.Contains(p, "/mise/"):
		return "mise"
	case strings.Contains(p, "npm") || strings.Contains(p, "node_modules"):
		return "npm"
	case strings.Contains(p, "winget"):
		return "winget"
	case strings.Contains(p, "scoop"):
		return "scoop"
	case strings.Contains(p, "chocolatey") || strings.Contains(p, "/choco/"):
		return "choco"
	case strings.Contains(p, "homebrew") || strings.Contains(p, "/cellar/"):
		return "brew"
	}
	return "unknown"
}

// knownNpmPackage 是各工具官方 npm 包名（用于包装器路径里推不出包名时，
// 以及把 mise 的扁平化目录名还原成正确包名）。
var knownNpmPackage = map[string]string{
	"claude-code":     "@anthropic-ai/claude-code",
	"codex":           "@openai/codex",
	"gemini-cli":      "@google/gemini-cli",
	"antigravity-key": "@google/gemini-cli", // 底层是 gemini CLI
	"opencode":        "opencode-ai",
	"kimi-code":       "@moonshot-ai/kimi-code",
	"pi":              "@earendil-works/pi-coding-agent",
	"openclaw":        "openclaw",
	"hermes":          "hermes-cli",
	"minimax-code":    "minimax-code",
}

// upgradePlan 依据包管理器给出升级命令。
// 全部走「官方推荐方式」，不做任何绕过校验的下载。
func upgradePlan(a agentRef, manager, path, note string) (cmd, hint string, can bool, newNote string) {
	newNote = note
	switch manager {
	case "mise":
		// mise 安装的工具：mise upgrade <tool>@latest
		tool := guessMiseTool(path)
		if tool != "" {
			// 关键：`mise upgrade` 只负责**安装**新版本并改写 mise.toml，但在
			// 本机实测中发现它不会把「当前生效版本」切过去（mise current 仍是旧版，
			// PATH 上的 shim 也仍指向旧版目录）。因此必须紧跟一条 `mise use`，
			// 否则用户点完「升级」看到版本号没变，会认为升级失败（真实踩过）。
			return "mise upgrade " + tool + "@latest && mise use -g " + tool + "@latest",
				"使用 mise 升级并切换到最新版 " + tool, true, newNote
		}
		return "", "该工具由 mise 管理，但无法识别工具名，请手动执行 mise upgrade", false, newNote
	case "npm":
		// 全局安装的包装器常位于 npm 根目录（如 AppData\Roaming\npm\gemini.ps1），
		// 路径里没有 node_modules，单靠路径推不出包名，因此回落到已知包名表。
		pkg := guessNpmPackage(path)
		if pkg == "" {
			pkg = knownNpmPackage[a.ID]
		}
		if pkg != "" {
			return "npm install -g " + pkg + "@latest", "全局升级 npm 包 " + pkg, true, newNote
		}
		return "", "该工具由 npm 安装，请执行 npm install -g <包名>@latest", false, newNote
	case "winget":
		return "", "该工具由 winget 安装，请执行 winget upgrade", false, newNote
	case "scoop":
		return "scoop update " + a.Command, "使用 scoop 升级", true, newNote
	case "brew":
		return "brew upgrade " + a.Command, "使用 Homebrew 升级", true, newNote
	}

	// 未知来源：各工具有自更新命令时优先用
	switch a.ID {
	case "claude-code":
		return "claude update", "Claude Code 自带更新命令", true, newNote
	case "pi":
		return "pi update", "Pi 自带更新命令", true, newNote
	case "opencode":
		return "opencode upgrade", "OpenCode 自带更新命令", true, newNote
	case "codex":
		return "npm install -g @openai/codex@latest", "Codex 官方通过 npm 分发", true, newNote
	case "gemini-cli", "antigravity-key":
		return "npm install -g @google/gemini-cli@latest", "Gemini CLI 官方通过 npm 分发", true, newNote
	case "kimi-code":
		return "npm install -g @moonshot-ai/kimi-code@latest", "Kimi Code 官方通过 npm 分发", true, newNote
	}
	return "", "未知安装来源，请参考该工具官方文档手动升级", false, newNote
}

// guessMiseTool 从 mise 安装路径推断工具名（…/mise/installs/<tool>/<ver>/…）。
// mise 把 npm 包目录名写成 `npm-<scope>-<pkg>`（scope 的 @ 去掉，`/` 换成 `-`），
// 例如 `npm-earendil-works-pi-coding-agent` 对应 `npm:@earendil-works/pi-coding-agent`。
// 由于从扁平化目录名无法可靠还原 scope，这里优先返回已知包名，
// 只有确实无法识别时才退回「按首段还原」的近似值。
func guessMiseTool(path string) string {
	p := strings.ReplaceAll(path, "\\", "/")
	const marker = "/mise/installs/"
	i := strings.Index(p, marker)
	if i < 0 {
		return ""
	}
	rest := p[i+len(marker):]
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	raw := parts[0]

	// mise 的 npm 工具：目录名形如 npm-<flattened-package>
	if strings.HasPrefix(raw, "npm-") {
		flat := strings.TrimPrefix(raw, "npm-")
		for id, pkg := range knownNpmPackage {
			_ = id
			// 把 @scope/pkg 扁平化成 scope-pkg 后比对
			want := strings.ReplaceAll(strings.TrimPrefix(pkg, "@"), "/", "-")
			if flat == want {
				return "npm:" + pkg
			}
		}
		// 无匹配时按首段还原（近似，可能在多段 scope 上不准）
		return "npm:" + strings.Replace(flat, "-", "/", 1)
	}
	// pipx- / cargo- 等前缀直接透传（mise 认这种写法）
	return raw
}

// guessNpmPackage 从 node_modules 路径推断包名。
func guessNpmPackage(path string) string {
	p := strings.ReplaceAll(path, "\\", "/")
	i := strings.LastIndex(p, "/node_modules/")
	if i < 0 {
		return ""
	}
	rest := p[i+len("/node_modules/"):]
	parts := strings.Split(rest, "/")
	if len(parts) == 0 {
		return ""
	}
	if strings.HasPrefix(parts[0], "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// runQuick 在限定时间内执行命令并返回合并输出。
// 使用 cmd /c 以便在 Windows 上执行 .cmd/.ps1 包装器。
func runQuick(command string, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		line := command
		for _, a := range args {
			line += " " + a
		}
		cmd = exec.CommandContext(ctx, "cmd", "/c", line)
	} else {
		cmd = exec.CommandContext(ctx, command, args...)
	}
	// 关键：给子进程干净的环境，避免它连到别家网关而卡住或报鉴权错误
	cmd.Env = append(baseEnv(), "NO_COLOR=1", "CI=1")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// baseEnv 返回移除 Agent 专属变量的环境（版本探测不受网关配置干扰）。
func baseEnv() []string {
	drop := []string{
		"OPENAI_BASE_URL", "OPENAI_API_BASE", "OPENAI_API_KEY",
		"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_MODEL",
		"GOOGLE_GEMINI_BASE_URL", "GOOGLE_GENAI_BASE_URL", "GEMINI_API_KEY", "GOOGLE_API_KEY",
		"DEEPSEEK_BASE_URL", "FUSION_GATEWAY", "FUSION_PANEL", "FUSION_TOKEN",
		"FUSION_AGENT_ID", "FUSION_AGENT_MODEL",
	}
	env := osEnviron()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		keep := true
		for _, d := range drop {
			if strings.HasPrefix(strings.ToUpper(kv), d+"=") {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, kv)
		}
	}
	return out
}

func trimForDisplay(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// handleAgentVersion 探测/记录版本。
//
//	GET  /api/agents/:id/version          只探测当前版本
//	POST /api/agents/:id/version/check    探测并写入数据库
func (s *Server) handleAgentVersion(w http.ResponseWriter, r *http.Request, id string) {
	a, ok := s.agents.Get(id)
	if !ok {
		writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
		return
	}
	ref := agentRef{ID: a.ID, Name: a.Name, Command: a.Command}
	info := s.probeAgentVersion(ref)

	if r.Method == http.MethodGet {
		// 合并数据库里上次的探测结果，便于前端展示「上次检查时间」
		if s.db != nil {
			if v, err := s.db.GetAgentVersion(id); err == nil {
				if info.Version == "" {
					info.Version = v.Version
				}
				if info.Latest == "" {
					info.Latest = v.Latest
				}
			}
		}
		writeJSON(w, 200, info)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db != nil {
		_ = s.db.SaveAgentVersion(db.AgentVersion{
			AgentID: id, Version: info.Version, Manager: info.Manager,
			CheckedAt: info.CheckedAt, Note: info.Note,
		})
	}
	s.auditReq(r, "agent.version.check", id, map[string]interface{}{
		"version": info.Version, "installed": info.Installed, "manager": info.Manager,
	}, "ok", 0)
	writeJSON(w, 200, info)
}

// handleAgentsVersions 批量探测所有 Agent 版本（前端「检查更新」）。
//
// 性能约束（实测）：13 个 CLI 串行 spawn 一次要 15~32 秒，而修复流程、界面刷新、
// E2E 都会调它，叠起来能让一次「修复」看上去卡死 4 分钟。因此这里做两件事：
//   - 并发探测（上限 agentVersionProbeLimit），把 13 次 spawn 压成 2 打
//   - 结果缓存 agentVersionCacheTTL，短时间内的重复请求直接复用
//
// 需要强制刷新时带 `?fresh=1`（界面上「检查更新」按钮走缓存，避免连点打爆本机）。
func (s *Server) handleAgentsVersions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	fresh := r.URL.Query().Get("fresh") == "1"
	out, cached := s.allAgentVersions(fresh)
	writeJSON(w, 200, map[string]interface{}{
		"items":     out,
		"checkedAt": time.Now().UTC().Format(time.RFC3339),
		"cached":    cached,
	})
}

const (
	// agentVersionCacheTTL 批量探测结果的复用时长。
	agentVersionCacheTTL = 15 * time.Second
	// agentVersionProbeLimit 同时运行的版本探测进程数上限。
	// 8 是本机实测的甜点：再多会被 Windows 的进程创建开销吃掉，
	// 再少则 13 个工具排不进两轮。
	agentVersionProbeLimit = 8
)

// agentVersionCache 是批量探测的短时缓存 + 单飞（同时只有一个刷新在跑）。
type agentVersionCache struct {
	mu      sync.Mutex
	at      time.Time
	items   []AgentVersionInfo
	loading chan struct{} // 非 nil = 有刷新在进行，关闭即完成
}

// allAgentVersions 返回全部 Agent 的版本信息，第二个返回值表示是否命中缓存。
func (s *Server) allAgentVersions(fresh bool) ([]AgentVersionInfo, bool) {
	c := &s.verCache
	for {
		c.mu.Lock()
		if !fresh && c.items != nil && time.Since(c.at) < agentVersionCacheTTL {
			items := c.items
			c.mu.Unlock()
			return items, true
		}
		if c.loading != nil {
			// 已有刷新在跑：等它，然后按「命中缓存」再取一次（fresh 也随之作废）
			ch := c.loading
			c.mu.Unlock()
			<-ch
			fresh = false
			continue
		}
		ch := make(chan struct{})
		c.loading = ch
		c.mu.Unlock()

		items := s.probeAgentsParallel()

		c.mu.Lock()
		c.at, c.items, c.loading = time.Now(), items, nil
		c.mu.Unlock()
		close(ch)
		return items, false
	}
}

// probeAgentsParallel 并发探测全部 Agent（顺序与配置里的顺序一致）。
func (s *Server) probeAgentsParallel() []AgentVersionInfo {
	cfg := s.store.Get()
	refs := make([]agentRef, 0, len(cfg.Agents))
	for _, a := range cfg.Agents {
		refs = append(refs, agentRef{ID: a.ID, Name: a.Name, Command: a.Command})
	}
	out := make([]AgentVersionInfo, len(refs))
	sem := make(chan struct{}, agentVersionProbeLimit)
	var wg sync.WaitGroup
	for i, ref := range refs {
		wg.Add(1)
		go func(i int, ref agentRef) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = s.probeOne(ref)
		}(i, ref)
	}
	wg.Wait()
	return out
}

// probeOne 是探测单个 Agent 的统一入口。
// 加这一层是为了让测试能替换成计数器（probeVersionFn 只在测试里设置），
// 否则「缓存有没有真的生效」只能靠计时断言，机器一忙就假红。
func (s *Server) probeOne(ref agentRef) AgentVersionInfo {
	if s.probeVersionFn != nil {
		return s.probeVersionFn(ref)
	}
	return s.probeAgentVersion(ref)
}

// formatUpgradeLog 把升级输出整理成可读文本。
func formatUpgradeLog(out string) string {
	out = strings.ReplaceAll(out, "\r\n", "\n")
	lines := strings.Split(out, "\n")
	if len(lines) > 400 {
		lines = append(lines[:200], append([]string{"…（已截断）…"}, lines[len(lines)-200:]...)...)
	}
	return strings.Join(lines, "\n")
}

var _ = fmt.Sprintf
