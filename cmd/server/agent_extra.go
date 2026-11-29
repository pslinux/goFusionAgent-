package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fusionagent/internal/agentcore"
	"fusionagent/internal/api"
)

// 本文件实现对齐 agy 1.5.10 的子命令：
//
//	agents                列出可用 Agent
//	plugin list/install/uninstall/enable/disable/validate/import
//	mcp add/remove/list/enable/disable
//	changelog             查看变更记录
//
// 与 agy 的差异（有意为之）：
//   - plugin 只支持本地目录，不接远程市场（保持离线、无需账号）
//   - 不提供 acp / mic-serve / remote-control / update（依赖 Google 服务）

// runAgentsCommand 列出可用 Agent（读面板配置）。
func runAgentsCommand(args []string) {
	cfgPath := "config/config.json"
	if v := strings.TrimSpace(os.Getenv("FUSION_CONFIG")); v != "" {
		cfgPath = v
	}
	type agentRow struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Command string `json:"command"`
		Model   string `json:"model"`
		Builtin bool   `json:"builtin"`
	}
	var agents []agentRow
	if b, err := os.ReadFile(cfgPath); err == nil {
		var cfg struct {
			Agents []agentRow `json:"agents"`
		}
		if json.Unmarshal(b, &cfg) == nil {
			agents = cfg.Agents
		}
	}
	if hasFlag(args, "--json") {
		b, _ := json.MarshalIndent(agents, "", "  ")
		fmt.Println(string(b))
		return
	}
	if len(agents) == 0 {
		fmt.Println("（未读到 Agent 配置：确认 config/config.json 存在，或用 FUSION_CONFIG 指定）")
		fmt.Println("内置 Agent 始终可用：fusion（fusionagent agent）")
		return
	}
	fmt.Printf("%-16s %-30s %-20s %s\n", "ID", "名称", "模型", "命令")
	for _, a := range agents {
		cmd := a.Command
		if cmd == "__self__" {
			cmd = "(内置)"
		}
		mark := ""
		if a.Builtin {
			mark = "  *"
		}
		model := a.Model
		if model == "" {
			model = "（未绑定）"
		}
		fmt.Printf("%-16s %-30s %-20s %s%s\n", a.ID, oneLineText(a.Name, 28),
			model, cmd, mark)
	}
	fmt.Println("\n* = 内置。启动内置 Agent：fusionagent agent    指定：--agent fusion")
}

// runPluginCommand 处理 plugin 子命令。
func runPluginCommand(args []string) {
	if len(args) == 0 {
		fmt.Print(pluginUsage())
		return
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "list", "ls":
		listPlugins(hasFlag(rest, "--json"))
	case "install":
		if len(rest) == 0 {
			fmt.Fprintln(os.Stderr, "用法：fusionagent plugin install <本地目录>")
			os.Exit(2)
		}
		p, err := agentcore.InstallPlugin(rest[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "安装失败:", err)
			os.Exit(1)
		}
		fmt.Printf("已安装 %s %s → %s\n", p.Name, p.Version, p.Dir)
	case "uninstall", "remove", "rm":
		if len(rest) == 0 {
			fmt.Fprintln(os.Stderr, "用法：fusionagent plugin uninstall <name>")
			os.Exit(2)
		}
		if err := agentcore.UninstallPlugin(rest[0]); err != nil {
			fmt.Fprintln(os.Stderr, "卸载失败:", err)
			os.Exit(1)
		}
		fmt.Println("已卸载", rest[0])
	case "enable", "disable":
		if len(rest) == 0 {
			fmt.Fprintf(os.Stderr, "用法：fusionagent plugin %s <name>\n", sub)
			os.Exit(2)
		}
		on := sub == "enable"
		p, err := agentcore.SetPluginEnabled(rest[0], on)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if p.Enabled {
			fmt.Printf("已启用 %s\n", p.Name)
		} else {
			fmt.Printf("已禁用 %s\n", p.Name)
		}
	case "validate":
		dir := "."
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			dir = rest[0]
		}
		problems, err := agentcore.ValidatePlugin(dir, hasFlag(rest, "--strict"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "校验失败:", err)
			os.Exit(1)
		}
		if hasFlag(rest, "--json") {
			b, _ := json.MarshalIndent(map[string]any{"ok": len(problems) == 0, "problems": problems}, "", "  ")
			fmt.Println(string(b))
		} else if len(problems) == 0 {
			fmt.Println("✓ 清单与文件结构正常")
		} else {
			for _, p := range problems {
				fmt.Println("✗ " + p)
			}
		}
		if len(problems) > 0 {
			os.Exit(1)
		}
	case "import":
		source := "all"
		if len(rest) > 0 {
			source = rest[0]
		}
		imported, skipped, err := agentcore.ImportPlugins(source)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, n := range imported {
			fmt.Println("  导入 " + n)
		}
		for _, n := range skipped {
			fmt.Println("  跳过 " + n)
		}
		if len(imported) == 0 && len(skipped) == 0 {
			fmt.Printf("（没有找到可从 %s 导入的技能目录）\n", source)
		}
	case "help", "-h", "--help":
		fmt.Print(pluginUsage())
	default:
		fmt.Fprintf(os.Stderr, "未知子命令：plugin %s\n\n%s", sub, pluginUsage())
		os.Exit(2)
	}
}

