package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- Hooks ----------

// HookRunner 执行 hooks（与 agy 一致：PreToolUse / PostToolUse / SessionStart / SessionEnd）。
//
// 约定：
//   - 环境变量 FUSION_TOOL / FUSION_TOOL_ARGS / FUSION_EVENT / FUSION_WORKDIR 传入上下文
//   - stdout 会被附加到工具结果（PreToolUse 可返回 {"deny": true, "reason": "..."} 阻止调用）
//   - 非 0 退出码视为「拒绝」并中止本次工具调用（Pre）或仅记录（Post）
type HookRunner struct {
	rt *Runtime
}

// HookOutcome 是一次 hook 的结果。
type HookOutcome struct {
	Output string
	Deny   bool
	Reason string
}

// Run 执行某个事件下的全部匹配 hook。
func (h *HookRunner) Run(event, tool string, args map[string]any) HookOutcome {
	if h == nil || h.rt == nil || h.rt.Settings == nil {
		return HookOutcome{}
	}
	hooks := h.rt.Settings.Hooks[event]
	if len(hooks) == 0 {
		return HookOutcome{}
	}
	argsJSON, _ := json.Marshal(args)
	var out HookOutcome
	var sb strings.Builder
	for _, hk := range hooks {
		if hk.Match(tool) == false {
			continue
		}
		timeout := hk.Timeout
		if timeout <= 0 || timeout > 300 {
			timeout = 30
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
		cmd := shellCommandCtx(ctx, "", hk.Command)
		cmd.Dir = h.rt.WorkDir
		cmd.Env = append(baseEnv(),
			"FUSION_EVENT="+event,
			"FUSION_TOOL="+tool,
			"FUSION_TOOL_ARGS="+string(argsJSON),
			"FUSION_WORKDIR="+h.rt.WorkDir,
		)
		b, err := cmd.CombinedOutput()
		cancel()
		text := strings.TrimSpace(string(b))
		if text != "" {
			sb.WriteString(text + "\n")
		}
		if err != nil {
			out.Deny = true
			out.Reason = "hook 拒绝（" + event + "：" + hk.Command + "）：" + oneLine(text, 200)
			break
		}
		// 允许 hook 返回 JSON 控制
		var ctrl struct {
			Deny   bool   `json:"deny"`
			Reason string `json:"reason"`
		}
		if json.Unmarshal([]byte(text), &ctrl) == nil && ctrl.Deny {
			out.Deny = true
			out.Reason = ctrl.Reason
			break
		}
	}
	out.Output = strings.TrimSpace(sb.String())
	return out
}

// Match 判断 hook 是否匹配某工具。
func (h Hook) Match(tool string) bool {
	m := strings.TrimSpace(h.Matcher)
	if m == "" || m == "*" {
		return true
	}
	for _, part := range strings.Split(m, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == tool || strings.EqualFold(part, tool) {
			return true
		}
		if strings.HasSuffix(part, "*") && strings.HasPrefix(tool, strings.TrimSuffix(part, "*")) {
			return true
		}
	}
	return false
}

// ---------- MCP ----------

// MCPManager 启动并管理 MCP（stdio）服务，把它们的工具并入工具表。
type MCPManager struct {
	mu       sync.Mutex
	started  bool
	settings *Settings
	clients  map[string]*mcpClient
	tools    map[string]mcpTool
	failed   map[string]string
}

type mcpTool struct {
	Server string
	Name   string
	Desc   string
	Schema map[string]any
}

// NewMCPManager 构造（懒启动：第一次取工具表时才连接）。
func NewMCPManager(s *Settings) *MCPManager {
	return &MCPManager{settings: s, clients: map[string]*mcpClient{}, tools: map[string]mcpTool{}, failed: map[string]string{}}
}

// ToolDefs 返回全部 MCP 工具（命名 server__tool，避免与内置冲突）。
func (m *MCPManager) ToolDefs() []ToolDef {
	if m == nil {
		return nil
	}
	m.ensure()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ToolDef, 0, len(m.tools))
	names := make([]string, 0, len(m.tools))
	for k := range m.tools {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		t := m.tools[k]
		out = append(out, ToolDef{Name: k, Description: "[MCP:" + t.Server + "] " + t.Desc, Parameters: t.Schema})
	}
	return out
}

// Owns 判断某工具名是否属于 MCP，返回服务名。
func (m *MCPManager) Owns(tool string) (string, bool) {
	if m == nil {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tools[tool]
	return t.Server, ok
}

// Status 返回各 MCP 服务状态（面板/诊断用）。
func (m *MCPManager) Status() []map[string]any {
	m.ensure()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []map[string]any{}
	for name, c := range m.clients {
		st := "running"
		if !c.alive() {
			st = "stopped"
		}
		out = append(out, map[string]any{"name": name, "status": st, "tools": c.toolCount()})
	}
	for name, why := range m.failed {
		out = append(out, map[string]any{"name": name, "status": "failed", "error": why})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
	return out
}

func (m *MCPManager) ensure() {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	servers := m.settings.MCPServers
	m.mu.Unlock()

	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cfg := servers[name]
		if cfg.Disabled {
			continue
		}
		// 判断「有没有启动方式」要同时看 command 与 url：
		// http 类型只有 url、没有 command，早期只查 command 会把 http 服务
		// 全部跳过——配置写进去了、工具却永远不出现，属于最难查的一类假成功。
		hasTransport := strings.TrimSpace(cfg.Command) != "" || strings.TrimSpace(cfg.URL) != ""
		if !hasTransport {
			m.mu.Lock()
			m.failed[name] = "既没有 command 也没有 url"
			m.mu.Unlock()
			continue
		}
		c, err := startMCP(name, cfg)
		m.mu.Lock()
		if err != nil {
			m.failed[name] = err.Error()
		} else {
			m.clients[name] = c
			for _, t := range c.tools {
				m.tools[name+"__"+t.Name] = mcpTool{Server: name, Name: t.Name, Desc: t.Desc, Schema: t.Schema}
			}
		}
		m.mu.Unlock()
	}
}

// Call 调用 MCP 工具。
func (m *MCPManager) Call(ctx context.Context, server, tool string, args map[string]any) (string, error) {
	m.mu.Lock()
	c := m.clients[server]
	t, ok := m.tools[tool]
	m.mu.Unlock()
	if c == nil || !ok {
		return "", fmt.Errorf("MCP 服务未就绪：%s", server)
	}
	return c.call(ctx, t.Name, args)
}

// Close 关闭全部 MCP 服务。
func (m *MCPManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.clients {
		c.close()
	}
	m.clients = map[string]*mcpClient{}
	m.tools = map[string]mcpTool{}
}

// baseEnv 返回当前进程环境副本。
func baseEnv() []string {
	out := make([]string, 0, 64)
	for _, kv := range envAll() {
		out = append(out, kv)
	}
	return out
}

var _ = io.EOF
var _ = exec.Command
