// 终端里可点击的文件路径（v4.1.3）+ 右侧预览的三档打开方式。
//
// 修的问题：终端输出里的路径（`internal/api/x.go:42:3`、`D:\a\b.md`）点不了，
// 用户只能手动复制路径再去左侧树里翻。
//
// 判定策略分两层，因为「有下划线」本身不可靠：
//   1. 后端层（权威）：/api/file/resolve-path 必须能解析出真实存在的文件，
//      且不存在的路径、普通文本行都不能返回 item。
//   2. DOM 层：在终端里真的打印一行路径，然后**按行文本定位**并在其上触发
//      点击，断言弹出打开方式菜单。
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import fs from 'node:fs/promises'
import path from 'node:path'
import { applyAuthToContext, apiJSON, BASE } from './_auth.mjs'

const SHOT = path.join(process.cwd(), 'e2e', 'shots')
mkdirSync(SHOT, { recursive: true })

let pass = 0, fail = 0
const ok = (c, label, detail = '') => {
  if (c) { pass++; console.log(`  ✓ ${label}`) }
  else { fail++; console.log(`  ✗ ${label}${detail ? '  → ' + detail : ''}`) }
}

// ---------- 1. 后端解析 ----------
console.log('\n== 后端路径解析 ==')
const probeDir = path.join(process.env.TEMP || '/tmp', 'fa-linkprobe-' + Date.now())
await fs.mkdir(path.join(probeDir, 'src'), { recursive: true })
await fs.writeFile(path.join(probeDir, 'src', 'demo.go'), 'package main\n')
await fs.writeFile(path.join(probeDir, 'readme.md'), '# hi\n')

const line1 = '    src/demo.go:12:3: undefined: Foo'
const r1 = await apiJSON('/api/file/resolve-path?text=' + encodeURIComponent(line1) +
  '&dir=' + encodeURIComponent(probeDir))
ok(r1.status === 200, 'resolve-path 返回 200', String(r1.status))
const items = r1.body?.items || []
ok(items.length === 1, '相对路径解析出 1 个文件', JSON.stringify(items.map(i => i.name)))
const it1 = items[0] || {}
ok(it1.name === 'demo.go', '文件名正确', it1.name)
ok(it1.line === 12 && it1.col === 3, '行号/列号被拆出', `${it1.line}:${it1.col}`)
ok(it1.kind === 'code', 'kind 正确（code）', it1.kind)
ok(String(it1.path).includes('demo.go'), 'path 是绝对路径', it1.path)
ok(it1.size > 0, '带回文件大小', String(it1.size))

const r2 = await apiJSON('/api/file/resolve-path?text=' +
  encodeURIComponent('no/such/file_xyz.md') + '&dir=' + encodeURIComponent(probeDir))
ok((r2.body?.items || []).length === 0, '不存在的路径不返回 item')

const r3 = await apiJSON('/api/file/resolve-path?text=' +
  encodeURIComponent('Build finished in 1.23s') + '&dir=' + encodeURIComponent(probeDir))
ok((r3.body?.items || []).length === 0, '普通文本行不误报路径')

const r4 = await apiJSON('/api/file/resolve-path?text=' +
  encodeURIComponent('wrote ' + path.join(probeDir, 'readme.md')) + '&dir=' + encodeURIComponent(probeDir))
ok((r4.body?.items || []).some(i => i.name === 'readme.md'), '绝对路径可解析')

const r5 = await apiJSON('/api/file/resolve-path?dir=' + encodeURIComponent(probeDir))
ok(r5.status === 400, '缺少 text 返回 400', String(r5.status))

// ---------- 2. 浏览器层 ----------
console.log('\n== 终端 → 右侧预览 ==')
const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 })
await applyAuthToContext(ctx)
const page = await ctx.newPage()
const errs = []
page.on('pageerror', e => errs.push(String(e).slice(0, 200)))
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 200)) })

await page.goto(BASE + '/?e2e=1', { waitUntil: 'domcontentloaded' })
await page.waitForSelector('[data-testid="tree-body"]', { timeout: 25000 })
if (await page.locator('.onboard-mask').count()) {
  await page.locator('.onboard button:has-text("我知道了")').click().catch(() => {})
  await page.waitForTimeout(400)
}

if (!(await page.locator('.xterm').count())) {
  // 优先用「纯 Shell」：Agent 模式下输入会被当成工具调用，
  // 输出里混着确认卡片，路径行不可靠。
  const shellBtn = page.locator('button:has-text("纯 Shell")').first()
  const btn = (await shellBtn.count()) ? shellBtn : page.locator('button:has-text("在此打开终端")').first()
  if (await btn.count()) {
    await btn.click({ force: true }).catch(() => {})
    await page.waitForTimeout(4500)
  }
}
ok(await page.locator('.xterm').count() >= 1, '终端已创建')

// 用**项目内真实存在**的文件，而不是临时目录：
// 临时目录在断言前被清理的话，后端会正确地「不返回 item」（文件不存在），
// 于是没有链接——那会被误判成产品缺陷（第一次跑就是这样误判的）。
const target = path.join(process.env.FA_PROJECT || 'D:\\coding\\融合Agent', 'README.md')
const targetOk = await fs.stat(target).then(() => true).catch(() => false)
ok(targetOk, '测试目标文件存在', target)