func listPlugins(asJSON bool) {
	items, err := agentcore.ListPlugins()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if asJSON {
		b, _ := json.MarshalIndent(items, "", "  ")
		fmt.Println(string(b))
		return
	}
	if len(items) == 0 {
		fmt.Println("（没有安装插件）")
		fmt.Println("安装：fusionagent plugin install <本地目录>（目录内需有 plugin.json 与 skills/）")
		return
	}
	fmt.Printf("%-24s %-12s %-8s %s\n", "名称", "版本", "状态", "说明")
	for _, p := range items {
		state := "已禁用"
		if p.Enabled {
			state = "已启用"
		}
		if p.RegistryOnly {
			state = "目录缺失"
		}
		fmt.Printf("%-24s %-12s %-8s %s\n", oneLineText(p.Name, 22), oneLineText(p.Version, 10),
			state, oneLineText(p.Description, 40))
	}
}

// runMCPCommandV2 处理 mcp 子命令（add/remove/list/enable/disable）。
func runMCPCommandV2(args []string) {
	if len(args) == 0 || args[0] == "list" || args[0] == "ls" {
		listMCPServers(hasFlag(args, "--json"))
		return
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "add":
		runMCPAdd(rest)
	case "remove", "rm":
		if len(rest) == 0 {
			fmt.Fprintln(os.Stderr, "用法：fusionagent mcp remove <name>")
			os.Exit(2)
		}
		if err := agentcore.RemoveMCPServer(rest[0]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("已删除", rest[0])
	case "enable", "disable":
		if len(rest) == 0 {
			fmt.Fprintf(os.Stderr, "用法：fusionagent mcp %s <name>\n", sub)
			os.Exit(2)
		}
		on := sub == "enable"
		if err := agentcore.SetMCPEnabled(rest[0], on); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if on {
			fmt.Printf("已启用 %s\n", rest[0])
		} else {
			fmt.Printf("已禁用 %s\n", rest[0])
		}
	case "help", "-h", "--help":
		fmt.Print(mcpUsage())
	default:
		fmt.Fprintf(os.Stderr, "未知子命令：mcp %s\n\n%s", sub, mcpUsage())
		os.Exit(2)
	}
}

// runMCPAdd 解析 `mcp add [flags] <name> <commandOrUrl> [args...]`。
//
// 与 agy 一致：flag 必须写在 <name> 之前；`--` 之后一律当位置参数。
// 这条规则很关键——MCP 命令自身常带 -y / -i 之类参数，若不先切分，
// 会被我们的 flag 解析器吃掉，表现为「装进去了但参数丢了」。
func runMCPAdd(args []string) {
	opts := agentcore.MCPAddOptions{}
	var positional []string
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if !strings.HasPrefix(a, "-") {
			break
		}
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch a {
		case "--type", "-t":
			opts.Type = next()
		case "--env", "-e":
			opts.Env = append(opts.Env, next())
		case "--header", "-H":
			opts.Headers = append(opts.Headers, next())
		case "--force", "-f":
			opts.Force = true
		case "-h", "--help":
			fmt.Print(mcpUsage())
			return
		default:
			fmt.Fprintf(os.Stderr, "未知选项：%s\n\n%s", a, mcpUsage())
			os.Exit(2)
		}
	}
	positional = append(positional, args[i:]...)
	if len(positional) < 2 {
		fmt.Fprint(os.Stderr, mcpUsage())
		os.Exit(2)
	}
	opts.Name = positional[0]
	opts.Command = positional[1]
	if len(positional) > 2 {
		opts.Args = positional[2:]
	}
	msg, err := agentcore.AddMCPServer(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(msg)
}

func listMCPServers(asJSON bool) {
	servers, err := agentcore.ListMCPServers()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if asJSON {
		b, _ := json.MarshalIndent(servers, "", "  ")
		fmt.Println(string(b))
		return
	}
	if len(servers) == 0 {
		fmt.Println("（没有配置 MCP 服务）")
		fmt.Println("添加：fusionagent mcp add <name> <command> [args...]")
		fmt.Println("      fusionagent mcp add --type http <name> https://example.com/mcp")
		return
	}
	fmt.Printf("%-20s %-8s %-8s %s\n", "名称", "类型", "状态", "目标")
	for _, name := range agentcore.SortedMCPNames(servers) {
		s := servers[name]
		state := "启用"
		if s.Disabled {
			state = "禁用"
		}
		kind := s.Type
		if kind == "" {
			kind = "stdio"
		}
		target := s.Command
		if strings.EqualFold(kind, "http") {
			target = s.URL
		}
		if len(s.Args) > 0 {
			target += " " + strings.Join(s.Args, " ")
		}
		fmt.Printf("%-20s %-8s %-8s %s\n", name, kind, state, oneLineText(target, 44))
	}
}

// runChangelogCommand 展示变更记录（优先读仓库/安装目录里的文件）。
func runChangelogCommand() {
	candidates := []string{"CHANGELOG.md", filepath.Join("docs", "changelog.md")}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "CHANGELOG.md"))
	}
	for _, c := range candidates {
		if b, err := os.ReadFile(c); err == nil && len(b) > 0 {
			fmt.Printf("# 来源：%s\n\n", c)
			fmt.Println(string(b))
			return
		}
	}
	fmt.Printf("goFusionAgent v%s（%s）\n\n", api.Version, api.Commit)
	fmt.Println("尚未生成 CHANGELOG.md。版本演进见 docs/ 下的需求/部署/审计文档，")
	fmt.Println("以及仓库根目录的 版本改进-*.txt。")
}

