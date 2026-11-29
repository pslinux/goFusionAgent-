# 🧩 FusionAgent · 融合Agent

> `DOC-ID: DOC-006` · `VER-4.1.1` · `FP-45a298` · `2026-11-29`

**One panel for every AI coding agent.** A self-hosted control plane that unifies Claude Code, Codex, Gemini CLI, Grok Build, OpenCode, Pi, OpenClaw, Hermes, MiniMax Code, Kimi Code and DeepSeek Harness behind a single web UI — plus a built-in agent that needs no installation at all.

一个把主流 AI 编程代理统一到同一面板的自托管工具：左侧工作区目录树、多 Tab 真实终端、对话页、统一模型网关、审计与登录鉴权。内置 Fusion Agent 无需安装，可直接对接任意 OpenAI / Anthropic / Gemini 兼容上游。

- **Go 单文件后端**（纯 Go SQLite，无 CGO）+ **Vue 3 前端**，全部资源本地运行，默认只监听 `127.0.0.1:8890`
- **不依赖任何第三方账号**：模型统一走面板网关 + API Key
- **MIT License**

---

## ✨ 核心特性

### 统一面板
- 13 个外部 Agent 条目一键接管：版本探测、来源识别（mise / npm / winget / scoop / brew）、一键升级、一键修复、逐项诊断（`ok / degraded / broken`）。
- 每个工作区可绑定「Agent + 模型 + 权限档位」，打开终端即注入网关环境变量，CLI 无需自己配置 Key。
- 左侧工作区目录树（逐层展开、跨层搜索、已绑定 / 最近访问分组）、多 Tab 真实 PTY 终端、Tab 重命名与导出。

### 内置 Fusion Agent（无需安装）
- 两种用法：网页「Agent 对话」页，或命令行 `fusionagent agent`（REPL / `-p` / `-c`）。
- 5 种执行模式：`default`（每次改动确认）/ `accept-edits` / `auto` / `plan`（只读给方案）/ `yolo`；高危命令即使 `yolo` 也要确认。
- 22 类工具：文件读写与补丁、`glob` / `grep`、命令执行、后台任务、待办清单、实时步骤清单（`update_steps`）、skills、`web_fetch` / `web_search`、子代理 `task_agent`、多子代理分波编排 `run_workflow`。
- 会话：保存 / 列举 / 续接 / 重命名 / 分叉 / 检查点回退 / 上下文压缩（不切断工具链）/ 导出 Markdown 与 JSON。
- 扩展：skills、hooks（Pre/PostToolUse，可拒绝调用）、MCP 服务（stdio + http）、statusline。
- 安全：文件操作限制在工作目录（`--add-dir` 可扩充）；覆盖前自动 `.bak`；`allow` / `deny` 规则；按模式区分只读与写入。

### 统一模型网关
- 四协议入口：OpenAI chat `/v1/chat/completions`、OpenAI Responses `/v1/responses`、Anthropic `/v1/messages`、Gemini 原生 `/v1beta/models/{m}:generateContent`，并兼容 `/openai/v1/*`、`/anthropic/v1/*` 前缀。
- 任意自定义上游：单模型自动改写模型名、`provider/model` 前缀直选、`authStyle` 四档（auto / bearer / x-api-key / both）、多 Key 优先级路由。
- SSE 流式、429 尊重 `Retry-After`、请求体与超时上限。
- **环境变量强制接管**：从面板启动的 Agent 会覆盖 `OPENAI_*` / `ANTHROPIC_*` / `GEMINI_*`，避免误用系统里指向别家网关的配置。

### 会话保持 · 提示词规则
- 打开终端自动把长会话协议与 `STATE.md`（唯一状态源）写进项目，换模型 / 换终端 / 上下文将满时可续接。
- 可选的全局提示词规则（托管区块注入，互不覆盖用户正文）。

