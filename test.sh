#!/usr/bin/env bash
# ====== FusionAgent one-click test (Linux/macOS) ======
set -u
ROOT="$(cd "$(dirname "$0")" && pwd)"
fail=0

# 第 0g 步：入库敏感内容门禁（真实密钥 / 口令哈希 / 内网地址 / 个人绝对路径）
# 这道门禁守的是「本该进库的文件里带了不该带的值」——.gitignore 挡不住这种情况。
echo "[0g/7] no secrets in tracked files"
cd "$ROOT" && node scripts/check-no-secrets.mjs --all || fail=1

# 第 0 步：静态校验一键入口本身（BOM / 括号 / echo 括号 / 套件存在性 / 两入口一致）
node scripts/check-test-entry.mjs || { echo "TEST ENTRY INVALID"; exit 1; }

# 第 0b 步：文档数字与实现一致（agents / tools / goal-audit 项数）
node scripts/doc-numbers.mjs --check || fail=1

# 第 0c 步：需求结构（小节顺序 / 编号缺号 / 矩阵覆盖）
# 守住 2026-11-22 那次「全局替换吞掉 127~137」的回归。
echo "[0c/7] requirement structure + matrix coverage"
node scripts/audit-requirements.mjs --check || fail=1

# 第 0d 步：核对脚本自检（六类注入缺陷必须都被抓到；只改临时副本）
echo "[0d/7] audit self-test"
node scripts/self-test-audit.mjs || fail=1

# 第 0e 步：提示词模板文档的事实核对（实战对照表必须与需求文档一致）
echo "[0e/7] prompt template doc facts"
node scripts/verify-prompt-doc.mjs || fail=1

# 第 0f 步：Vue 模板引用的函数必须在 <script setup> 里定义
# （构建不查这个；漏了只会在运行时静默少渲染一块）
echo "[0f/7] vue template refs"
cd "$ROOT" && node scripts/check-vue-template-refs.mjs || fail=1

# 该闸门的自检：改过切分逻辑（忽略注释与 <style>）后仍必须抓得到真错误
echo "[0i/7] vue template refs self-test"
cd "$ROOT" && node scripts/self-test-template-refs.mjs || fail=1

# 第 0g 步：文档卫生（小节编号唯一 / 无控制字符 / 换行不混用 / 无 BOM）
echo "[0g/7] doc hygiene"
cd "$ROOT" && node scripts/check-doc-hygiene.mjs --check || fail=1

# 第 0h 步：文档卫生检查器自检（四类注入缺陷必须都被抓到）
echo "[0h/7] doc hygiene self-test"
cd "$ROOT" && node scripts/self-test-hygiene.mjs || fail=1

echo "[1/7] go vet ./..."
cd "$ROOT" && go vet ./... || fail=1

echo "[2/7] go test ./... -count=1"
cd "$ROOT" && go test ./... -count=1 || fail=1

echo "[3/7] frontend unit tests (vitest)"
cd "$ROOT/web"
if [ ! -d node_modules ]; then
  npm install --no-audit --no-fund
fi
npm test || fail=1

echo "[4/7] frontend build"
npm run build || fail=1

echo "[5/7] E2E (Playwright, 需要 127.0.0.1:8890 已启动)"
if [ "${SKIP_E2E:-0}" = "1" ]; then
  echo "skipped (SKIP_E2E=1)"
