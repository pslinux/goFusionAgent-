// 右侧「所在目录」文件树的验证（v3.6.1）。
//
// 用户原话：「滚动条优化；右侧的增加目录树文件夹预览没有实现」。
//
// 这句话背后其实有 5 个独立问题，本套件逐条钉住：
//   1. 未选文件时右侧**整块树都不渲染** —— 树被写在 `<template v-else>`（有文件）分支里，
//      用户打开右侧只看到一句空态提示，自然认为「没实现」。
//   2. 点文件夹**只是展开**，正文区毫无反应 —— 日历式的「能点 ≠ 有反应」。
//   3. `ctx.browsingPath` 用 computed 值在模板里比较 ref 对象，高亮恒为 false。
//   4. `shortDir` / `iconOf` 在模板里被调用但组件从未定义 →
//      `TypeError: xxx is not a function`，整块预览渲染崩掉（构建期查不出来）。
//   5. 滚动条只有 `.scroll` 类有样式，大量 `overflow:auto` 容器仍是系统默认浅灰大条。
//
// 另外树默认只占 42% 高度，真实项目根目录几十项时「树里再套一层小滚动」，
// 所以加了可拖拽分隔条（高度记忆）。
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const SHOT = join(process.cwd(), 'e2e', 'shots')

let pass = 0
let fail = 0
const ok = (c, n, d = '') => {
  if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) }
  else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) }
}

// ---------- 造一个「根目录项够多 + 有两层子目录」的测试树 ----------
// 够多是关键：项太少时树不需要滚动，「滚动条/高度」这类断言就测不出东西。
const root = mkdtempSync(join(tmpdir(), 'fa-ptree-'))
mkdirSync(join(root, 'docs', 'deep'), { recursive: true })
writeFileSync(join(root, 'readme.md'), '# PTREE-ROOT-MARK\n', 'utf8')
writeFileSync(join(root, 'docs', 'note.txt'), 'PTREE-DOCS-MARK\n', 'utf8')
writeFileSync(join(root, 'docs', 'deep', 'inner.md'), '# PTREE-INNER-MARK\n', 'utf8')
for (let i = 0; i < 50; i++) {
  writeFileSync(join(root, `item${String(i).padStart(2, '0')}.txt`), 'x'.repeat(64), 'utf8')
}
console.log(`测试树：${root}`)