### 文件预览 · 巡检
- 右侧预览 md / txt / 代码 / csv / xlsx / docx / 图片；「所在目录」树、打开方式候选、另存为、可拖动浮窗。
- 「Agent 生成的文件」自动出现，外部 CLI 写入的文件可扫描发现。
- 默认 Agent 定时巡检（默认 10 分钟，确定性判定，不调模型）。

### 企业级
- SQLite 持久层：审计日志、终端会话历史、Agent 版本记录、账号与登录态。
- 登录 + 动态码：bcrypt 密码、HttpOnly 会话、RFC6238 TOTP、10 个一次性恢复码、失败限流。
- 安全头（CSP 等）、panic 恢复、令牌常量时间比较、API Key 不回传明文。
- `/api/ready` 就绪检查、`/api/version`、优雅关闭、SQLite WAL。

---

## 🚀 快速开始

### 0. 获取代码

```bash
git clone https://github.com/pslinux/goFusionAgent-.git
cd goFusionAgent-
```

### 1. 构建

```bash
# Windows
build.bat

# Linux / macOS
./build.sh
```

脚本会自动 `go mod download` → `npm install`（仅首次）→ `npm run build` → `go build`。

手动构建：

```bash
cd web && npm install && npm run build && cd ..
go build -o fusionagent ./cmd/server
```

> 依赖：Go 1.27+（见 `go.mod`）、Node.js 20+。Windows 需 10 1809+；Linux/macOS 需 `/dev/ptmx`。

### 2. 运行

```bash
./fusionagent                       # 默认 127.0.0.1:8890
# 或
./fusionagent -config config/config.json -web web/dist
```

首次启动会自动生成 `config/config.json`（若已有 `config/config.example.json`，可直接复制改名）。

打开 <http://127.0.0.1:8890>：

> [!IMPORTANT]
> 页面首先要求登录。默认账号 `admin` / 密码 `Admin123`，首次登录后强制修改密码。
> 忘记密码：`./fusionagent reset-password`（重置为 `Admin123` 并解绑动态码）。

### 3. 配置模型

进入「设置 → 模型网关 → 提供方」，填入你的 `baseUrl` 与 `apiKey`（任意 OpenAI / Anthropic / Gemini 兼容上游）。Key 只保存在本地 `config/config.json`，接口不回传明文。

### 4. 用内置 Agent（可选，无需任何外部 CLI）

```bash
./fusionagent agent                                  # 交互式 REPL
./fusionagent agent -p "解释 go.mod 里的依赖"          # 一次性
./fusionagent agent -c                               # 续接最近会话
./fusionagent agent --mode plan --model openai/gpt-4o
./fusionagent agent --output-format json -p "总结这个仓库"
./fusionagent agent --log-file logs/run.ndjson -p "..."
```

其它子命令：

```bash
./fusionagent agents        # 列出面板配置的 Agent（--json 可机读）
./fusionagent models        # 列出可用 provider/model
./fusionagent sessions      # 历史会话
./fusionagent skills        # 可加载的 skills
./fusionagent mcp list      # MCP 服务清单
./fusionagent plugin list   # 已安装插件（本地目录式，无需账号）
./fusionagent config init   # 生成 ~/.fusion/settings.json 模板
./fusionagent changelog
```

---

## 🖥 使用流程

1. 左侧选择目录 → 绑定区选 **Agent** 与 **模型** → 「绑定」。
2. 点「▶ 在此打开终端」；需要普通命令行时选「💻 纯 Shell」。
3. Tab：双击重命名、右键导出输出、`Ctrl+T` 新建、`Ctrl+W` 关闭。
4. 「Agent 对话」页：右上切换模式与模型；权限确认卡片可选「允许一次 / 本次会话都允许 / 拒绝」。
5. 「设置」：Agent 管理、模型网关、安全设置、审计与会话。

---

## 🔐 安全默认值

