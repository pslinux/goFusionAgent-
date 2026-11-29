package agentcore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 本文件实现 `fusionagent mcp add/remove/list/enable/disable` 的持久化逻辑。
//
// 改动落在用户级设置文件（~/.fusion/settings.json）而不是项目级：
// MCP 服务通常指向本机上的外部进程/URL，属于「这台机器有什么」，
// 而不是「这个仓库需要什么」。项目级 settings.json 仍然可以覆盖同名项，
// 合并顺序由 LoadSettings 保证（项目级在后 = 生效方）。

// MCPAddOptions 是 `mcp add` 的入参。
type MCPAddOptions struct {
	Name string
	// Command 与 URL 二选一
	Command string
	URL     string
	Args    []string
	Env     []string // KEY=value
	Headers []string // "Key: Value"
	Type    string   // stdio | http（空则按有无 URL 推断）
	// Force 覆盖同名已有配置
	Force bool
}

// SplitKV 把 "KEY=value" 拆开（保留 value 中的 = ）。
func SplitKV(s string) (key, val string, ok bool) {
	k, v, found := strings.Cut(s, "=")
	if !found || strings.TrimSpace(k) == "" {
		return "", "", false
	}
	return strings.TrimSpace(k), v, true
}

// SplitHeader 把 "Key: Value" 拆开。
func SplitHeader(s string) (key, val string, ok bool) {
	k, v, found := strings.Cut(s, ":")
	if !found || strings.TrimSpace(k) == "" {
		return "", "", false
	}
	return strings.TrimSpace(k), strings.TrimSpace(v), true
}

// LooksLikeURL 判断 agy 里「自动识别 http 服务」的那条规则。
func LooksLikeURL(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// AddMCPServer 新增或更新一个 MCP 服务，返回可读的结果说明。
//
// 校验放在写入之前：把「command 为空」这类配置写进去，会导致
// ensure() 跳过它而用户以为已经生效——比直接报错更难排查。
func AddMCPServer(opts MCPAddOptions) (string, error) {
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		return "", fmt.Errorf("用法：mcp add <name> <commandOrUrl> [args...]")
	}
	kind := strings.ToLower(strings.TrimSpace(opts.Type))
	if kind == "" {
		if opts.URL != "" || LooksLikeURL(opts.Command) {
			kind = "http"
		} else {
			kind = "stdio"
		}
	}
	srv := MCPServer{Type: kind}
	switch kind {
	case "http":
		url := strings.TrimSpace(opts.URL)
		if url == "" {
			url = strings.TrimSpace(opts.Command)
		}
		if !LooksLikeURL(url) {
			return "", fmt.Errorf("http 类型需要一个 http/https 地址，收到：%s", url)
		}
		srv.URL = url
		srv.Headers = map[string]string{}
		for _, h := range opts.Headers {
			k, v, ok := SplitHeader(h)
			if !ok {
				return "", fmt.Errorf("--header 需要 \"Key: Value\" 形式，收到：%s", h)
			}
			srv.Headers[k] = v
		}
	case "stdio":
		if strings.TrimSpace(opts.Command) == "" {
			return "", fmt.Errorf("stdio 类型需要一个可执行命令")
		}
		srv.Command = strings.TrimSpace(opts.Command)
		srv.Args = opts.Args
		if len(opts.Env) > 0 {
			srv.Env = map[string]string{}
			for _, e := range opts.Env {
				k, v, ok := SplitKV(e)
				if !ok {
					return "", fmt.Errorf("--env 需要 KEY=value 形式，收到：%s", e)
				}
				srv.Env[k] = v
			}
		}
	default:
		return "", fmt.Errorf("type 只能是 stdio 或 http，收到：%s", kind)
	}

	s, _, err := LoadSettingsWithPanel("", "")
	if err != nil {
		return "", err
	}
	if s.MCPServers == nil {
		s.MCPServers = map[string]MCPServer{}
	}
	action := "已添加"
	if _, exists := s.MCPServers[name]; exists {
		if !opts.Force {
			return "", fmt.Errorf("MCP 服务 %s 已存在（加 --force 覆盖）", name)
		}
		action = "已更新"
	}
	s.MCPServers[name] = srv
	if err := saveMCPServers(s.MCPServers); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s MCP 服务 %s（%s）", action, name, describeMCP(srv)), nil
}

// RemoveMCPServer 删除一个 MCP 服务。
func RemoveMCPServer(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("用法：mcp remove <name>")
	}
	s, _, err := LoadSettingsWithPanel("", "")
	if err != nil {
		return err
	}
	if _, ok := s.MCPServers[name]; !ok {
		return fmt.Errorf("没有名为 %s 的 MCP 服务", name)
	}
	delete(s.MCPServers, name)
	return saveMCPServers(s.MCPServers)
}

// SetMCPEnabled 开启/关闭（对齐 agy 的 mcp enable/disable）。
func SetMCPEnabled(name string, enabled bool) error {
	name = strings.TrimSpace(name)
	s, _, err := LoadSettingsWithPanel("", "")
	if err != nil {
		return err
	}
	srv, ok := s.MCPServers[name]
	if !ok {
		return fmt.Errorf("没有名为 %s 的 MCP 服务", name)
	}
	srv.Disabled = !enabled
	s.MCPServers[name] = srv
	return saveMCPServers(s.MCPServers)
}

// ListMCPServers 按名字排序返回配置。
func ListMCPServers() (map[string]MCPServer, error) {
	s, _, err := LoadSettingsWithPanel("", "")
	if err != nil {
		return nil, err
	}
	return s.MCPServers, nil
}

// SortedMCPNames 便于稳定输出。
func SortedMCPNames(m map[string]MCPServer) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// describeMCP 给出一行摘要（列表与提示消息共用）。
func describeMCP(s MCPServer) string {
	if strings.EqualFold(s.Type, "http") || (s.Command == "" && s.URL != "") {
		return "http " + s.URL
	}
	line := "stdio " + s.Command
	if len(s.Args) > 0 {
		line += " " + strings.Join(s.Args, " ")
	}
	return line
}

// saveMCPServers 只改用户设置里的 mcpServers，其余键原样保留。
//
// 不用 SaveUserSettings 整体覆盖：那会把用户手写的其它键（statusLine、
// hooks、自定义 providers）一起重写成 Go 结构体默认值，属于静默破坏。
func saveMCPServers(servers map[string]MCPServer) error {
	path := filepath.Join(Home(), "settings.json")
	raw := map[string]any{}
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		if err := json.Unmarshal(stripBOM(b), &raw); err != nil {
			return fmt.Errorf("现有 %s 不是合法 JSON，未做改动：%w", path, err)
		}
	}
	raw["mcpServers"] = servers
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	// 覆盖前留 .bak：用户手写的设置被改坏时还能找回
	if _, err := os.Stat(path); err == nil {
		_ = os.WriteFile(path+".bak", mustRead(path), 0o600)
	}
	return os.WriteFile(path, b, 0o600)
}

func mustRead(p string) []byte {
	b, _ := os.ReadFile(p)
	return b
}