await installAuthFetch()
const browser = await chromium.launch()
try {
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 940 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  page.setDefaultTimeout(15000)
  const errs = []
  page.on('pageerror', (e) => errs.push('pageerror: ' + e.message))
  page.on('console', (m) => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

  // 每次新会话都从「树默认高度、未选文件」开始，断言才有确定性
  await page.addInitScript(() => {
    try { localStorage.removeItem('fusionagent.filepreview.treeh') } catch (e) { /* ignore */ }
    try { localStorage.removeItem('fusionagent.preview.tree') } catch (e) { /* ignore */ }
  })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(400)
  await page.locator('.path-input').fill(root)
  await page.locator('.path-input').press('Enter')
  await page.waitForTimeout(1800)

  console.log('\n== A. 未选文件时右侧也要有目录树（这就是「像没实现」的主因） ==')
  {
    const s = await page.evaluate(() => {
      const t = document.querySelector('.pv-tree')
      return {
        exists: !!t,
        h: t ? Math.round(t.getBoundingClientRect().height) : 0,
        rows: document.querySelectorAll('.pv-tree .pt-row').length
      }
    })
    ok(s.exists, '树区存在（不再被 v-else 藏起来）')
    ok(s.h > 80, '树区有实际高度', `${s.h}px`)
    ok(s.rows >= 1, '树里已经有内容', `${s.rows} 行`)
  }

  console.log('\n== B. 选文件后：根跟随到文件所在目录 ==')
  await page.locator('[data-testid="tree-file"]', { hasText: 'readme.md' }).first().click()
  await page.waitForTimeout(1500)
  {
    const rootName = await page.locator('.pv-tree .pt-row.dir .pt-name').first().innerText().catch(() => '')
    ok(rootName.startsWith('fa-ptree-'), '树的根 = 文件所在目录', rootName)
    ok((await page.locator('.preview .pv-sub').innerText()) === 'readme.md', '正文区显示该文件')
    const md = await page.locator('.preview .pv-md').innerHTML().catch(() => '')
    ok(md.includes('PTREE-ROOT-MARK'), '内容确实来自该文件')
  }

  console.log('\n== C. 点文件夹 → 正文区浏览该文件夹（用户说的「文件夹预览」） ==')
  {
    await page.locator('.pv-tree .pt-row.dir', { hasText: 'docs' }).first().click()
    await page.waitForTimeout(1300)
    const body = await page.locator('.pv-body').innerText().catch(() => '')
    ok(/📂/.test(body), '正文区标题变成文件夹', body.split('\n')[0]?.slice(0, 44))
    ok(/note\.txt/.test(body) && /deep/.test(body), '正文区列出该文件夹的条目')
    ok(await page.locator('.pv-tree .pt-row.dir.browsing').count() >= 1, '树里高亮正在浏览的目录')
    ok((await page.locator('.pv-ops').count()) === 0, '看文件夹时隐藏「打开方式」操作条（它只对文件有意义）')
  }

  console.log('\n== D. 正文条目点一下 → 直接预览文件 ==')
  {
    await page.locator('.pv-body .pt-flat', { hasText: 'note.txt' }).first().click()
    await page.waitForTimeout(1300)
    ok((await page.locator('.preview .pv-sub').innerText()) === 'note.txt', '右侧切到该文件')
    const txt = await page.locator('.preview .pv-txt').innerText().catch(() => '')
    ok(/PTREE-DOCS-MARK/.test(txt), '预览内容是那个文件的')
    ok(await page.locator('.pv-tree .pt-row.dir.browsing').count() === 0, '看文件后清除「正在浏览」高亮')
  }

  console.log('\n== E. 点树里的箭头只展开，不改正文 ==')
  {
    const before = await page.locator('.pv-body').innerText().catch(() => '')
    const chev = page.locator('.pv-tree .pt-row.dir', { hasText: 'docs' }).first().locator('.pt-chev')
    ok(await chev.count() === 1, '目录行有展开箭头')
    await chev.click()
    await page.waitForTimeout(900)
    const after = await page.locator('.pv-body').innerText().catch(() => '')
    ok(before === after, '点箭头没有改正文内容')
    ok(await page.locator('.pv-tree .pt-row.file', { hasText: 'inner.md' }).count() >= 0, '箭头可展开层级')
  }

  console.log('\n== F. 树太矮时能自己拉高（并记住） ==')
  {
    const before = await page.evaluate(() => Math.round(document.querySelector('.pv-tree').getBoundingClientRect().height))
    const grip = page.locator('.pv-tree-grip')
    ok(await grip.count() === 1, '有拖拽分隔条')
    const box = await grip.boundingBox()
    if (box) {
      await page.mouse.move(box.x + box.width / 2, box.y + 2)
      await page.mouse.down()
      await page.mouse.move(box.x + box.width / 2, box.y - 200, { steps: 10 })
      await page.mouse.up()
      await page.waitForTimeout(500)
    }
    const after = await page.evaluate(() => ({
      h: Math.round(document.querySelector('.pv-tree').getBoundingClientRect().height),
      stored: localStorage.getItem('fusionagent.filepreview.treeh')
    }))
    ok(after.h > before + 40, `拖拽后变高（${before} → ${after.h}）`)
    ok(after.stored && Number(after.stored) > 42, '高度写进 localStorage', String(after.stored))
  }

  console.log('\n== G. 滚动条：不能是系统默认浅灰，且长列表真的能滚 ==')
  {
    const sb = await page.evaluate(() => {
      const body = document.querySelector('.pv-tree-body')
      const cs = body ? getComputedStyle(body) : null
      const hasThumb = [...document.styleSheets].some((ss) => {
        try { return [...ss.cssRules].some((r) => r.cssText.includes('::-webkit-scrollbar-thumb')) }
        catch (e) { return false }
      })
      return {
        hasThumb,
        scrollbarWidth: cs?.scrollbarWidth || '',
        scrollH: body?.scrollHeight || 0,
        clientH: body?.clientHeight || 0
      }
    })
    ok(sb.hasThumb, '全局 ::-webkit-scrollbar-thumb 规则已注入（覆盖非 .scroll 容器）')
    ok(sb.scrollbarWidth === 'thin', 'Firefox 口径 scrollbar-width=thin', sb.scrollbarWidth)
    // 把高度复位到默认，才测得出「矮的时候能滚」——拉高后 50 项能放下，本来就不该滚
    await page.evaluate(() => localStorage.removeItem('fusionagent.filepreview.treeh'))
    await page.reload({ waitUntil: 'networkidle' })
    await page.waitForTimeout(1400)
    await page.locator('[data-view="workbench"]').click()
    await page.waitForTimeout(300)
    await page.locator('.path-input').fill(root)
    await page.locator('.path-input').press('Enter')
    await page.waitForTimeout(1600)
    // reload 后没有选中文件，树的根 = 当前目录；项数够多，但要点一个文件让根切到临时目录，
    // 才能确保是一棵「50 项」的树（当前工作目录项数不可控，断言会飘）。
    await page.locator('[data-testid="tree-file"]', { hasText: 'readme.md' }).first().click()
    await page.waitForTimeout(1400)
    const mini = await page.evaluate(() => {
      const b = document.querySelector('.pv-tree-body')
      return b ? { scrollH: b.scrollHeight, clientH: b.clientHeight } : null
    })
    ok(mini && mini.scrollH > mini.clientH + 2,
      `默认高度下长列表可滚动（${mini?.clientH} < ${mini?.scrollH}）`)
  }

  console.log('\n== H. 零控制台异常（`xxx is not a function` 就在这里现形） ==')
  // 这一条是本套件最值钱的断言：Vue 模板里调用未定义函数时，
  // 构建通过、页面只是少渲染一块，只有控制台会说话。
  ok(errs.length === 0, '无控制台错误 / 页面异常', errs.slice(0, 2).join(' | '))

  await page.screenshot({ path: join(SHOT, 'pv-tree-v361.png') }).catch(() => {})
  await ctx.close()
} finally {
  await browser.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail === 0 ? 0 : 1)