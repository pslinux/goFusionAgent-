// 工作区功能专项测试（v3.0.0 对齐版）
//
// 这一版把断言对齐到**当前真实 UI**：v2.8 起工作区从「下拉选择器（.ws-picker）」
// 改为「侧栏顶部平铺列表（.ws-inline + .ws-row）」。旧脚本仍在找 .ws-picker，
// 于是从 v2.8 起就 100% 超时失败——测试在测不存在的东西，长期假红。
//
// 覆盖：
//   1. 首次进入自动生成工作区 / 平铺可见 / 高亮当前
//   2. ＋ 打开可视化目录选择器，路径直达并添加
//   3. 添加后自动切换（标题跟着变）
//   4. 平铺列表可点击切换回原工作区
//   5. 刷新后工作区列表与当前项保持
//   6. 重复添加被拒绝（列表长度不变）
//   7. 非法目录被拒绝并提示
//   8. 移除需确认，移除后列表缩短
//   9. 收起态工具轨保留工作区入口
//  10. 1024px 无横向溢出
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const OUT = join(process.cwd(), 'e2e', 'shots')
mkdirSync(OUT, { recursive: true })

const results = []
const rec = (n, ok, d = '') => { results.push({ n, ok, d }); console.log(`${ok ? 'PASS' : 'FAIL'}  ${n}${d ? '  — ' + d : ''}`) }

const WS_KEY = 'fusionagent.workspaces.v1'
const wsList = (page) => page.evaluate((k) => JSON.parse(localStorage.getItem(k) || '[]'), WS_KEY)

// 目标目录：仓库根下的 docs（一定存在）
const ROOT = process.cwd().replace(/[\\/]web$/, '')
const target = join(ROOT, 'docs')

