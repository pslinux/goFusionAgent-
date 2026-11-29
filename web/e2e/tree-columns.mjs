// 目录树列布局与排序（v4.1.2）
//
// 修的 bug：「文件名与大小太紧」——旧版 .nm 是 flex:1 但没有 min-width:0，
// 长文件名按「最小内容宽度」撑开，把 .file-size 挤成 0 宽，只剩省略号。
// 这道用例不靠肉眼：直接量出每一行「名称右边缘 → 大小左边缘」的间距，
// 以及名称是否被压缩到 0 宽。改 CSS 时最容易「看着好了」但某些行仍被挤。
//
// 同时验排序：字段可切换、方向可翻转、目录恒在文件前、偏好能持久化。
import { chromium } from 'playwright'
import { mkdirSync, openSync, writeSync } from 'node:fs'
import fs from 'node:fs/promises'
import path from 'node:path'
import { applyAuthToContext, BASE as AUTH_BASE } from './_auth.mjs'

const BASE = process.env.FA_BASE || AUTH_BASE
const SHOT = path.join(process.cwd(), 'e2e', 'shots')
mkdirSync(SHOT, { recursive: true })

let pass = 0
let fail = 0
// 输出两条路都要：控制台给人看，文件给「后台跑 + 事后读」用。
// 为什么必须写文件：node 的 stdout 重定向到文件时是**块缓冲**，
// 进程被 kill 时缓冲区里没刷出的内容全部丢失 —— 实测整篇日志变成 0 字节，
// 看起来像「测试没跑」，其实跑了一半。（run-all-e2e.mjs 也踩过同一个坑。）
const LOG = process.env.E2E_LOG || ''
let logFd = null
if (LOG) {
  try { logFd = openSync(LOG, 'w') } catch { logFd = null }
}
const emit = (line) => {
  console.log(line)
  if (logFd !== null) {
    try { writeSync(logFd, line + '\n') } catch {}
  }
}
const ok = (cond, label, detail = '') => {
  if (cond) { pass++; emit(`  ✓ ${label}`) }
  else { fail++; emit(`  ✗ ${label}${detail ? '  → ' + detail : ''}`) }
}

const browser = await chromium.launch()
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
// 用 _auth.mjs 直接注入会话 cookie：比在页面上填登录表单稳（表单选择器随 UI 改）
const injected = await applyAuthToContext(ctx)
const page = await ctx.newPage()
const errors = []
page.on('pageerror', e => errors.push(String(e)))
page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })

// ---------- 打开工作台 ----------
await page.goto(BASE + '/', { waitUntil: 'domcontentloaded' })
if (!injected) {
  // 兜底：免登录模式下不需要 cookie；真有登录页则说明会话注入失败
  const hasLogin = await page.locator('input[type="password"]').count()
  if (hasLogin) {
    console.error('登录态注入失败，且页面要求登录')
    await browser.close()
    process.exit(1)
  }
}
await page.waitForSelector('[data-testid="tree-body"]', { timeout: 25000 })
await page.waitForTimeout(1200)

// 首次打开的引导遮罩会挡住所有点击（它 cover 整个视口）。
// 测试必须自己关掉，否则「点了没反应」其实是遮罩吃掉了事件。
// 这一步也顺手把 ONBOARD_KEY 写进 localStorage，后续步骤不再被挡。
if (await page.locator('.onboard-mask').count()) {
  await page.locator('.onboard button:has-text("我知道了")').click({ timeout: 5000 }).catch(() => {})
  await page.waitForTimeout(400)
  ok(await page.locator('.onboard-mask').count() === 0, '关掉首次引导遮罩')
}

// 展开几层，保证有足够多的行可量测。
// 用 force + 短超时：箭头只有 14px，且被 22px 的透明伪元素包着，
// Playwright 的「可点击性」检查会因为它不是最上层命中目标而等满 30s。
// 树本身已经加载好了，展开失败也不影响测列宽，所以宁可直接点。
const chev = page.locator('[data-testid="tree-chev"]')
const nChev = await chev.count()
for (let i = 0; i < Math.min(nChev, 3); i++) {
  await chev.nth(i).click({ force: true, timeout: 4000 }).catch(() => {})
  await page.waitForTimeout(600)
}

