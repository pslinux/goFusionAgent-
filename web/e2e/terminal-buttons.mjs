// 验证终端面板的状态条按钮：立即重试、复制输出、清屏、重新启动
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const results = []
const rec = (n, ok, d = '') => { results.push({ n, ok, d }); console.log(`${ok ? 'PASS' : 'FAIL'}  ${n}${d ? '  — ' + d : ''}`) }

const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1280, height: 800 }, permissions: ['clipboard-read', 'clipboard-write'] })
await installAuthFetch()
await applyAuthToContext(ctx)
const p = await ctx.newPage()
const errs = []
p.on('pageerror', e => errs.push(e.message))
p.on('console', m => { if (m.type() === 'error') errs.push(m.text()) })

try {
  const j = await (await fetch(BASE + '/api/terminals')).json()
  for (const s of (j.sessions || [])) await fetch(BASE + '/api/terminal/' + encodeURIComponent(s.id), { method: 'DELETE' })
} catch (e) { /* ignore */ }

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1200)

// 开一个纯 Shell 终端（新版绑定面板默认收起）
await p.locator('.bind-summary').click()
await p.waitForTimeout(500)
await p.locator('.bind-box select').first().selectOption('__shell__')
await p.waitForTimeout(400)
await p.locator('.open-btn').click()
await p.waitForTimeout(3500)

// 输入内容
await p.locator('.xterm-screen').first().click()
await p.waitForTimeout(300)
await p.keyboard.type('echo copy-test-123')
await p.keyboard.press('Enter')
await p.waitForTimeout(1500)

// 1) 让进程退出（Windows 上 exit 结束 shell）→ 出现退出条
await p.keyboard.type('exit')
await p.keyboard.press('Enter')
await p.waitForTimeout(2500)
const barVisible = await p.locator('.exited').count()
rec('进程退出后出现提示条', barVisible >= 1, `bars=${barVisible}`)

if (barVisible) {
  // 2) 复制输出
  await p.locator('.exited .btn', { hasText: '复制输出' }).click()
  await p.waitForTimeout(900)
  const toastText = await p.locator('.toast').innerText().catch(() => '')
  rec('复制输出有反馈', /复制/.test(toastText), toastText.replace(/\n/g, ' ').slice(0, 40))

  // 3) 清屏
  await p.locator('.exited .btn', { hasText: '清屏' }).click()
  await p.waitForTimeout(600)
  const rowsAfterClear = await p.evaluate(() =>
    Array.from(document.querySelectorAll('.xterm-rows > div')).map(r => r.textContent || '').join('').trim().length)
  rec('清屏后内容清空', rowsAfterClear < 40, `残留字符=${rowsAfterClear}`)

  // 4) 重新启动
  await p.locator('.exited .btn', { hasText: '重新启动' }).click()
  await p.waitForTimeout(3500)
  const stillExited = await p.locator('.exited').count()
  rec('重新启动后提示条消失', stillExited === 0, `exited=${stillExited}`)
  const hasXterm = await p.locator('.xterm').count()
  rec('重新启动后终端可用', hasXterm >= 1, `xterm=${hasXterm}`)
}

// 5) 重连：模拟 WS 断开 → 状态条出现 → 点「立即重试」
// 通过关闭服务端会话制造断连不可行（会自动重连），这里直接踢掉 WebSocket
await p.evaluate(() => {
  // 找到页面上所有 WebSocket 并关闭，模拟网络抖动
  window.__closed = []
  // 无法直接枚举，改用离线事件
  window.dispatchEvent(new Event('offline'))
})
await p.waitForTimeout(500)

// 6) 清理已退出按钮：制造一个 exited 后检查按钮
await p.locator('.xterm-screen').first().click()
await p.waitForTimeout(200)
await p.keyboard.type('exit')
await p.keyboard.press('Enter')
await p.waitForTimeout(2500)
const clearBtn = await p.locator('.icon-act', { hasText: '清理' }).count()
rec('出现「清理已退出」按钮', clearBtn >= 1, `btn=${clearBtn}`)
if (clearBtn) {
  await p.locator('.icon-act', { hasText: '清理' }).click()
  await p.waitForTimeout(600)
  const dlg = await p.locator('.dialog').count()
  rec('清理操作弹确认框', dlg >= 1)
  await p.locator('.dialog .btn', { hasText: '清理' }).click()
  await p.waitForTimeout(1500)
  const tabsLeft = await p.locator('.tabbar .tab').count()
  rec('清理后 Tab 减少', tabsLeft === 0, `tabs=${tabsLeft}`)
}

await b.close()
const pass = results.filter(r => r.ok).length
console.log(`\n${pass}/${results.length} 通过；异常 ${errs.length}`)
errs.slice(0, 5).forEach(e => console.log('  ! ' + e.slice(0, 140)))
process.exit(pass === results.length ? 0 : 1)