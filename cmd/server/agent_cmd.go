package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"fusionagent/internal/agentcore"
	"fusionagent/internal/api"
)

// runAgentCommand 处理 `fusionagent agent ...`：内置 Fusion Agent。
//
// 能力对齐 Antigravity CLI 1.5.10（交互式 REPL、一次性 -p、续接 -c、
// --conversation、--mode、--add-dir、--sandbox、--output-format 等），
// 但不依赖任何 Google 账号：模型全部来自用户配置的提供方。
func runAgentCommand(args []string) {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, agentUsage())
	}
	var (
		cfg        agentcore.Config
		model      = fs.String("model", "", "模型（provider/model，或名称）")
		mode       = fs.String("mode", "", "执行模式：default|accept-edits|auto|plan|yolo")
		dir        = fs.String("dir", "", "工作目录（默认当前目录）")
		settings   = fs.String("settings", "", "本次会话的临时设置：JSON 文本或文件路径（不落盘）")
		prompt     = fs.String("p", "", "一次性模式：提问后退出（别名 --print）")
		promptLong = fs.String("print", "", "同 -p")
		promptAlis = fs.String("prompt", "", "同 -p")
		cont       = fs.Bool("c", false, "续接最近一次会话（别名 --continue）")
		contLong   = fs.Bool("continue", false, "同 -c")
		conversaID = fs.String("conversation", "", "按会话 ID 续接")
		resumeID   = fs.String("r", "", "按会话 ID 续接（别名 --resume，对齐 agy 1.5.16）")
		resumeLong = fs.String("resume", "", "同 -r")
		maxTurns   = fs.Int("max-turns", 0, "单轮最多工具调用轮次（默认 100）")
		effort     = fs.String("effort", "", "推理强度：low|medium|high|xhigh|max")
		allowExec  = fs.Bool("exec", true, "允许执行 shell 命令")
		verbose    = fs.Bool("verbose", false, "显示工具细节与思考过程")
		sandbox    = fs.Bool("sandbox", false, "开启沙箱（禁止读 ~/.config、AppData\\Roaming 等）")
		dangerous  = fs.Bool("dangerously-skip-permissions", false, "跳过全部确认（等同 yolo 模式）")
		outFormat  = fs.String("output-format", "text", "一次性模式输出：text|json|stream-json")
		inFormat   = fs.String("input-format", "text", "输入格式：text|stream-json（NDJSON，每行一条消息）")
		printTO    = fs.Duration("print-timeout", 0, "一次性模式超时（如 120s；0 表示等待完成）")
		jsonSchema = fs.String("json-schema", "", "（保留）结构化输出用的 JSON Schema")
		// ---- 以下对齐 agy 1.5.10 ----
		agentName  = fs.String("agent", "", "本次会话使用的 Agent（内置只有 fusion）")
		promptI    = fs.String("i", "", "带首轮提问进入交互（别名 --prompt-interactive）")
		promptILng = fs.String("prompt-interactive", "", "同 -i")
		noSlash    = fs.Bool("disable-slash-commands", false, "一次性模式禁用斜杠命令与 @文件 展开")
		logFile    = fs.String("log-file", "", "事件日志路径（NDJSON 追加）")
		project    = fs.String("project", "", "会话所属项目名（本地作为会话标签）")
		newProject = fs.Bool("new-project", false, "强制新建会话（忽略 -c）")
	)
	var addDirs multiFlag
	fs.Var(&addDirs, "add-dir", "额外允许访问的目录（可重复）")

	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, "参数错误:", err)
		os.Exit(2)
	}

	cfg.Model = *model
	cfg.Mode = *mode
	cfg.WorkDir = *dir
	cfg.Settings = *settings
	cfg.Continue = *cont || *contLong
	cfg.ConvID = *conversaID
	// -r / --resume 是 --conversation 的别名（agy 1.5.16）。三者同时给时以
	// 显式的 --conversation 为准，其次 -r，最后 --resume —— 只提示不静默丢弃。
	if cfg.ConvID == "" {
		cfg.ConvID = *resumeID
	}
	if cfg.ConvID == "" {
		cfg.ConvID = *resumeLong
	}
	cfg.MaxTurns = *maxTurns
	cfg.Effort = *effort
	cfg.AllowExec = *allowExec
	cfg.NoColor = !isTerminal(os.Stdout)
	cfg.Verbose = *verbose
	if *sandbox {
		v := true
		cfg.Sandbox = &v
	}
	cfg.Dangerously = *dangerous
	if *outFormat != "" {
		cfg.OutputFormat = *outFormat
	}
	cfg.InputFormat = *inFormat
	cfg.PrintTimeout = *printTO
	cfg.JSONSchema = *jsonSchema
	cfg.AddDirs = addDirs
	cfg.Agent = *agentName
	cfg.DisableSlash = *noSlash
	cfg.LogFile = *logFile
	cfg.Project = *project
	cfg.NewProject = *newProject
	// -i / --prompt-interactive：首轮提问后继续交互（与 -p 的区别就在于此）。
	// 注意不能「只要 Prompt 非空就置 true」——那会让每个 -p 都掉进 REPL 不退出。
	interactive := firstNonEmpty(*promptI, *promptILng)
	cfg.Prompt = firstNonEmpty(*prompt, *promptLong, *promptAlis, interactive)
	if cfg.Prompt == "" && fs.NArg() > 0 {
		cfg.Prompt = strings.Join(fs.Args(), " ")
	}
	cfg.PromptInteractive = interactive != ""

	// --agent：内置入口只有一个 Agent；明确拒绝未知值而不是静默忽略
	if a := strings.TrimSpace(cfg.Agent); a != "" && !strings.EqualFold(a, "fusion") {
		fmt.Fprintf(os.Stderr, "未知 Agent：%s（内置只有 fusion；用 `fusionagent agents` 查看全部）\n", a)
		os.Exit(2)
	}

	cli := &agentcore.CLI{Cfg: cfg, Out: os.Stdout, In: os.Stdin, Verbose: *verbose}
	if err := cli.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// runModelsCommand 列出可用模型（对齐 `agy models`）。