// ---------- 1. 列间距量测 ----------
console.log('\n== 列布局 ==')
const metrics = await page.evaluate(() => {
  const out = []
  for (const el of document.querySelectorAll('[data-testid="tree-file"], [data-testid="tree-dir"]')) {
    const nm = el.querySelector('.nm')
    const size = el.querySelector('.col-size')
    if (!nm || !size) continue
    const rNm = nm.getBoundingClientRect()
    const rSize = size.getBoundingClientRect()
    out.push({
      text: nm.textContent.trim().slice(0, 24),
      nameW: Math.round(rNm.width),
      sizeW: Math.round(rSize.width),
      gap: Math.round(rSize.left - rNm.right),
      rowH: Math.round(el.getBoundingClientRect().height),
      hasMeta: !!el.querySelector('.meta')
    })
  }
  return out
})

ok(metrics.length >= 3, '量到足够多的行', `n=${metrics.length}`)
const collapsed = metrics.filter(m => m.nameW < 8)
ok(collapsed.length === 0, '没有被挤成 0 宽的文件名', collapsed.map(c => c.text).join(', '))
const noSize = metrics.filter(m => m.sizeW < 10)
ok(noSize.length === 0, '大小列都可见（不是被压没了）', noSize.map(c => c.text).join(', '))
const minGap = Math.min(...metrics.map(m => m.gap))
ok(minGap >= 2, '名称与大小之间有可见间距', `minGap=${minGap}px`)
ok(metrics.some(m => m.hasMeta), '行内显示元信息（时间）')
const h = [...new Set(metrics.map(m => m.rowH))]
ok(h.every(x => x >= 26 && x <= 62), '两行行高在合理区间', `heights=${h.join(',')}`)

// 长文件名专项：造一个很长的名字，确认不挤掉大小列
const longName = 'this-is-a-very-long-file-name-to-stress-the-column-layout-' + Date.now() + '.md'
const probeDir = process.env.FA_PROBE_DIR || process.env.TEMP || '/tmp'
const dir = path.join(probeDir, 'fa-colprobe-' + Date.now())
await fs.mkdir(dir, { recursive: true })
await fs.writeFile(path.join(dir, longName), '# probe\n')

// 让树跳到该目录：必须用「工具行输入框 + Enter」的路径跳转语义。
// 注意该输入框同时是「过滤框」：只有形如 D:\ 或 / 开头的值才会跳转，
// 否则保持过滤态（这是 v4.1.0 就把两者合一的设计）。
await page.locator('.path-input').fill(dir)
await page.locator('.path-input').press('Enter')
await page.waitForTimeout(2600)
// 确认真的跳过去了，否则后面的量测会量到旧目录而假通过
const nowDir = await page.locator('.crumbs').getAttribute('title').catch(() => '')
ok(nowDir && nowDir.toLowerCase().includes('fa-colprobe'), '路径跳转到探针目录', nowDir)

const longRow = page.locator('[data-testid="tree-file"]', { hasText: longName.slice(0, 30) }).first()
if (await longRow.count()) {
  const m = await longRow.evaluate(el => {
    const nm = el.querySelector('.nm')
    const size = el.querySelector('.col-size')
    const rNm = nm.getBoundingClientRect()
    const rSize = size.getBoundingClientRect()
    return {
      nameW: Math.round(rNm.width), sizeW: Math.round(rSize.width),
      gap: Math.round(rSize.left - rNm.right),
      truncated: nm.scrollWidth > nm.clientWidth + 1
    }
  })
  ok(m.sizeW >= 10, '超长文件名下大小列仍完整', `sizeW=${m.sizeW}`)
  ok(m.gap >= 2, '超长文件名下仍保留间距', `gap=${m.gap}`)
  ok(m.nameW > 20, '名称列仍可用（没有被压成条）', `nameW=${m.nameW}`)
  ok(m.truncated, '超长名字用省略号截断（不换行撑高）')
} else {
  fail++
  console.log('  ✗ 长文件名行没出现在树里（路径跳转可能失败）')
}