- 默认监听 `127.0.0.1:8890`，不对外暴露。
- 网关令牌 `fusion-local`（可改）；支持 `Bearer` / `x-api-key` / `x-goog-api-key` / `?token` / `?key`。
- API Key 只存本地 `config/config.json`，接口不回传明文。
- 终端 WebSocket 仅接受同源或本机 Origin。
- 登录默认开启；支持密码 + TOTP，首次安装创建管理员并只打印一次。
- 写外部 Agent 配置文件前一律备份 `.bak`，并做结构化合并而非整份覆盖。
- 发现安全问题请见 [SECURITY.md](SECURITY.md)。

---

## 📁 目录结构

```
fusionagent/
├── cmd/server/          # Go 入口（含 agent 子命令）
├── internal/            # config / store / agents / agentcore / gateway / terminal / api / db / filereader
├── web/
│   ├── src/             # Vue 3（views / components）
│   └── e2e/             # Playwright / Node 端到端测试
├── scripts/             # 发布、打包、静态门禁、核验脚本
├── docs/                # 需求 / 过程 / 部署 / 测试 / 审计（md/txt/html）
├── config/
│   └── config.example.json   # 配置模板（无 Key）
├── data/                # SQLite（运行时自动创建，已忽略）
├── exports/             # 终端导出（运行时自动创建，已忽略）
├── build.bat / build.sh
├── test.bat / test.sh
└── start.bat
```

---

## 🧪 测试

```bash
go test ./...             # Go 单元 / 集成
cd web && npm test        # Vitest 前端单测

test.bat                  # Windows 一键：vet + 单测 + 前端单测 + 构建 + E2E + API
./test.sh                 # Linux / macOS
SKIP_E2E=1 test.bat       # 跳过需要运行服务的 E2E
```

辅助脚本：

| 脚本 | 作用 |
| :--- | :--- |
| `scripts/verify-features.mjs` | 按需求点组织的无头功能核验（调真实 API） |
| `scripts/contract-audit.mjs` | 接口契约核验（集合字段永不为 `null`、错误必带可读文案） |
| `scripts/run-all-e2e.mjs` | 串行跑全部 E2E 并汇总失败项 |
| `scripts/check-doc-hygiene.mjs` | 文档卫生门禁（编号唯一 / 无控制字符 / 换行统一 / 无 BOM） |
| `scripts/audit-requirements.mjs` | 需求编号与测试矩阵一致性核验 |
| `scripts/release.ps1` / `release.sh` | 产出 windows-amd64 / linux-amd64 / linux-arm64 发布包 |

---

## 📚 文档

| 文档 | 说明 |
| :--- | :--- |
| [docs/需求.md](docs/需求.md) | 背景、网关四协议、功能需求、验收项 |
| [docs/过程.md](docs/过程.md) | 架构、迭代记录、实现细节 |
| [docs/部署.md](docs/部署.md) | 构建、发布、配置、数据库、运维 |
| [docs/测试.md](docs/测试.md) | 测试清单与实测结果 |
| [docs/审计.md](docs/审计.md) | 决策记录与安全结论 |
| [docs/需求测试对应矩阵.md](docs/需求测试对应矩阵.md) | 验收项 → 测试套件 → 断言逐条映射 |
| [docs/提示词-系统工程模板.md](docs/提示词-系统工程模板.md) | 怎么提问才能一次做对 |
| **[docs/敏感数据边界.md](docs/敏感数据边界.md)** | **哪些数据不入库、数据库脱敏、入库门禁** |

`docs/` 下同时提供 `.txt` 与 `.html` 版本，可直接双击阅读。

---

## 🔧 技术栈

- **后端**：Go、gorilla/websocket、go-pty、modernc.org/sqlite（纯 Go）、golang.org/x/crypto
- **前端**：Vue 3 + Vite + xterm.js；Vitest + jsdom；Playwright E2E
- **网关**：四协议入口、模型名映射、鉴权头策略、SSE 流式

---

## 🤝 贡献

见 [CONTRIBUTING.md](CONTRIBUTING.md)。提交前请至少跑通 `go test ./...` 与 `cd web && npm test`。

## 📄 License

[MIT](LICENSE)