func runModelsCommand(args []string) {
	workDir, _ := os.Getwd()
	s, layers, err := agentcore.LoadSettingsWithPanel(workDir, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	model := ""
	if len(args) > 0 {
		model = args[0]
		s.Model = model
	}
	if model == "" {
		model = s.Model
	}
	fmt.Printf("当前模型：%s\n", model)
	if len(layers) > 0 {
		fmt.Printf("设置来源：%s\n", strings.Join(layers, " → "))
	}
	fmt.Println("提供方与模型：")
	for _, p := range s.Providers {
		fmt.Printf("   %-12s %-10s %s\n", p.ID, p.Protocol, p.BaseURL)
		for _, m := range p.Models {
			fmt.Printf("      - %s/%s\n", p.ID, m)
		}
	}
	if len(s.Providers) == 0 {
		fmt.Println("  （未配置任何提供方）")
		if s.PanelError != "" {
			fmt.Println("  面板网关拉取失败：" + s.PanelError)
			fmt.Println("  提示：在面板终端里运行会自动注入 FUSION_PANEL / FUSION_TOKEN；")
			fmt.Println("        手工运行时请设置 FUSION_TOKEN=<面板网关令牌>，或 fusionagent config init 后手填 providers。")
		} else {
			fmt.Println("  在面板「模型网关」里启用一个提供方，或 fusionagent config init 后手填 providers。")
		}
	}
}

// runSessionsCommand 列出/清理会话。
func runSessionsCommand(args []string) {
	store := agentcore.DefaultSessionStore()
	if len(args) > 0 && (args[0] == "delete" || args[0] == "rm") {
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：fusionagent sessions delete <id>")
			os.Exit(2)
		}
		if err := store.Delete(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, "删除失败:", err)
			os.Exit(1)
		}
		fmt.Println("已删除", args[1])
		return
	}
	items, err := store.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(items) == 0 {
		fmt.Println("（还没有历史会话）")
		return
	}
	fmt.Printf("%-18s %-32s %-18s %-6s %s\n", "ID", "标题", "模型", "消息", "更新时间")
	for _, it := range items {
		fmt.Printf("%-18s %-32s %-18s %-6d %s\n", it.ID, oneLineText(it.Title, 30), oneLineText(it.Model, 16), it.Messages, it.UpdatedAt)
	}
	fmt.Println("\n续接：fusionagent agent --conversation <ID>   或   fusionagent agent -c")
}