else
  npx playwright install chromium >/dev/null 2>&1 || true
  node e2e/run-e2e.mjs || fail=1
  # 网关四协议结构（本地桩上游，不依赖外部服务）
  node e2e/gateway-stub.mjs || fail=1
  node e2e/api-full.mjs || fail=1
  node e2e/deep-interaction.mjs || fail=1
  node e2e/component-audit.mjs || fail=1
  node e2e/terminal-buttons.mjs || fail=1
  node e2e/file-preview.mjs || fail=1
  # 「Agent 生成的文件」：内置 Agent 写入即入账，左侧点开右侧预览
  node e2e/artifacts-suite.mjs || fail=1
  # 右侧预览：打开方式下拉 / 刷新 / 所在目录文件树 / 右键六项 / 浮窗
  node e2e/preview-v33.mjs || fail=1
  # 右侧「所在目录」树（v3.6.1）：未选文件时可见 / 点文件夹能浏览 / 滚动条 / 拖拽调高
  node e2e/preview-tree-v361.mjs || fail=1
  # 「全部同意」：会话级放行开关，不再逐个确认（高危仍需显式放行）
  node e2e/allowall-suite.mjs || fail=1
  node e2e/permissions.mjs || fail=1
  node e2e/tree-suite.mjs || fail=1
  # 完全树形目录（v3.6.0）：自建 4 层临时树，验证任意深度与文件同层
  node e2e/tree-v36.mjs || fail=1
  # 列布局与排序（v4.1.2）：量真实间距而不是看截图——scoped CSS 失效时
  # 单行截图看起来正常，量出来才会露馅（实测 gap 为负）。
  node e2e/tree-columns.mjs || fail=1
  # 预览字号（v4.1.4）：量正文与各级标题的 computed font-size，不看有没有 class
  node e2e/preview-fontsize.mjs || fail=1
  # 图标一致性（v4.1.5）：走遍所有视图，断言不残留彩色 emoji
  node e2e/icons-consistency.mjs || fail=1
  # 目录选择器 Miller 布局（v4.1.6）：结构 + 导航 + 只列目录
  node e2e/folder-picker-miller.mjs || fail=1
  # 终端里的路径可点（v4.1.3）：写一行真实路径进缓冲 → 点击 → 断言打开方式菜单
  node e2e/terminal-paths.mjs || fail=1
  node e2e/workspace-suite.mjs || fail=1
  node e2e/folder-picker-suite.mjs || fail=1
  node e2e/mkdir-api.mjs || fail=1
  # ---- v2.0 新增套件 ----
  node e2e/agent-config-api.mjs || fail=1
  node e2e/v2-api.mjs || fail=1
  node e2e/v2-ui.mjs || fail=1
  # 修复端到端：会临时改写某个 Agent 的配置再还原
  node e2e/repair-e2e.mjs || fail=1
  # 安全设置：TOTP/恢复码/用户管理/强制改密/设备
  node e2e/security-suite.mjs || fail=1
  node e2e/security-ui.mjs || fail=1
  node e2e/antigravity-suite.mjs || fail=1
  # 修复工具：repairAgentId 与 defaultAgentId 独立、UI 真实点击
  node e2e/repair-agent-suite.mjs || fail=1
  # 审计按日归档 + 会话轮次（问题+反馈）+ 掉线续接
  node e2e/session-audit-suite.mjs || fail=1
  node e2e/session-turns-live.mjs || fail=1
  # 登录必选：未登录 401 + 默认密码 Admin123 + 强制改密门禁
  node e2e/login-required.mjs || fail=1
  node e2e/login-ui.mjs || fail=1
  # 系统标题 goFusionAgent（title / 登录页 / 顶栏品牌 / 导出文案）
  node e2e/brand-title-suite.mjs || fail=1
  # v2.4 用户反馈：目录树上级 / 动态码二维码 / 不污染 Agent 配置
  node e2e/user-issues-suite.mjs || fail=1
  # 绑定三态：本目录直接绑定 vs 继承自上级（FR-2 / 验收 3）
  node e2e/bind-inherit-ui.mjs || fail=1
  # Antigravity 免 Google 登录（gemini CLI 走网关）
  node e2e/antigravity-noauth.mjs || fail=1
  # 内置 Agent 网页对话（会话 / 权限确认 / 工具执行 / 落盘）
  node e2e/agent-chat-live.mjs || fail=1
  # 对话页 UI（Playwright）：入口/欢迎页/斜杠补全/流式渲染/清单/导出
  node e2e/agent-chat-ui.mjs || fail=1
# 会话删除（单条 + 批量）+ 会话保持提示词注入
node e2e/session-delete-keepalive.mjs || fail=1
# 提示词规则 / 终端全屏 / 工具面板 / 技能导入
node e2e/v271-features.mjs || fail=1
# 终端预览 / 工作区目录 / 规则并入 Agent / 巡视频
node e2e/v28-features.mjs || fail=1
# 可访问性 / 韧性 / 防重入
node e2e/a11y-audit.mjs || fail=1
node e2e/resilience-live.mjs || fail=1
node e2e/dedupe-live.mjs || fail=1
# 需求核验 / 接口契约自检
node scripts/verify-features.mjs || fail=1
node scripts/contract-audit.mjs || fail=1
  # 目标逐条核对（R1~R13 + UI）
  node e2e/goal-audit.mjs || fail=1
  # v4.0.0：步骤清单 / steps 事件 / -r 续接
  node e2e/v4-steps.mjs || fail=1
  # 真实 CLI 穿透：本地桩上游，不依赖任何外部服务，约 1-2 分钟 → 默认执行
  if [ "${SKIP_CLI_STUB:-0}" = "1" ]; then
    echo "  skipped agent-live-stub (SKIP_CLI_STUB=1)"
  else
    node e2e/agent-live-stub.mjs || fail=1
  fi
  # 真实上游版：需要可用的线上提供方，默认跳过，用 RUN_AGENT_E2E=1 开启
  if [ "${RUN_AGENT_E2E:-0}" = "1" ]; then
    node e2e/agent-runtime.mjs || fail=1
  else
    echo "  skipped agent-runtime (RUN_AGENT_E2E=1 to enable)"
  fi
fi

if [ "$fail" -ne 0 ]; then
  echo
  echo "TEST FAILED."
  exit 1
fi
echo
echo "All tests passed: backend + frontend unit + E2E."