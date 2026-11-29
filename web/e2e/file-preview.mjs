// 文件预览面板验证（v3.0.0）：
//
// 这一套盯的是「用户说的那句话」——右侧浏览的是**左侧选中的文件**，
// 不是终端输出。旧实现（终端输出预览）已被移除，所以旧脚本整体失效。
//
//   1. 未选文件时给出引导（不是空白面板）
//   2. 点左侧文件 → 右侧显示**该文件**的内容（md / txt）
//   3. markdown 可切「渲染 / 源码」
//   4. csv 渲染成表格（首行加粗、列标 A/B/C）
//   5. 文件内容与磁盘一致（用唯一标记字符串校验，防止「渲染了别的东西」）
//   6. 面板宽度可拖拽 / 一键加宽，且有「适应宽度」字号缩放
//   7. 顶栏开关能隐藏 / 恢复（状态持久化）
//   8. 面板不再显示终端输出（回归护栏）
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { join } from 'node:path'
import { mkdtempSync, writeFileSync, copyFileSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()
const SHOT = join(process.cwd(), 'e2e', 'shots')
let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

// 准备一个「一定是新内容」的目录：用唯一标记，避免命中旧文件或缓存。
const stamp = 'FPV-' + Date.now()
const dir = mkdtempSync(join(tmpdir(), 'fa-filepreview-'))
const mdPath = join(dir, 'note.md')
const txtPath = join(dir, 'plain.txt')
const csvPath = join(dir, 'table.csv')
writeFileSync(mdPath, `# 预览验证 ${stamp}\n\n这是**加粗**段落。\n\n- 列表项 A\n- 列表项 B\n`, 'utf8')
writeFileSync(txtPath, `line-1 ${stamp}\nline-2\nline-3\n`, 'utf8')
writeFileSync(csvPath, `名称,数量\n键盘,7\n鼠标,9\n`, 'utf8')

// office 样本：由 scripts/gen-office-fixtures 生成（内容写在源码里，可审阅）。
const FIXTURES = join(process.cwd(), 'e2e', 'fixtures')
copyFileSync(join(FIXTURES, 'sample.xlsx'), join(dir, 'sample.xlsx'))
copyFileSync(join(FIXTURES, 'sample.docx'), join(dir, 'sample.docx'))
// 图片样本：用仓库里现成的 png（真实文件比构造的边界更有说服力）
const imgSrc = join(process.cwd(), 'e2e', 'shots', 'file-preview.png')
if (existsSync(imgSrc)) copyFileSync(imgSrc, join(dir, 'shot.png'))
// 旧格式：内容随便，验证的是「给不出预览时如何解释」
writeFileSync(join(dir, 'legacy.doc'), 'not-a-real-doc', 'utf8')

// 注意：文件预览默认不限制目录（与面板既有能力一致：目录树本就能浏览任意路径、
// 终端本就能执行任意命令）。所以这里不需要把测试目录写进 config.tree ——
// 早先版本这么做了，结果掩盖了「点上级目录就 403」的真实缺陷。
console.log(`测试目录：${dir}`)

const browser = await chromium.launch()
try {
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 940 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try {
      localStorage.setItem('fusionagent.onboard.v1', 'done')
      localStorage.removeItem('fusionagent.filepreview.width')
      localStorage.removeItem('fusionagent.filepreview.fit')
      localStorage.removeItem('fusionagent.filepreview.view')
      localStorage.removeItem('fusionagent.file.selected')
    } catch (e) {}
  })
  const page = await ctx.newPage()
  page.setDefaultTimeout(8000)
  const errs = []
  page.on('pageerror', e => errs.push(e.message))
  page.on('console', m => { if (m.type() === 'error') errs.push(m.text()) })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.waitForTimeout(600)
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(800)

  console.log('\n== 空态：给出引导，而不是空白 ==')
  ok(await page.locator('.preview').count() === 1, '预览面板默认展开')
  const emptyText = await page.locator('.preview .pv-empty').first().innerText().catch(() => '')
  ok(/右侧显示左侧选中的文件|在左侧目录树里点一个文件/.test(emptyText), '未选文件时给出可行动的引导', emptyText.slice(0, 50))
  ok(await page.locator('.preview .pv-tips li').count() >= 4, '列出支持的类型（用户不用猜哪个能预览）')

  // 切到这个目录（用路径框跳转，比在树里点更稳）
  await page.locator('.path-input').fill(dir)
  await page.locator('.path-input').press('Enter')
  await page.waitForTimeout(1200)

  console.log('\n== 左侧应能看到目录里的文件（v3.6.0 起在树里，不再有独立「文件」分组） ==')
  // v3.6.0：文件与目录同层长在树里，旧的「文件」分组已删除。
  // 断言不能只改成「>= 0」那类永真式 —— 必须锚定真实容器与数量。
  ok(await page.locator('[data-testid="tree-body"] [data-testid="tree-file"]').count() >= 3,
    '树里有目录下的文件')
  ok(await page.locator('.group-head', { hasText: '文件' }).count() === 0,
    '没有独立的「文件」分组（已合并进树）')
  const fileCount = await page.locator('[data-testid="tree-file"]').count()
  ok(fileCount >= 3, `列出目录下的文件（${fileCount} 个）`)
  ok(await page.locator('.file-item', { hasText: 'note.md' }).count() === 1, '列出 note.md')
  ok(await page.locator('.file-item', { hasText: 'table.csv' }).count() === 1, '列出 table.csv')

  console.log('\n== 点文件 → 右侧显示该文件 ==')
  await page.locator('.file-item', { hasText: 'note.md' }).click()
  await page.waitForTimeout(900)
  ok(await page.locator('.preview .pv-sub').innerText() === 'note.md', '标题显示文件名')
  const mdHtml = await page.locator('.preview .pv-md').innerHTML().catch(() => '')
  ok(mdHtml.includes(stamp), '渲染内容来自该文件（唯一标记命中）')
  ok(/<strong>加粗<\/strong>/.test(mdHtml), 'markdown 语法被渲染（**加粗** → strong）')
  ok(/<li>列表项 A<\/li>/.test(mdHtml), '列表被渲染')

  console.log('\n== 渲染 / 源码切换 ==')
  ok(await page.locator('.preview .seg-btn', { hasText: '源码' }).count() === 1, '有「源码」切换')
  await page.locator('.preview .seg-btn', { hasText: '源码' }).click()
  await page.waitForTimeout(500)
  const srcText = await page.locator('.preview .pv-txt').innerText().catch(() => '')
  ok(srcText.includes('# 预览验证'), '源码显示原始 markdown 标记')
  ok(srcText.includes(stamp), '源码内容来自该文件')
  await page.locator('.preview .seg-btn', { hasText: '渲染' }).click()
  await page.waitForTimeout(400)

  console.log('\n== 切到 txt：等宽 pre，不折行 ==')
  await page.locator('.file-item', { hasText: 'plain.txt' }).click()
  await page.waitForTimeout(800)
  const ws = await page.locator('.preview .pv-txt').evaluate(el => getComputedStyle(el).whiteSpace).catch(() => '')
  ok(ws === 'pre', `white-space 应为 pre（实际 ${ws || '无 .pv-txt'}）`)
  const txt = await page.locator('.preview .pv-txt').innerText()
  ok(txt.includes(stamp), 'txt 内容来自该文件')
  // 末尾换行会被 <pre> 渲染成一行空白，所以按 trimEnd 后计数：
  // 这里要验证的是「一行原文 = 一行显示」，不是「末尾空行算不算行」。
  ok(txt.trimEnd().split('\n').length === 3,
    `按行显示（${txt.trimEnd().split('\n').length} 行，期望 3）`)
  ok(await page.locator('.preview .pv-txt').evaluate(el => el.innerText.includes('\n')), '保留真实换行（不是被拼成一行）')
  // 纯文本没有「渲染/源码」切换（本身就是源码，给按钮只会让人困惑）
  ok(await page.locator('.preview .seg-btn').count() === 0, 'txt 不显示渲染/源码切换')

  console.log('\n== csv → 表格 ==')
  await page.locator('.file-item', { hasText: 'table.csv' }).click()
  await page.waitForTimeout(800)
  ok(await page.locator('.preview .pv-table').count() === 1, '渲染成表格')
  const headCells = await page.locator('.preview .pv-table thead th').allInnerTexts()
  ok(headCells.join(',') === 'A,B', `列标为 A/B（实际 ${headCells.join(',')}）`)
  const firstRow = await page.locator('.preview .pv-table tbody tr').first().innerText()
  ok(firstRow.includes('名称') && firstRow.includes('数量'), '首行是表头数据')
  ok(await page.locator('.preview .pv-table td.head').count() === 2, '首行加粗标识')

  console.log('\n== xlsx → 表格（含空单元格不错位） ==')
  await page.locator('.file-item', { hasText: 'sample.xlsx' }).click()
  await page.waitForTimeout(1000)
  ok(await page.locator('.preview .pv-table').count() === 1, 'xlsx 渲染成表格')
  const sheetNote = await page.locator('.preview .pv-note').innerText()
  ok(/销售/.test(sheetNote), `显示工作表名（${sheetNote.slice(0, 40)}）`)
  const xRows = await page.locator('.preview .pv-table tbody tr').count()
  ok(xRows === 3, `行数 3（实际 ${xRows}）`)
  const xRow3 = await page.locator('.preview .pv-table tbody tr').nth(2).innerText()
  // 第 3 行 B 列为空：不能因为空就把 C 列的值提到 B 列
  const cells3 = await page.locator('.preview .pv-table tbody tr').nth(2).locator('td').allInnerTexts()
  ok(cells3.length === 3 && cells3[1] === '' && cells3[2] === '89',
    `空单元格保留占位（实际 ${JSON.stringify(cells3)}）`)

  console.log('\n== docx → 标题 / 段落 / 表格 ==')
  await page.locator('.file-item', { hasText: 'sample.docx' }).click()
  await page.waitForTimeout(1000)
  const docText = await page.locator('.preview .pv-doc').innerText()
  ok(docText.includes('季度报告'), '标题文本命中')
  ok(docText.includes('稳中有升'), '段落文本命中（多个 run 被拼接）')
  ok(await page.locator('.preview .pv-doc h2').count() >= 1, 'Heading1 渲染成标题')
  ok(await page.locator('.preview .pv-doc .pv-table').count() === 1, 'docx 表格渲染')

  console.log('\n== 旧格式 .doc → 说明 + 外部打开 ==')
  await page.locator('.file-item', { hasText: 'legacy.doc' }).click()
  await page.waitForTimeout(800)
  const legacyNote = await page.locator('.preview').innerText()
  ok(/外部打开/.test(legacyNote), '.doc 给出可行动的说明（不是空白/乱码）')
  ok(await page.locator('.preview .btn', { hasText: '外部打开' }).count() === 1, '提供外部打开按钮')

  console.log('\n== 图片 ==')
  const hasImg = existsSync(join(dir, 'shot.png'))
  if (hasImg) {
    await page.locator('.file-item', { hasText: 'shot.png' }).click()
    await page.waitForTimeout(1000)
    ok(await page.locator('.preview .pv-img img').count() === 1, '图片以 <img> 显示')
    const loaded = await page.locator('.preview .pv-img img').evaluate(el => el.complete && el.naturalWidth > 0)
    ok(loaded, '图片真的解码成功（不是破图）')
  } else {
    console.log('  ! 无图片样本，跳过')
  }

  console.log('\n== 宽度可调 + 适应宽度 ==')
  ok(await page.locator('.pv-resizer').count() === 1, '有拖拽条')
  const w0 = await page.locator('.preview').evaluate(el => el.getBoundingClientRect().width)
  ok(Math.abs(w0 - 460) < 10, `默认宽度 460（实际 ${Math.round(w0)}）`)
  await page.locator('.preview .icon-btn[title*="加宽"]').first().click()
  await page.waitForTimeout(400)
  const w1 = await page.locator('.preview').evaluate(el => el.getBoundingClientRect().width)
  ok(w1 > w0 + 100, `一键加宽生效（${Math.round(w0)} → ${Math.round(w1)}）`)
  await page.locator('.preview .icon-btn[title*="恢复默认宽度"]').first().click()
  await page.waitForTimeout(400)
  const w2 = await page.locator('.preview').evaluate(el => el.getBoundingClientRect().width)
  ok(Math.abs(w2 - w0) < 10, `恢复默认（${Math.round(w2)}）`)

  console.log('\n== 收起 / 展开 / 顶栏开关 ==')
  await page.locator('.preview .icon-btn[title="收起预览"]').click()
  await page.waitForTimeout(400)
  ok(await page.locator('.preview.collapsed').count() === 1, '可收起为工具轨')
  await page.locator('.preview .rail-btn').first().click()
  await page.waitForTimeout(400)
  ok(await page.locator('.preview.collapsed').count() === 0, '可再次展开')
  ok(await page.locator('.icon-act', { hasText: '预览' }).count() === 1, '顶栏有「📄 预览」开关')
  await page.locator('.icon-act', { hasText: '预览' }).click()
  await page.waitForTimeout(400)
  ok(await page.locator('.preview').count() === 0, '顶栏开关可隐藏预览')
  await page.locator('.icon-act', { hasText: '预览' }).click()
  await page.waitForTimeout(700)
  ok(await page.locator('.preview').count() === 1, '可再次显示')
  // 重新选中 csv 再断言「重新显示后仍停在同一个文件」——
  // 前面的 office/图片用例把选中项改掉了，这里显式回到一个稳定目标。
  await page.locator('.file-item', { hasText: 'table.csv' }).click()
  await page.waitForTimeout(700)
  await page.locator('.icon-act', { hasText: '预览' }).click()
  await page.waitForTimeout(300)
  await page.locator('.icon-act', { hasText: '预览' }).click()
  await page.waitForTimeout(800)
  ok(await page.locator('.icon-act', { hasText: '预览' }).count() === 1, '顶栏开关仍在')
  ok(await page.locator('.preview .pv-sub').innerText() === 'table.csv', '重新显示后仍停在同一个文件（状态持久化）')
  const stillTable = await page.locator('.preview .pv-table').count()
  ok(stillTable === 1, '内容也恢复为同一个文件的渲染结果')

  console.log('\n== 回归护栏：面板里不该出现终端内容 ==')
  const bodyText = await page.locator('.preview').innerText()
  ok(!/该终端还没有输出|运行中\s*·\s*已退出/.test(bodyText), '不再显示终端输出元信息')
  ok(await page.locator('.preview .seg-btn', { hasText: 'TXT' }).count() === 0, '不再有 MD/TXT 终端预览切换')
  ok(await page.locator('.preview .pv-meta .chip', { hasText: 'CSV' }).count() === 1, '元信息显示文件类型')

  console.log('\n== 外部打开入口 ==')
  ok(await page.locator('.preview .btn', { hasText: '外部打开' }).count() === 1, '有「外部打开」（.doc/.pdf 只能靠它）')

  console.log('\n== 零前端异常 ==')
  ok(errs.length === 0, '无控制台错误 / 页面异常', errs.slice(0, 3).join(' | '))

  await page.screenshot({ path: join(SHOT, 'file-preview.png'), fullPage: false }).catch(() => {})
} finally {
  await browser.close()
}

console.log(`\n结果：${pass} 通过 / ${fail} 失败`)
process.exit(fail ? 1 : 0)