await page.screenshot({ path: path.join(SHOT, 'tree-columns.png'), clip: { x: 0, y: 0, width: 400, height: 700 } })

// ---------- 2. 排序 ----------
console.log('\n== 排序 ==')
const sortBtn = page.locator('[data-testid="tree-sort-btn"]')
ok(await sortBtn.count() === 1, '有排序入口')
await sortBtn.click()
await page.waitForTimeout(400)
ok(await page.locator('[data-testid="tree-sort-menu"]').count() === 1, '点开有排序菜单')
for (const k of ['name', 'mtime', 'ctime', 'size', 'type']) {
  ok(await page.locator(`[data-testid="sort-${k}"]`).count() === 1, `有「${k}」选项`)
}
await page.screenshot({ path: path.join(SHOT, 'tree-sort-menu.png'), clip: { x: 0, y: 0, width: 400, height: 700 } })

await page.locator('[data-testid="sort-size"]').click()
await page.waitForTimeout(500)
const labelAfter = (await sortBtn.innerText()).replace(/\s+/g, ' ')
const dirAfter = await sortBtn.getAttribute('data-sort-dir')
ok(/大小/.test(labelAfter), '按钮显示当前排序列', labelAfter)
// 方向不再靠字符 ↓↑（已换成 SVG chevron，innerText 里看不到），
// 改读 data-sort-dir：这是状态的真实来源，比解析文本可靠。
ok(dirAfter === 'asc' || dirAfter === 'desc', '按钮暴露排序方向', String(dirAfter))

// 再点同一列 → 翻转方向
const before = dirAfter
await sortBtn.click()
await page.waitForTimeout(300)
await page.locator('[data-testid="sort-size"]').click()
await page.waitForTimeout(500)
const dirFlipped = await sortBtn.getAttribute('data-sort-dir')
ok(dirFlipped !== before, '再点同一列翻转方向', `${before} → ${dirFlipped}`)

// 目录恒在文件之前：回到项目根，切到「大小」后仍成立
await page.locator('.path-input').fill('D:\\coding\\融合Agent')
await page.locator('.path-input').press('Enter')
await page.waitForTimeout(2600)
const orderCheck = await page.evaluate(() => {
  const rows = [...document.querySelectorAll('[data-testid="tree-dir"], [data-testid="tree-file"]')]
  let seenFile = false
  for (const r of rows) {
    const isDir = r.getAttribute('data-testid') === 'tree-dir'
    if (!isDir) seenFile = true
    else if (seenFile) return { okFlag: false, sample: rows.slice(0, 8).map(x => x.textContent.trim().slice(0, 12)) }
  }
  return { okFlag: true, count: rows.length }
})
ok(orderCheck.okFlag, '目录恒在文件之前（按大小排序下仍成立）', JSON.stringify(orderCheck.sample || orderCheck.count))

// 持久化：刷新后排序仍在
await page.reload({ waitUntil: 'domcontentloaded' })
await page.waitForSelector('[data-testid="tree-body"]', { timeout: 25000 })
await page.waitForTimeout(1600)
const persisted = (await sortBtn.innerText()).replace(/\s+/g, ' ')
ok(/大小/.test(persisted), '刷新后保持上次排序列', persisted)

// ---------- 3. 无页面错误 ----------
console.log('\n== 运行时 ==')
const real = errors.filter(e => !/favicon|ResizeObserver|WebSocket|401|Failed to load resource/i.test(e))
ok(real.length === 0, '无页面异常', real.slice(0, 2).join(' | '))

await fs.rm(dir, { recursive: true, force: true }).catch(() => {})
await browser.close()

console.log(`\n结果：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)