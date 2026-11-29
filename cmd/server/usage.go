package main

// usage 返回命令行帮助。
func usage() string {
	return `goFusionAgent — 多 Agent 统一控制面板（内置 Fusion Agent 已吸收 Antigravity CLI 1.5.10 能力）

用法:
  fusionagent                          启动面板（默认）
  fusionagent -config <file> -web <dir> 指定配置与前端目录
  fusionagent --no-db                  禁用 SQLite
  fusionagent agent [选项]             内置 Agent（fusion），无需 Google 登录
  fusionagent agents                   列出可用 Agent
  fusionagent models                   列出可用模型（provider/model）
  fusionagent sessions                 历史会话列表 / 删除
  fusionagent skills                   列出可加载的 skills
  fusionagent plugin <子命令>          插件管理（list/install/uninstall/enable/disable/validate/import）
  fusionagent mcp <子命令>             MCP 管理（add/remove/list/enable/disable）
  fusionagent config [init]            查看生效设置 / 生成模板
  fusionagent changelog                查看变更记录
  fusionagent reset-password [选项]    重置账号密码（忘记密码时用）
  fusionagent version                  查看版本
  fusionagent help                     查看帮助

内置 Agent（对齐 agy 1.5.10，但去掉了 Google 登录）:
  fusionagent agent                     交互式 REPL
  fusionagent agent -p "问题"           一次性
  fusionagent agent -c                  续接最近会话
  fusionagent agent --conversation <id> 按会话续接
  --model <provider/model>   指定模型（任意 OpenAI/Anthropic/Gemini 兼容上游）
  --mode default|accept-edits|auto|plan|yolo
  --dir <path>               工作目录
  --add-dir <path>           额外允许目录（可重复）
  --settings <JSON|文件>     本次会话临时设置（不落盘）
  --effort low|medium|high|xhigh|max
  --max-turns <N>            单轮最多工具轮次
  --sandbox                  沙箱：禁止读 ~/.config、AppData\Roaming、.git-credentials
  --dangerously-skip-permissions  跳过全部确认
  --output-format text|json|stream-json
  --input-format text|stream-json
  --print-timeout 120s
  --agent <id>               本次会话使用的 Agent（内置只有 fusion）
  -i, --prompt-interactive   带首轮提问进入交互（首轮答完继续留在 REPL）
  --disable-slash-commands   一次性模式禁用斜杠命令与 @文件 展开
  --log-file <path>          事件日志（NDJSON 追加，与终端显示格式无关）
  --project <name>           会话所属项目名（本地作为会话标签）
  --new-project              强制新建会话（忽略 -c）
  -v, --verbose              显示工具与思考细节

REPL 内命令:
  /help /model /mode /dir /add-dir /session /sessions /compact /checkpoint
  /rewind /clear /todo /skills /mcp /tasks /kill /config /effort /max-turns
  /sandbox /allow /deny /status /export /repair /exit
  会话：/new /resume /fork /name /title
  用量：/usage /context /status
  查看：/diff /copy /hooks /settings /changelog /agents /home
  权限：/permissions allow|deny|rm|mode
  搜索：/search /codesearch /cs [-F] <查询> [f:<glob>]
  其它：/open <文件>、/plugin list|install|uninstall|enable|disable|validate
  @文件 引用文件内容；!命令 直接执行 shell；行尾 \ 续行

重置密码:
  fusionagent reset-password                            重置 admin 为 Admin123
  fusionagent reset-password -user admin -password Xxx  指定账号与新密码
  fusionagent reset-password -data D:\path\data         指定数据目录

示例:
  fusionagent agent -p "把 go.mod 里的 sqlite 依赖整理一下"
  fusionagent agent --model qhbig/deepseek-v4-flash --mode plan
  fusionagent config init && fusionagent models`
}
