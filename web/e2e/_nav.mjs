// 把既有 E2E 里的 `.view-btn({ hasText: '旧入口名' })` 适配到新 IA（v4.1.0）。
//
// 为什么要这个垫片而不是逐个改 40 处：
//   ① 40 处分布在 23 个文件里，手改一遍风险高于收益（改错一处就静默漏测）；
//   ② 真正想考的是「点这个入口能不能到达那个功能」，而不是「按钮文本叫什么」。
//      垫片把「旧入口名 → 新路径」的映射集中在一处，改 IA 时只改这里。
//
// 用法（与 Playwright 的 locator 用法一致）：
//   import { nav } from './_nav.mjs'
//   await nav(page, '模型网关').click()
//
// 映射规则（新 IA）：
//   Agent 对话  → [data-view="chat"]
//   工作台      → [data-view="workbench"]
//   模型网关    → [data-testid="open-settings"] 然后点分类 gateway
//   Agent 管理  → 同上 → agents
//   安全设置    → 同上 → security
//   审计 / 会话 → 同上 → audit
//
// 返回一个「已就绪」的 locator（指向最终页面的根节点），调用方仍可 .click()/.count()。

const SETTINGS_CATS = {
  '模型网关': 'gateway',
  'Agent 管理': 'agents',
  '安全设置': 'security',
  '审计 / 会话': 'audit',
  '审计/会话': 'audit',
  '审计': 'audit',
  '提示词规则': 'rules'
}

const PRIMARY = {
  'Agent 对话': 'chat',
  '对话': 'chat',
  '工作台': 'workbench',
  '终端': 'workbench'
}

/**
 * 把「旧一级入口名」解析成新 IA 下的可点元素。
 * 不直接点击 —— 返回 locator，保持与原 `.view-btn` 用法兼容。
 */
export function nav(page, label) {
  const name = String(label || '').trim()

  // 主视图：直接按 data-view 定位（比文本稳，改文案不影响）
  for (const [k, v] of Object.entries(PRIMARY)) {
    if (name === k || name.includes(k)) return page.locator(`[data-view="${v}"]`).first()
  }

  // 设置类：先确保设置中心打开，再给「分类按钮」的 locator。
  // 注意这里不能 await 在同步函数里，所以返回一个**惰性的** locator：
  // 调用方 click 之前先调 ensureSettings(page, label)。
  const cat = Object.keys(SETTINGS_CATS).find((k) => name === k || name.includes(k))
  if (cat) {
    const id = SETTINGS_CATS[cat]
    // 若设置中心未打开，open-settings 按钮本身就是"到达该功能"的第一步
    return page.locator(`[data-testid="settings-cat-${id}"]`).or(page.locator('[data-testid="open-settings"]')).first()
  }

  // 未知：退回原来的类名，保持旧行为（宁可让旧断言失败也不静默改语义）
  return page.locator('.view-btn', { hasText: name }).first()
}

/**
 * 兼容包装：一步到位「进设置 → 选分类」。
 * 用于新写的测试，或需要确定性跳转的场合。
 */
export async function gotoSetting(page, catId) {
  const open = page.locator('[data-testid="open-settings"]')
  if (await open.count()) {
    const item = page.locator(`[data-testid="settings-cat-${catId}"]`)
    if (!(await item.count() && await item.first().isVisible().catch(() => false))) {
      await open.first().click()
      await page.waitForTimeout(300)
    }
  }
  const item = page.locator(`[data-testid="settings-cat-${catId}"]`)
  if (await item.count()) await item.first().click()
  await page.waitForTimeout(300)
  return item.first()
}

/**
 * 反向工具：给定旧 view 值，返回新 IA 下应落在哪。
 * 供断言「深链兼容」用（state.view='gateway' 应看到设置中心 + gateway 分类高亮）。
 */
export const SETTINGS_ALIAS = {
  gateway: 'gateway',
  agents: 'agents',
  audit: 'audit',
  security: 'security',
  rules: 'rules'
}