// runSkillsCommand 列出 skills。
func runSkillsCommand() {
	workDir, _ := os.Getwd()
	s, _, err := agentcore.LoadSettingsWithPanel(workDir, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	set := agentcore.LoadSkills(workDir, s)
	fmt.Println(set.Render())
	fmt.Println("新增：<workdir>/.fusion/skills/<名字>/SKILL.md")
}

// runConfigCommand 打印当前生效设置。
func runConfigCommand(args []string) {
	if len(args) > 0 && args[0] == "init" {
		p, created, err := agentcore.EnsureDefaultSettings()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if created {
			fmt.Println("已生成模板：", p)
		} else {
			fmt.Println("已存在，未覆盖：", p)
		}
		return
	}
	workDir, _ := os.Getwd()
	s, layers, err := agentcore.LoadSettingsWithPanel(workDir, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("工作目录：%s\n", workDir)
	if len(layers) == 0 {
		fmt.Println("设置来源：（全部为内置默认，可用 fusionagent config init 生成模板）")
	} else {
		fmt.Printf("设置来源：%s\n", strings.Join(layers, " → "))
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	fmt.Println(string(b))
}

// versionString 返回完整版本号，供 `--version` 使用。
func versionString() string {
	return fmt.Sprintf("%s (%s)", api.Version, api.Commit)
}

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func oneLineText(s string, n int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return (st.Mode() & os.ModeCharDevice) != 0
}

func agentUsage() string {
	return `用法：fusionagent agent [选项]

交互式（默认）：
  fusionagent agent                     进入 REPL
  fusionagent agent -c                  续接最近会话
  fusionagent agent --conversation <ID> 按 ID 续接

一次性：
  fusionagent agent -p "问题"            提问后退出
  fusionagent agent -p "问题" --output-format json

选项：
  --model <provider/model>        指定模型
  --mode default|accept-edits|auto|plan|yolo
  --dir <路径>                    工作目录
  --add-dir <路径>                额外允许目录（可重复）
  --settings <JSON|文件>          本次会话临时设置
  --effort low|medium|high|xhigh|max
  --max-turns <N>                 单轮最多工具轮次
  --sandbox                       开启沙箱
  --dangerously-skip-permissions  跳过全部确认
  --output-format text|json|stream-json
  --input-format text|stream-json
  --print-timeout 120s
  --agent <id>               本次会话使用的 Agent（内置只有 fusion）
  -i, --prompt-interactive   带首轮提问进入交互（首轮答完继续留在 REPL）
  --disable-slash-commands   一次性模式禁用斜杠命令与 @文件 展开
  --log-file <path>          事件日志（NDJSON 追加）
  --project <name>           会话所属项目名（本地作为会话标签）
  --new-project              强制新建会话（忽略 -c）
  -v, --verbose              显示工具与思考细节

其它子命令：
  fusionagent agents              列出可用 Agent
  fusionagent models              列出可用模型
  fusionagent sessions            列出历史会话
  fusionagent skills              列出 skills
  fusionagent plugin <子命令>     插件管理
  fusionagent mcp <子命令>        MCP 管理
  fusionagent config [init]       查看/生成设置文件
  fusionagent changelog           查看变更记录

REPL 内：
  /help /model /mode /dir /session /compact /checkpoint /rewind /todo
  /skills /mcp /tasks /config /effort /sandbox /allow /deny /status /export
  会话：/new /resume /fork /name /title
  用量：/usage /context
  查看：/diff /copy /hooks /settings /changelog /agents /home
  权限：/permissions allow|deny|rm|mode
  搜索：/search /codesearch /cs [-F] <查询> [f:<glob>]
  其它：/open <文件>、/plugin list|install|uninstall|enable|disable|validate
  @文件 引用文件内容；!命令 直接执行 shell；行尾 \ 续行
`
}

var _ = time.Second