const b = await chromium.launch()
try {
  const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
  await installAuthFetch()
  await applyAuthToContext(ctx)
  const p = await ctx.newPage()
  p.setDefaultTimeout(10000)
  const errs = []
  p.on('pageerror', e => errs.push('pageerror: ' + e.message))
  p.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

  await p.goto(BASE, { waitUntil: 'domcontentloaded' })
  await p.evaluate(() => { localStorage.clear(); localStorage.setItem('fusionagent.onboard.v1', 'done') })
  await p.goto(BASE, { waitUntil: 'networkidle' })
  await p.waitForTimeout(1600)

  // 1) 首次进入：自动生成工作区，平铺可见
  const rows0 = await p.locator('.ws-inline .ws-row').count()
  rec('首次进入自动生成工作区', rows0 >= 1, `rows=${rows0}`)
  rec('工作区平铺可见（不依赖下拉）', rows0 >= 1)
  rec('当前工作区高亮', (await p.locator('.ws-inline .ws-row.on').count()) === 1)
  rec('有 ＋ 添加工作区按钮', (await p.locator('.ws-inline .ws-add').count()) === 1)
  await p.screenshot({ path: join(OUT, 'ws-01-initial.png') })

  // 2) 添加工作区：点＋ → 可视化选择器 → 路径直达
  //
  // 注意：v4.1.6 起「新增工作区」只剩这一条入口。旧的「下拉里手输路径 /
  // 常用位置快捷点选」已并入选择器内部（它本来就有路径框和快捷位置），
  // 外面再留一套会让同一件事有两种做法。
  await p.locator('.ws-inline .ws-add').click()
  await p.waitForTimeout(900)
  rec('点＋弹出目录选择器', await p.locator('.fd').isVisible())

  await p.locator('.fd-path').fill(target)
  await p.locator('.fd-path').press('Enter')
  await p.waitForTimeout(1200)
  const selPath = await p.locator('.fd-sel-path').innerText().catch(() => '')
  rec('弹窗内可输入路径直达', selPath.includes('docs'), selPath)

  await p.locator('.fd-ws-name').fill('文档工作区')
  await p.locator('.fd-actions .btn', { hasText: '确定' }).click()
  await p.waitForTimeout(2000)

  const after = await wsList(p)
  rec('已写入 localStorage', after.length === 2, `len=${after.length}`)
  const rowNames = await p.locator('.ws-inline .ws-row .ws-row-name').allInnerTexts()
  rec('添加后平铺列表出现新工作区', rowNames.includes('文档工作区'), rowNames.join(' / '))
  const onName = await p.locator('.ws-inline .ws-row.on .ws-row-name').innerText().catch(() => '')
  rec('添加后自动切换到新工作区', onName === '文档工作区', `now=${onName}`)
  const crumb = await p.locator('.crumbs').getAttribute('title').catch(() => '')
  rec('当前目录变为工作区路径', (crumb || '').includes('docs'), crumb)
  await p.screenshot({ path: join(OUT, 'ws-02-added.png') })

  // 3) 切回原工作区
  await p.locator('.ws-inline .ws-row').first().click()
  await p.waitForTimeout(1500)
  const onName2 = await p.locator('.ws-inline .ws-row.on .ws-row-name').innerText().catch(() => '')
  rec('可切回原工作区', onName2 !== '文档工作区', `now=${onName2}`)

  // 4) 刷新后保持
  await p.reload({ waitUntil: 'networkidle' })
  await p.waitForTimeout(1600)
  rec('刷新后工作区数量保持', (await wsList(p)).length === 2, `len=${(await wsList(p)).length}`)
  const onReload = await p.locator('.ws-inline .ws-row.on .ws-row-name').innerText().catch(() => '')
  rec('刷新后保持当前工作区', onReload === onName2, `${onReload}`)
  await p.screenshot({ path: join(OUT, 'ws-03-reload.png') })

  // 5) 重复添加同一目录：选择器确定后不新增工作区
  //
  // 语义变了：旧版是「拒绝 + 提示已在列表中」，现在是「直接切过去」。
  // 用户点＋选了已在列表里的目录，意图就是「我要用它」——报错等于让他多点一次。
  await p.locator('.ws-inline .ws-add').click()
  await p.waitForTimeout(800)
  await p.locator('.fd-path').fill(target)
  await p.locator('.fd-path').press('Enter')
  await p.waitForTimeout(1000)
  await p.locator('.fd-actions .btn', { hasText: '确定' }).click()
  await p.waitForTimeout(1500)
  rec('重复添加不新增工作区', (await wsList(p)).length === 2, `len=${(await wsList(p)).length}`)
  const onDup = await p.locator('.ws-inline .ws-row.on .ws-row-name').innerText().catch(() => '')
  rec('重复添加后直接切到已有工作区', onDup === '文档工作区', `now=${onDup}`)

  // 6) 非法目录应给出错误
  await p.locator('.ws-inline .ws-add').click()
  await p.waitForTimeout(800)
  await p.locator('.fd-path').fill('Z:\\no-such-workspace-xyz')
  await p.locator('.fd-path').press('Enter')
  await p.waitForTimeout(1600)
  const fdErr = await p.locator('.fd-err').first().innerText().catch(() => '')
  rec('非法目录被拒绝并提示', /失败|不存在|错误|无法/.test(fdErr), fdErr.replace(/\n/g, ' ').slice(0, 40))
  await p.locator('.fd-x').click().catch(() => {})
  await p.waitForTimeout(400)

  // 7) 移除工作区（悬停出现 ×）
  const rows1 = await p.locator('.ws-inline .ws-row').count()
  await p.locator('.ws-inline .ws-row').nth(rows1 - 1).hover()
  await p.waitForTimeout(300)
  await p.locator('.ws-inline .ws-row').nth(rows1 - 1).locator('.ws-row-act').click()
  await p.waitForTimeout(700)
  rec('移除前弹确认框', (await p.locator('.dialog').count()) >= 1)
  await p.locator('.dialog .btn.danger', { hasText: '移除' }).click()
  await p.waitForTimeout(1200)
  rec('移除后只剩 1 个工作区', (await wsList(p)).length === 1, `len=${(await wsList(p)).length}`)
  await p.screenshot({ path: join(OUT, 'ws-04-removed.png') })

  // 8) 收起态工具轨保留工作区入口
  await p.locator('.ws-collapse').click()
  await p.waitForTimeout(600)
  rec('收起后进入工具轨', (await p.locator('.rail').count()) === 1)
  rec('工具轨有工作区入口', (await p.locator('.rail-btn[title="切换工作区"]').count()) === 1)
  await p.locator('.rail-btn[title="切换工作区"]').click()
  await p.waitForTimeout(900)
  rec('从工具轨可展开工作区', (await p.locator('.ws-inline').count()) === 1)

  // 9) 窄屏不溢出
  await p.setViewportSize({ width: 1024, height: 700 })
  await p.waitForTimeout(700)
  rec('1024px 无横向溢出',
    await p.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 2))
  await p.screenshot({ path: join(OUT, 'ws-05-narrow.png') })

  const pass = results.filter(r => r.ok).length
  // 400 来自「非法目录被拒绝」这一预期用例，不算缺陷
  const realErrs = errs.filter(e => !/400|Bad Request|Failed to load resource/.test(e))
  console.log(`\n${pass}/${results.length} 通过；非预期异常 ${realErrs.length}`)
  realErrs.slice(0, 5).forEach(e => console.log('  ! ' + e.slice(0, 140)))
  process.exitCode = pass === results.length && realErrs.length === 0 ? 0 : 1
} finally {
  await b.close()
}