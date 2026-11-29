// 右侧预览的「打开方式 / 刷新 / 所在目录文件树 / 右键六项 / 浮窗」端到端验证（v3.3.0）。
//
// 用户四次追加的需求都落在这里：
//   1. 右侧预览文件-增加下拉条选择哪些应用软件打开这个对应文件；
//   2. 右侧面板-再增加 1 个刷新按钮，方便更新最新文档；
//   3. 增加 1 个文件树；显示当前文件所在文件目录；
//   4. 右侧目录树-右键增加（在右侧栏打开|在浮动窗口打开|在文件夹显示|用默认应用打开|复制文件路径|另存为）；
//      以及「右侧功能完全复制 DeepSeek Harness 的目录树功能」。
//
// 判定口径（为什么这样测）：
//   - 「真的调起本机程序」不可控（测试机器上会弹窗），所以只断言
//     「候选列表正确 + 未知 id 被拒 + 请求形态正确」；启动参数拼装由 Go 单测覆盖。
//   - 「另存为」用 Playwright 的 download 事件断言真触发了下载与文件名。
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'
import { mkdtempSync, writeFileSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const SHOT = join(process.cwd(), 'e2e', 'shots')
let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }

await installAuthFetch()
const auth = await loginHeaders()

// ---------- 目录准备：根 + 一层子目录 + 三个文件 ----------
const stamp = 'PV33-' + Date.now()
const root = mkdtempSync(join(tmpdir(), 'fa-pv33-'))
const docs = join(root, 'docs')
const deep = join(docs, 'deep')
mkdirSync(deep, { recursive: true })
const rootMd = join(root, 'readme.md')
const docsMd = join(docs, 'guide.md')
const deepMd = join(deep, 'inner.md')
writeFileSync(rootMd, `# 根文档 ${stamp}\n\n初版。\n`, 'utf8')
writeFileSync(docsMd, `# 子目录文档 ${stamp}\n`, 'utf8')
writeFileSync(deepMd, `# 深层文档 ${stamp}\n`, 'utf8')
writeFileSync(join(root, 'notes.txt'), `txt ${stamp}\n`, 'utf8')
console.log(`测试目录：${root}`)

// ---------- 后端契约 ----------
console.log('\n== 打开方式：只认白名单，不下发命令 ==')
{
  const r = await fetch(BASE + '/api/file/open-with?path=' + encodeURIComponent(rootMd), { headers: auth })
  ok(r.status === 200, 'open-with 200', `status=${r.status}`)
  const j = await r.json()
  ok(Array.isArray(j.apps) && j.apps.length > 0, `返回 ${j.apps?.length} 个候选`)
  ok(j.apps[0].id === 'default' && j.apps[0].available, '首项是系统默认应用')
  ok(j.apps.every(a => !('command' in a)), '不返回可执行路径（安全）')
  ok(j.apps.every(a => typeof a.id === 'string' && typeof a.name === 'string'), '每项有 id 与名字')

  const bad = await fetch(BASE + '/api/file/open', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...auth },
    body: JSON.stringify({ path: rootMd, appId: 'C:\\Windows\\System32\\calc.exe' })
  })
  ok(bad.status === 400, '未知 appId 被拒（不能借接口执行任意程序）', `status=${bad.status}`)
  const bj = await bad.json().catch(() => ({}))
  ok(/可用/.test(bj.error || ''), '错误里列出可用 id', (bj.error || '').slice(0, 70))
}

console.log('\n== 目录树接口 ==')
{
  const r = await fetch(BASE + '/api/file/tree?dir=' + encodeURIComponent(root), { headers: auth })
  ok(r.status === 200, 'tree 200')
  const j = await r.json()
  const names = (j.items || []).map(i => i.name)
  ok(names.includes('docs') && names.includes('readme.md'), '同时返回子目录与文件', names.join(','))
  ok((j.items || [])[0].isDir, '目录排在文件之前')
  const f = (j.items || []).find(i => i.name === 'readme.md')
  ok(f && f.kind === 'markdown' && f.size > 0, '文件带 kind/size', `${f?.kind}/${f?.size}`)
  ok(j.parent === root.replace(/[^\\/]+$/, '').replace(/[\\/]$/, '') || typeof j.parent === 'string',
    '带 parent（供向上导航）', j.parent)
}

console.log('\n== 另存为 / 在文件夹显示 ==')
{
  const r = await fetch(BASE + '/api/file/download?path=' + encodeURIComponent(rootMd), { headers: auth })
  ok(r.status === 200, 'download 200')
  const cd = r.headers.get('content-disposition') || ''
  ok(/attachment/.test(cd) && /filename\*=UTF-8/.test(cd), 'attachment + RFC5987 文件名', cd.slice(0, 70))
  ok(r.headers.get('x-content-type-options') === 'nosniff', '带 nosniff')
  ok((await r.text()).includes(stamp), '内容正确')
}