func pluginUsage() string {
	return `用法：fusionagent plugin <子命令>

子命令：
  list [--json]              列出已安装插件
  install <本地目录>          安装（目录需含 plugin.json）
  uninstall <name>           卸载
  enable <name>              启用
  disable <name>             禁用
  validate [目录] [--strict] [--json]
                             校验清单与技能文件
  import [claude|gemini|all] 从其它 Agent 的技能目录导入

插件目录结构：
  plugin.json    { "name": "...", "version": "...", "description": "..." }
  skills/<名字>/SKILL.md

安装位置：~/.fusion/plugins/<name>/（启用状态记在 ~/.fusion/plugins.json）
`
}

func mcpUsage() string {
	return `用法：fusionagent mcp <子命令>

子命令：
  list [--json]                     列出 MCP 服务
  add [选项] <name> <command|url> [args...]
  remove <name>                     删除
  enable <name>                     启用
  disable <name>                    禁用

add 选项（必须写在 <name> 之前）：
  -t, --type stdio|http             服务类型（给 URL 时自动识别为 http）
  -e, --env KEY=value               环境变量（可重复）
  -H, --header "Key: Value"         HTTP 头（可重复，仅 http）
  -f, --force                       覆盖同名配置

示例：
  fusionagent mcp add fs npx -y @modelcontextprotocol/server-filesystem /work
  fusionagent mcp add --env GITHUB_TOKEN=xxx gh -- docker run -i ghcr.io/github/mcp
  fusionagent mcp add --header "Authorization: Bearer TOKEN" api https://example.com/mcp

配置写入 ~/.fusion/settings.json 的 mcpServers（覆盖前留 .bak）。
`
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}