// Agent → 线性图标名（与文件图标同一套 24×24 / 单色体系）。
//
// 为什么按 agentId 映射而不是读后端的 Icon 字段：
//   · 后端 Icon 是 emoji，会随 /api/agents 进到 <option>，而 option 里
//     只能放纯文本——想换图标就必须改后端 + 迁移用户已有配置；
//   · 图标属于表现层，换一套图标不该触碰数据。
// 后端 Icon 字段保留（用户自建 Agent 可能填了字符），但前端优先用本表，
// 表里没有的才退回通用图标，绝不把 emoji 渲染到界面。
//
// 参照 DeepSeek Harness：一个 Agent 一个「形状」，不靠颜色区分。
// 形状要能一眼分辨：圆形（自研）/ 三角（快）/ 方框（容器）/ 终端（CLI）。

const AGENT_ICON = {
  // 内置自研：用「终端里跑对话」的意象，与外部 CLI 区分开
  fusion: 'terminal',
  'claude-code': 'file-text',
  codex: 'file-code',
  'gemini-cli': 'dot',
  grok: 'play',
  opencode: 'columns',
  pi: 'minus',
  openclaw: 'link',
  hermes: 'warning',
  'minimax-code': 'sort',
  'kimi-code': 'eye',
  dsh: 'monitor',
  'antigravity-key': 'arrow-up-right'
}

/**
 * 取 Agent 的图标名。
 * @param {string} agentId
 * @returns {string} Icon.vue 认识的名字
 */
export function agentIconName(agentId) {
  if (!agentId) return 'terminal'
  const k = String(agentId).toLowerCase()
  if (AGENT_ICON[k]) return AGENT_ICON[k]
  // 自定义 Agent：统一用终端形状，不再按名字猜
  return 'terminal'
}

/** 该 Agent 是否有专属图标（用于「未知 Agent 用通用图标」的提示） */
export function hasAgentIcon(agentId) {
  return !!AGENT_ICON[String(agentId || '').toLowerCase()]
}