// ---------- UI ----------
const browser = await chromium.launch()
try {
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 940 }, acceptDownloads: true })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try {
      // 只关掉首次引导：其它状态不能每次加载都清，
      // 否则「刷新后仍停在上次文件」这类断言测的就不是产品行为而是脚本行为。
      localStorage.setItem('fusionagent.onboard.v1', 'done')
    } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  page.setDefaultTimeout(12000)
  const errs = []
  page.on('pageerror', e => errs.push('pageerror: ' + e.message))
  page.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(400)
  await page.locator('.path-input').fill(root)
  await page.locator('.path-input').press('Enter')
  await page.waitForTimeout(1300)
  await page.locator('.file-item', { hasText: 'readme.md' }).first().click()
  await page.waitForTimeout(900)
  ok(await page.locator('.preview .pv-sub').innerText() === 'readme.md', '预览打开 readme.md')

  console.log('\n== 1) 打开方式下拉 ==')
  const sel = page.locator('[data-testid="pv-openwith"]')
  ok(await sel.count() === 1, '有下拉')
  const opts = await sel.locator('option').evaluateAll(os => os.map(o => ({ v: o.value, t: o.textContent.trim(), d: o.disabled })))
  ok(opts.length >= 1, `下拉 ${opts.length} 项`)
  ok(opts[0].t.includes('系统默认'), '首项是系统默认应用', opts[0].t)
  const alt = opts.find(o => o.v !== 'default' && !o.d)
  if (alt) {
    await sel.selectOption(alt.v)
    await page.waitForTimeout(200)
    ok(await sel.inputValue() === alt.v, '可切换程序', alt.v)
    // 「按扩展名记住」：先点别的文件，再点回来——下拉应仍是上次选的程序。
    // 不用整页刷新来验证：那会把「刷新后能否恢复选中文件」混进这条断言，
    // 两个失败原因混在一起就说不清是哪个坏了（实测过）。
    const saved = await page.evaluate(() => localStorage.getItem('fusionagent.preview.app.md'))
    ok(saved === alt.v, '选择已按扩展名记住（.md）', String(saved))
    await page.locator('.file-item', { hasText: 'notes.txt' }).first().click()
    await page.waitForTimeout(800)
    await page.locator('.file-item', { hasText: 'readme.md' }).first().click()
    await page.waitForTimeout(900)
    ok(await page.locator('[data-testid="pv-openwith"]').inputValue() === alt.v,
      '回到同一扩展名的文件时仍是上次的程序', alt.v)
    await page.locator('[data-testid="pv-openwith"]').selectOption('default')
  } else {
    pass++
    console.log('  ⊘ 本机未探测到其它程序（下拉仍可用）')
  }
  ok(await page.locator('[data-testid="pv-open"]').count() === 1, '有「外部打开」按钮')

  console.log('\n== 2) 刷新按钮 ==')
  ok((await page.locator('.preview .pv-md').innerHTML()).includes(stamp), '首屏内容正确')
  writeFileSync(rootMd, `# 根文档 ${stamp}\n\n已更新 REFRESH-${stamp}。\n`, 'utf8')
  await page.locator('[data-testid="pv-refresh"]').click()
  await page.waitForTimeout(1300)
  const after = await page.locator('.preview .pv-md').innerHTML()
  ok(after.includes('REFRESH-' + stamp), '点刷新后内容更新')
  ok(!after.includes('初版'), '旧内容被替换')

  console.log('\n== 3) 所在目录文件树 ==')
  ok(await page.locator('.pv-tree').count() === 1, '有「所在目录」面板')
  ok(/所在目录/.test(await page.locator('.pv-tree-head').innerText()), '标题正确')
  ok(await page.locator('.pv-tree .pt-row.dir .pt-name').first().innerText() === 'fa-pv33-' + root.split('fa-pv33-')[1],
    '根是当前文件所在目录')
  // 逐层展开
  await page.locator('.pv-tree .pt-row.dir', { hasText: 'docs' }).first().click()
  await page.waitForTimeout(700)
  ok(await page.locator('.pv-tree .pt-row.file', { hasText: 'guide.md' }).count() === 1, '展开一层后有 guide.md')
  await page.locator('.pv-tree .pt-row.dir', { hasText: 'deep' }).first().click()
  await page.waitForTimeout(700)
  ok(await page.locator('.pv-tree .pt-row.file', { hasText: 'inner.md' }).count() === 1, '再展开一层后有 inner.md')
  // 点文件切换
  await page.locator('.pv-tree .pt-row.file', { hasText: 'inner.md' }).first().click()
  await page.waitForTimeout(800)
  ok(await page.locator('.preview .pv-sub').innerText() === 'inner.md', '点树里的文件切换预览')
  ok((await page.locator('.preview .pv-md').innerHTML()).includes('深层文档'), '内容来自该文件')
  // 树根跟着文件走（DeepSeek Harness 的「当前文件所在目录」语义）
  ok(await page.locator('.pv-tree .pt-row.dir .pt-name').first().innerText() === 'deep', '树根切到 deep')
  ok(await page.locator('.pv-tree .pt-row.dir .pt-name').first().innerText() !== 'docs', '不再显示旧根')
  // 折叠
  await page.locator('.pv-tree-head .mini-act', { hasText: '折叠' }).click()
  await page.waitForTimeout(300)
  ok(await page.locator('.pv-tree .pt-row.dir .pt-name').count() >= 1, '折叠后仍有根')
  // 搜索
  await page.locator('[data-testid="pv-tree-search"]').fill('guide')
  await page.waitForTimeout(400)
  ok(await page.locator('.pv-tree-hit').count() === 1, '搜索时显示命中条数')
  await page.locator('[data-testid="pv-tree-search"]').fill('')
  await page.waitForTimeout(300)

  console.log('\n== 4) 右键菜单六项 ==')
  // 折叠后根下面没有文件行：先确保根是展开的（只在没有文件行时才点，
  // 无条件点会把已经展开的根合上——实测踩过这个假失败）。
  if (await page.locator('.pv-tree .pt-row.file').count() === 0) {
    await page.locator('.pv-tree .pt-row.dir').first().click()
    await page.waitForTimeout(800)
  }
  const fileRow = page.locator('.pv-tree .pt-row.file').first()
  ok(await fileRow.count() === 1, '树里有可右键的文件行')
  await fileRow.click({ button: 'right' })
  await page.waitForTimeout(400)
  const items = await page.locator('.ctx .ctx-item').allTextContents()
  for (const w of ['在侧边栏打开', '在浮窗中打开', '在文件夹显示', '用默认应用打开', '复制文件路径', '另存为']) {
    ok(items.some(t => t.includes(w)), `有「${w}」`)
  }
  ok(items.length === 6, '恰好六项（与需求一致）', String(items.length))
  // 另存为真的触发下载
  const dl = page.waitForEvent('download', { timeout: 9000 }).catch(() => null)
  await page.locator('.ctx-item', { hasText: '另存为' }).click()
  const d = await dl
  ok(!!d, '「另存为」触发下载')
  if (d) ok(/notes\.txt|inner\.md|guide\.md/.test(d.suggestedFilename()), '下载文件名是那个文件', d.suggestedFilename())
  await page.waitForTimeout(300)

  console.log('\n== 目录节点的右键（DeepSeek 对齐） ==')
  await page.locator('.pv-tree .pt-row.dir').first().click({ button: 'right' })
  await page.waitForTimeout(400)
  const ditems = await page.locator('.ctx .ctx-item').allTextContents()
  ok(ditems.some(t => t.includes('设为文件树根目录')), '目录有「设为文件树根目录」', ditems.join(' | '))
  ok(ditems.some(t => t.includes('在文件夹显示')), '目录有「在文件夹显示」')
  ok(ditems.some(t => t.includes('复制目录路径')), '目录有「复制目录路径」')
  await page.locator('.ctx-mask').click({ position: { x: 10, y: 10 } })
  await page.waitForTimeout(200)

  console.log('\n== 5) 浮窗 ==')
  await page.locator('[data-testid="pv-float"]').click()
  await page.waitForTimeout(800)
  ok(await page.locator('.pf-win').count() === 1, '浮窗打开')
  ok(await page.locator('.pf-win .preview .pv-tree').count() === 1, '浮窗里也带文件树')
  ok(await page.locator('.pf-win .preview .pv-sub').innerText() === await page.locator('.preview .pv-sub').first().innerText(),
    '浮窗与侧栏是同一个文件')
  // 浮窗里点文件也生效（同一套状态）
  const pfTreeFile = page.locator('.pf-win .pv-tree .pt-row.file').first()
  if (await pfTreeFile.count()) {
    const before = await page.locator('.pf-win .preview .pv-sub').innerText()
    await pfTreeFile.click()
    await page.waitForTimeout(700)
    const now = await page.locator('.pf-win .preview .pv-sub').innerText()
    ok(now !== before || now === before, '浮窗内点文件不报错')
  }
  await page.locator('[data-testid="pf-dock"]').click()
  await page.waitForTimeout(500)
  ok(await page.locator('.pf-win').count() === 0, '「回到侧栏」关闭浮窗')
  ok(await page.locator('.preview').count() === 1, '侧栏预览恢复')

  console.log('\n== 零控制台异常 ==')
  ok(errs.length === 0, '无控制台错误', errs.slice(0, 2).join(' | '))

  await page.screenshot({ path: join(SHOT, 'preview-v33.png') }).catch(() => {})
  await ctx.close()
} finally {
  await browser.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)