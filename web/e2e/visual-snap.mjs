// 最终视觉快照：打开纯 Shell 终端并等待提示符，用于人工核对界面
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const SHOT = 'D:\\coding\\融合Agent\\scratch\\final-shots'

const b = await chromium.launch()
const p = await (await b.newContext({ viewport: { width: 1440, height: 900 } })).newPage()

// 清理会话
try {
  const j = await (await fetch(BASE + '/api/terminals')).json()
  for (const s of (j.sessions || [])) await fetch(BASE + '/api/terminal/' + encodeURIComponent(s.id), { method: 'DELETE' })
} catch (e) { /* ignore */ }

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1200)

// 选纯 Shell 并开终端
await p.locator('.bind-box select').first().selectOption('__shell__')
await p.waitForTimeout(400)
await p.locator('button', { hasText: '在此打开终端' }).click()
await p.waitForTimeout(3500)
await p.screenshot({ path: SHOT + '\\01-shell-prompt.png' })

// 输入一条命令
await p.locator('.xterm-screen').first().click()
await p.waitForTimeout(300)
await p.keyboard.type('dir')
await p.keyboard.press('Enter')
await p.waitForTimeout(2000)
await p.screenshot({ path: SHOT + '\\02-shell-dir.png' })

// 网关页
await gotoSetting(p, 'gateway')
await p.waitForTimeout(1500)
await p.screenshot({ path: SHOT + '\\03-gateway-overview.png' })
await p.locator('.tabs .tab', { hasText: '提供方' }).click()
await p.waitForTimeout(800)
await p.screenshot({ path: SHOT + '\\04-gateway-providers.png' })
await p.locator('.tabs .tab', { hasText: '诊断' }).click()
await p.waitForTimeout(600)
await p.locator('button', { hasText: '全部连通性自检' }).click()
await p.waitForTimeout(5000)
await p.screenshot({ path: SHOT + '\\05-gateway-diag.png' })

// Agent 页
await gotoSetting(p, 'agents')
await p.waitForTimeout(2500)
await p.screenshot({ path: SHOT + '\\06-agents.png' })

await b.close()
console.log('screenshots done')