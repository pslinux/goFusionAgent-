// 实机视觉核验（不进一键测试套件：文件名以 _ 开头，e2eSuiteCount 不计入）。
//
// 与 file-preview.mjs 的分工：那套用临时目录保证隔离与可重复；
// 这一支专门跑**用户真实的仓库文件**（docs/需求.md 等）与真实图片，
// 因为「自己的样本没问题」不等于「真实文件没问题」（第 14 条教训）。
//
// 用法（在 web/ 下执行，需服务已启动）：
//   node e2e/_live-file-check.mjs
import { chromium } from 'playwright'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext, BASE } from './_auth.mjs'

const ROOT = process.cwd().replace(/[\\/]web$/, '')
const DOCS = join(ROOT, 'docs')
const SHOTS = join(process.cwd(), 'e2e', 'shots')

const out = []
const b = await chromium.launch()
try {
  const ctx = await b.newContext({ viewport: { width: 1600, height: 1000 } })
  await installAuthFetch()
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try {
      localStorage.setItem('fusionagent.onboard.v1', 'done')
      localStorage.removeItem('fusionagent.file.selected')
    } catch (e) {}
  })
  const p = await ctx.newPage()
  p.setDefaultTimeout(12000)
  const errs = []
  p.on('pageerror', e => errs.push(e.message))
  p.on('console', m => { if (m.type() === 'error') errs.push(m.text()) })

  await p.goto(BASE, { waitUntil: 'networkidle' })
  await p.waitForTimeout(900)
  await p.locator('.view-btn', { hasText: '工作台' }).click()
  await p.waitForTimeout(700)

  await p.locator('.path-input').fill(DOCS)
  await p.locator('.path-input').press('Enter')
  await p.waitForTimeout(1600)

  out.push(`左侧文件数：${await p.locator('[data-testid="tree-file"]').count()}`)

  // 真实 md：确认标题、元信息、渲染出的标题层级与块数
  await p.locator('[data-testid="tree-file"]').filter({ hasText: '需求.md' }).first().click()
  await p.waitForTimeout(1600)
  out.push('标题：' + await p.locator('.preview .pv-sub').innerText())
  out.push('类型：' + await p.locator('.preview .pv-meta .chip.kind').innerText())
  out.push('渲染标题数：' + await p.locator('.preview .pv-md h2, .preview .pv-md h3, .preview .pv-md h4').count())
  out.push('段落/列表块数：' + await p.locator('.preview .pv-md p, .preview .pv-md li').count())
  await p.screenshot({ path: join(SHOTS, 'live-md.png') })

  // 真实 txt：换行没被拼成一行
  const txtItem = p.locator('[data-testid="tree-file"]').filter({ hasText: '.txt' }).first()
  if (await txtItem.count()) {
    await txtItem.click()
    await p.waitForTimeout(1500)
    const body = await p.locator('.preview .pv-txt').innerText().catch(() => '')
    out.push(`txt 行数：${body ? body.split('\n').length : 0}（0 表示未渲染）`)
    await p.screenshot({ path: join(SHOTS, 'live-txt.png') })
  }

  // 真实 png：确认字节流能被浏览器解码
  await p.locator('.path-input').fill(SHOTS)
  await p.locator('.path-input').press('Enter')
  await p.waitForTimeout(1600)
  const pngItem = p.locator('[data-testid="tree-file"]').filter({ hasText: '.png' }).first()
  if (await pngItem.count()) {
    await pngItem.click()
    await p.waitForTimeout(1500)
    const decoded = await p.locator('.preview .pv-img img')
      .evaluate(el => el.complete && el.naturalWidth > 0).catch(() => false)
    out.push('图片解码成功：' + decoded)
    await p.screenshot({ path: join(SHOTS, 'live-img.png') })
  }

  out.push('控制台错误：' + errs.length)
  errs.slice(0, 3).forEach(e => out.push('  ! ' + e.slice(0, 120)))
  console.log(out.join('\n'))
  process.exitCode = errs.length ? 1 : 0
} finally {
  await b.close()
}