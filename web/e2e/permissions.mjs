// 默认 Agent 权限的 E2E（v3.1.0）。
//
// 这一套盯的是用户的原话：「设置默认的 Agent 权限可以设置完全允许模式；
// 避免反复的需要确认」。因此断言分三层：
//   1. 界面上找得到、改得动（入口在安全设置页，不是一个只有 API 的功能）
//   2. 改完落盘且回显一致（刷新后仍是这个值）
//   3. **真的写进了启动命令**（对 claude 这类 CLI，参数错了它直接起不来）
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext, BASE } from './_auth.mjs'

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const browser = await chromium.launch()
let original = null
try {
  // 先记下原始策略，结束时还原（不污染用户配置）
  original = await (await fetch(BASE + '/api/permissions', { headers: await authHeaders() })).json()

  // 建立确定基线：否则「上一步测试留下的 allowDestructive=true」会让
  // 后面的断言全部反过来（这正是本次开发中真实发生过的事——
  // 手工调 API 把开关打开后，切到 full 就已经是静默状态）。
  // 测试不能依赖外部残留状态。
  await fetch(BASE + '/api/permissions', {
    method: 'POST',
    headers: { ...(await authHeaders()), 'Content-Type': 'application/json' },
    body: JSON.stringify({ mode: 'default', allowDestructive: false, syncToExternal: true })
  })

  const ctx = await browser.newContext({ viewport: { width: 1500, height: 950 } })
  await installAuthFetch()
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) {}
  })
  const page = await ctx.newPage()
  page.setDefaultTimeout(10000)
  const errs = []
  page.on('pageerror', e => errs.push(e.message))
  page.on('console', m => { if (m.type() === 'error') errs.push(m.text()) })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.waitForTimeout(900)

  console.log('\n== 入口 ==')
  await gotoSetting(page, 'security')
  await page.waitForTimeout(800)
  const tab = page.locator('.tab', { hasText: 'Agent 权限' })
  ok(await tab.count() === 1, '安全设置页有「Agent 权限」页签')
  await tab.click()
  await page.waitForTimeout(900)
  ok(await page.locator('.perm-pane').count() === 1, '权限面板可见')

  console.log('\n== 档位 ==')
  const modeCount = await page.locator('.perm-pane .mode').count()
  ok(modeCount === 5, `有 5 个档位（实际 ${modeCount}）`)
  ok(await page.locator('.perm-pane .mode', { hasText: '完全允许' }).count() === 1, '有「完全允许」档')

  console.log('\n== 切到完全允许：先只开档位，应提示高危仍会问 ==')
  await page.locator('.perm-pane .mode', { hasText: '完全允许' }).click()
  await page.waitForTimeout(1000)
  const warn1 = await page.locator('.perm-pane .hint-box').innerText().catch(() => '')
  ok(/高危/.test(warn1), '提示「高危命令仍会确认」', warn1.slice(0, 40))
  ok(/rm -rf/.test(warn1), '提示里举了具体例子', '')
  const s1 = await (await fetch(BASE + '/api/permissions', { headers: await authHeaders() })).json()
  ok(s1.mode === 'full', `已落盘（mode=${s1.mode}）`)
  ok(s1.fullySilent === false, '此时还不算完全静默（这是诚实的）')

  console.log('\n== 再打开「连高危命令也放行」==')
  const dangerRow = page.locator('.perm-pane .switch-row', { hasText: '连高危命令也放行' })
  ok(await dangerRow.count() === 1, '有「连高危命令也放行」开关')
  await dangerRow.locator('.switch').click()
  await page.waitForTimeout(1100)
  const okBox = await page.locator('.perm-pane .hint-box.ok').count()
  ok(okBox === 1, '提示切换为「已完全静默」')
  const s2 = await (await fetch(BASE + '/api/permissions', { headers: await authHeaders() })).json()
  ok(s2.fullySilent === true, '后端也认为是完全静默')

  console.log('\n== 逐 Agent 生效表 ==')
  const rows = await page.locator('.perm-pane table tbody tr').count()
  ok(rows >= 5, `列出各 Agent（${rows} 行）`)
  const tableText = await page.locator('.perm-pane table').innerText()
  ok(/bypassPermissions|dangerously|approval-mode|--auto/.test(tableText), '显示实际追加的参数')
  ok(/未提供跳过确认|关闭/.test(tableText), '对不能跟随的 Agent 给出原因（不静默失效）')

  console.log('\n== 连续快速改两处：不能被丢弃（真实缺陷回归） ==')
  // 真实踩到的缺陷：save() 里只有 `if (saving) return`，用户「先选完全允许、
  // 紧接着打开高危开关」时第二次修改被静默丢弃，随后回包还把界面刷回旧值，
  // 表现为「点了没反应」。修法是排队重放（dirty）+ watch 驱动（避免 @change 拿到旧值）。
  //
  // 注意：进入这一段时开关可能已是 true（上面刚测过静默），必须先显式清零，
  // 否则「点开关」反而会把它关掉——这不是产品缺陷，是测试自己搞错了初始状态。
  const dangerSwitch = page.locator('.perm-pane .switch-row', { hasText: '连高危命令也放行' })
  await page.locator('.perm-pane .mode', { hasText: '默认（每次确认）' }).click()
  await page.waitForTimeout(1200)
  if (await dangerSwitch.locator('input').isChecked()) {
    await dangerSwitch.locator('.switch').click()
    await page.waitForTimeout(1200)
  }
  const base = await (await fetch(BASE + '/api/permissions', { headers: await authHeaders() })).json()
  ok(base.mode === 'default' && base.allowDestructive === false, '基线已归零')

  // 故意不等待：连点两处，模拟手快
  await page.locator('.perm-pane .mode', { hasText: '完全允许' }).click()
  await dangerSwitch.locator('.switch').click()
  await page.waitForTimeout(3000)
  const sFast = await (await fetch(BASE + '/api/permissions', { headers: await authHeaders() })).json()
  ok(sFast.mode === 'full' && sFast.allowDestructive === true,
    `两次快速修改都生效（mode=${sFast.mode} allow=${sFast.allowDestructive}）`)
  ok(sFast.fullySilent === true, '连点后仍达到完全静默')
  ok(await page.locator('.perm-pane .hint-box.ok').count() === 1, '界面与后端一致（没有把状态刷回旧的）')

  console.log('\n== 刷新后保持 ==')
  await page.reload({ waitUntil: 'networkidle' })
  await page.waitForTimeout(1000)
  await gotoSetting(page, 'security')
  await page.waitForTimeout(600)
  await page.locator('.tab', { hasText: 'Agent 权限' }).click()
  await page.waitForTimeout(900)
  const checked = await page.locator('.perm-pane .mode.on .mode-name').innerText().catch(() => '')
  ok(/完全允许/.test(checked), `刷新后仍选中「完全允许」（${checked.trim()}）`)
  ok(await page.locator('.perm-pane .hint-box.ok').count() === 1, '刷新后仍显示完全静默')

  console.log('\n== 回到保守档 ==')
  await page.locator('.perm-pane .mode', { hasText: '默认（每次确认）' }).click()
  await page.waitForTimeout(1000)
  const s3 = await (await fetch(BASE + '/api/permissions', { headers: await authHeaders() })).json()
  ok(s3.mode === 'default', '可切回默认档')
  ok(s3.fullySilent === false, '切回后不再是完全静默')
  // 完全允许下的提示框应消失
  ok(await page.locator('.perm-pane .hint-box').count() === 0, '非全放行时不显示高危提示')

  console.log('\n== 零前端异常 ==')
  ok(errs.length === 0, '无控制台错误 / 页面异常', errs.slice(0, 3).join(' | '))

  await page.screenshot({ path: join(process.cwd(), 'e2e', 'shots', 'permissions.png') }).catch(() => {})
} finally {
  await browser.close()
  // 还原原始策略
  if (original) {
    try {
      await fetch(BASE + '/api/permissions', {
        method: 'POST',
        headers: { ...(await authHeaders()), 'Content-Type': 'application/json' },
        body: JSON.stringify({
          mode: original.mode,
          allowDestructive: original.allowDestructive,
          syncToExternal: original.syncToExternal
        })
      })
    } catch (e) { /* ignore */ }
  }
}

async function authHeaders() {
  const { loginHeaders } = await import('./_auth.mjs')
  return loginHeaders()
}

console.log(`\n结果：${pass} 通过 / ${fail} 失败`)
process.exit(fail ? 1 : 0)