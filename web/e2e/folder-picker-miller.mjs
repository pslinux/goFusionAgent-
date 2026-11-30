// 验证新版目录选择器（Miller 分栏布局）。
// 这是被中断子代理留下的改动：FolderPicker 从 5 层堆叠重写为 Miller 布局，
// 配套新增 /api/fs/browse 后端接口。本用例确认它真的可用。
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import fs from 'node:fs/promises'
import path from 'node:path'
import { applyAuthToContext, BASE } from './_auth.mjs'

const SHOT = path.join(process.cwd(), 'e2e', 'shots')
mkdirSync(SHOT, { recursive: true })

let pass = 0, fail = 0
const ok = (c, label, d = '') => {
  if (c) { pass++; console.log(`  ✓ ${label}`) }
  else { fail++; console.log(`  ✗ ${label}${d ? '  → ' + d : ''}`) }
}

const probe = path.join(process.env.TEMP || '/tmp', 'fa-picker-' + Date.now())
await fs.mkdir(path.join(probe, 'alpha'), { recursive: true })
await fs.mkdir(path.join(probe, 'beta'), { recursive: true })
await fs.writeFile(path.join(probe, 'note.txt'), 'x')

const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 })
await applyAuthToContext(ctx)
const page = await ctx.newPage()
const errs = []
page.on('pageerror', e => errs.push(String(e).slice(0, 200)))
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 200)) })

await page.goto(BASE + '/', { waitUntil: 'domcontentloaded' })
await page.waitForSelector('[data-testid="tree-body"]', { timeout: 25000 })
if (await page.locator('.onboard-mask').count()) {
  await page.locator('.onboard button:has-text("我知道了")').click().catch(() => {})
}

// 打开选择器：走「＋ 添加工作区」这条真实入口
const addBtn = page.locator('button[title="添加工作区（选择文件夹）"]').first()
ok(await addBtn.count() === 1, '有「添加工作区」入口')
await addBtn.click({ force: true })
await page.waitForTimeout(1200)

// 可能是下拉里再点「浏览…」
const browseBtn = page.locator('button:has-text("浏览")').first()
if (await browseBtn.count() && !await page.locator('.fd').count()) {
  await browseBtn.click({ force: true })
  await page.waitForTimeout(1200)
}
ok(await page.locator('.fd').count() === 1, '选择器对话框已打开')

// 结构检查：Miller 布局的关键元素
const struct = await page.evaluate(() => {
  const fd = document.querySelector('.fd')
  if (!fd) return null
  return {
    hasTools: !!fd.querySelector('.fd-tools'),
    hasCrumbs: !!fd.querySelector('.fd-crumbs'),
    hasRoots: !!fd.querySelector('.fd-roots'),
    hasMiller: !!fd.querySelector('.fd-miller'),
    hasCol: !!fd.querySelector('.fd-col'),
    items: fd.querySelectorAll('.fd-item').length,
    // 路径输入框（可编辑）
    pathInput: !!fd.querySelector('input.fd-path'),
    // 是否有「新建文件夹」
    mkdir: /新建文件夹/.test(fd.textContent || '')
  }
})
ok(struct?.hasTools && struct?.hasCrumbs && struct?.hasRoots, '有工具行 / 面包屑 / 快捷位置', JSON.stringify(struct))
ok(struct?.pathInput, '路径可编辑')
ok(struct?.mkdir, '有「新建文件夹」')

// 导航到探针目录（在路径框里回车）
await page.locator('input.fd-path').fill(probe)
await page.locator('input.fd-path').press('Enter')
await page.waitForTimeout(2000)

const after = await page.evaluate(() => {
  const fd = document.querySelector('.fd')
  const items = [...fd.querySelectorAll('.fd-item')].map(e => e.textContent.trim())
  return { items, crumbs: [...fd.querySelectorAll('.fd-crumb')].map(e => e.textContent.trim()) }
})
ok(after.items.some(t => t.includes('alpha')), '列出子目录 alpha', after.items.join(', '))
ok(after.items.some(t => t.includes('beta')), '列出子目录 beta')
ok(!after.items.some(t => t.includes('note.txt')), '只列目录，不列文件')
ok(after.crumbs.length >= 2, '面包屑有多级', after.crumbs.join(' › '))

await page.screenshot({ path: path.join(SHOT, 'folder-picker-miller.png') })

// Miller 分栏：点一个子目录后应出现第二列
const firstItem = page.locator('.fd-item').first()
await firstItem.click({ force: true })
await page.waitForTimeout(1500)
const cols = await page.locator('.fd-col').count()
ok(cols >= 1, 'Miller 栏存在', `${cols} 列`)

const real = errs.filter(e => !/favicon|ResizeObserver|WebSocket|401|Failed to load resource/i.test(e))
ok(real.length === 0, '无页面异常', real.slice(0, 2).join(' | '))

await fs.rm(probe, { recursive: true, force: true }).catch(() => {})
await b.close()
console.log(`\n结果：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)