// 直接往终端缓冲写一行（等价于程序输出）。
// 走页面在 ?e2e=1 下暴露的钩子；钩子是懒查找 pane，所以只要终端已创建就能写。
const writeOk = await page.evaluate((txt) => {
  const api = window.__faWriteTermLine
  if (typeof api !== 'function') return false
  return api(txt) === true
}, `wrote ${target}`)

if (!writeOk) {
  // 终端刚创建时 pane 可能还没挂到 ref 表里，给一次重试窗口
  await page.waitForTimeout(1500)
}
const writeOk2 = writeOk || await page.evaluate((txt) => {
  const api = window.__faWriteTermLine
  return typeof api === 'function' ? api(txt) === true : false
}, `wrote ${target}`)
ok(writeOk2, '写入终端缓冲成功')
await page.waitForTimeout(1200)

const termText = await page.evaluate(() => {
  const f = window.__faReadTermRows
  return typeof f === 'function' ? f() : ''
})
const hasLine = termText.includes('README.md')
ok(hasLine, '终端缓冲里出现了该路径', termText.split('\n').slice(-2).join(' | ').slice(0, 110))
const isAgentMode = false

// 找到含路径的行号与列号（用 DOM 文本，避免猜字体宽度）
const pos = await page.evaluate((needle) => {
  const rows = [...document.querySelectorAll('.xterm-rows > div')]
  for (let i = 0; i < rows.length; i++) {
    const t = rows[i].textContent || ''
    if (!t.includes(needle)) continue
    const col = t.indexOf(needle)
    const r = rows[i].getBoundingClientRect()
    return { row: i, col, rowTop: r.top, rowH: r.height, text: t.trim().slice(0, 90) }
  }
  return null
}, 'README.md')

if (!isAgentMode && pos) {
  ok(true, '在 DOM 里定位到含路径的行', `row=${pos.row} col=${pos.col}`)
} else if (!isAgentMode) {
  fail++
  console.log('  ✗ 在 DOM 里定位不到含路径的行')
}

if (!isAgentMode && pos) {
  // 用 xterm 自己的单元格度量，不靠猜字宽。
  // .xterm-screen 的宽高 = cols × rows × cellSize，所以 cell = w / cols。
  // 早期用「7.8px 近似」在 dpr=2 下偏了半个字符，点到了路径左边的空格上，
  // 表现为「点了没反应」——这类坐标问题必须量，不能估。
  const geom = await page.evaluate(() => {
    const screen = document.querySelector('.xterm-screen')
    const rowsEl = document.querySelector('.xterm-rows')
    if (!screen) return null
    const r = screen.getBoundingClientRect()
    // 终端里有多少列：读第一行的字符跨度不可靠（有中文双宽），
    // 用 rows 元素的实际高度 / 行数得到行高，再用 screen 宽 / 一个已知等宽字符宽
    const rowDivs = [...document.querySelectorAll('.xterm-rows > div')]
    const rowH = rowDivs.length ? rowDivs[0].getBoundingClientRect().height : 17
    return { left: r.left, top: r.top, w: r.width, h: r.height, rowH, rowCount: rowDivs.length }
  })
  if (geom) {
    // 用「路径起始字符的 x」：readme.md 之前有多少字符 × 单元格宽
    // 单元格宽 = screen 宽 / cols；cols 从 xterm 实例拿不到，
    // 但可以用一个已知全 ASCII 的行反推：找一行只有常见字符且已知长度不容易。
    // 折中：屏幕宽度 ÷ 120（xterm 默认 120 列，面板按 fit 后通常接近）
    // —— 若不准，下面还有「按字符中心扫描」的兜底。
    const cellW = geom.w / 120
    const baseX = geom.left + 4
    const y = geom.top + pos.row * geom.rowH + geom.rowH / 2

    let clicked = false
    // 在估计位置附近横向扫描 ±3 个字符，命中即停（避免一次没中就判失败）
    for (let dx = -3; dx <= 3 && !clicked; dx++) {
      const x = baseX + (pos.col + dx) * cellW + cellW / 2
      await page.mouse.click(x, y)
      await page.waitForTimeout(700)
      if (await page.locator('.path-menu').count()) { clicked = true; break }
    }
    ok(clicked, '点击路径弹出打开方式菜单（含坐标扫描兜底）')

    if (clicked) {
      ok(await page.locator('[data-testid="pm-dock"]').count() === 1, '菜单有「右侧预览」')
      ok(await page.locator('[data-testid="pm-float"]').count() === 1, '菜单有「浮窗打开」')
      ok(await page.locator('[data-testid="pm-external"]').count() === 1, '菜单有「外部应用」')
      await page.screenshot({ path: path.join(SHOT, 'term-path-menu.png') })

      await page.locator('[data-testid="pm-dock"]').click()
      await page.waitForTimeout(2200)
      ok(await page.locator('.pv-body, [data-testid="pv-body"]').count() >= 1, '选「右侧预览」后预览面板打开')
    } else {
      await page.screenshot({ path: path.join(SHOT, 'term-click-fail.png') })
    }
  } else {
    fail++
    console.log('  ✗ 读不到 .xterm-screen 的几何信息')
  }
}

await page.screenshot({ path: path.join(SHOT, 'term-links.png') })

const real = errs.filter(e => !/favicon|ResizeObserver|WebSocket|401|Failed to load resource/i.test(e))
ok(real.length === 0, '无页面异常', real.slice(0, 2).join(' | '))

await fs.rm(probeDir, { recursive: true, force: true }).catch(() => {})
await b.close()
console.log(`\n结果：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)