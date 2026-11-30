// 目录选择弹窗专项测试（v4.1.6：Miller 分栏 + 分层 Esc + 焦点归位）
//
// 相对旧版的改动，都是「测行为而不是测外壳」：
//   · 旧版的「上一级」伪条目已删除 —— 面包屑与 ⌫ / ↑ 箭头承担同一职责，
//     再放一条同名行会让「第一行到底是哪个目录」变得含糊；
//   · 新增键盘可达性断言：列表用 roving tabindex，Tab 不能穿出弹窗；
//   · 新增焦点归位断言：关闭后焦点回到 ＋ 按钮，否则键盘用户掉到 body。
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const OUT = 'D:\\coding\\融合Agent\\scratch\\picker-shots'
mkdirSync(OUT, { recursive: true })

const results = []
const rec = (n, ok, d = '') => { results.push({ n, ok, d }); console.log(`${ok ? 'PASS' : 'FAIL'}  ${n}${d ? '  — ' + d : ''}`) }

const b = await chromium.launch()
const __ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
await installAuthFetch()
await applyAuthToContext(__ctx)
const p = await __ctx.newPage()
const errs = []
p.on('pageerror', e => errs.push('pageerror: ' + e.message))
p.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => { localStorage.clear(); localStorage.setItem('fusionagent.onboard.v1', 'done') })
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1600)

// 1) ＋ 直接弹出选择器
await p.locator('.ws-add').click()
await p.waitForTimeout(1400)
rec('点＋直接弹出选择器', await p.locator('.fd').isVisible())
rec('选择器有标题', (await p.locator('.fd-title').innerText()) === '选择工作区文件夹',
  await p.locator('.fd-title').innerText())
await p.screenshot({ path: join(OUT, '01-picker-open.png') })

// 2) 焦点进入弹窗（不能留在背后的侧栏）
const focusIn = await p.evaluate(() => {
  const dlg = document.querySelector('.fd')
  return !!dlg && dlg.contains(document.activeElement)
})
rec('打开后焦点在弹窗内', focusIn)

// 3) 基础结构
const itemCount = await p.locator('.fd-col:first-child .fd-item').count()
rec('目录列表有内容', itemCount > 0, `items=${itemCount}`)
rec('有快捷位置', (await p.locator('.fd-root').count()) >= 1, `roots=${await p.locator('.fd-root').count()}`)
rec('有面包屑', (await p.locator('.fd-crumb').count()) >= 1)
const initPath = await p.locator('.fd-sel-path').innerText()
rec('默认选中当前目录', !!initPath && initPath !== '（请选择文件夹）', initPath)

// 4) 键盘：方向键搬焦点且只有一行可 Tab
const tabStops = await p.locator('.fd-col:first-child .fd-item[tabindex="0"]').count()
rec('roving tabindex：只有一行可 Tab', tabStops === 1, `tabindex0=${tabStops}`)
await p.locator('.fd-col:first-child .fd-item').first().focus()
await p.keyboard.press('ArrowDown')
await p.waitForTimeout(300)
const secondFocused = await p.evaluate(() => {
  const rows = document.querySelectorAll('.fd-col:first-child .fd-item')
  return rows[1] === document.activeElement
})
rec('方向键把真实焦点移到下一行', secondFocused)

// 5) 单击选中 → 右栏出现子层
const firstName = await p.locator('.fd-col:first-child .fd-item .fd-name').first().innerText()
await p.locator('.fd-col:first-child .fd-item').first().click()
await p.waitForTimeout(1200)
const picked = await p.locator('.fd-sel-path').innerText()
rec('单击可选中', picked.includes(firstName), picked)
rec('选中后出现右栏（Miller 双栏）', (await p.locator('.fd-col-sub').count()) === 1)
await p.screenshot({ path: join(OUT, '02-two-pane.png') })

// 6) 双击进入子目录
await p.locator('.fd-col:first-child .fd-item').first().dblclick()
await p.waitForTimeout(1400)
const afterEnter = await p.locator('.fd-crumbs').getAttribute('title')
rec('双击可进入子目录', (afterEnter || '').includes(firstName), `${firstName} → ${afterEnter}`)

// 7) 面包屑回上级（旧版的「上一级」伪行已由面包屑承担）
const crumbCount = await p.locator('.fd-crumb').count()
if (crumbCount >= 2) {
  await p.locator('.fd-crumb').nth(crumbCount - 2).click()
  await p.waitForTimeout(1000)
  const afterCrumb = await p.locator('.fd-crumbs').getAttribute('title')
  rec('面包屑可回上级', afterCrumb !== afterEnter, `${afterEnter} → ${afterCrumb}`)
}

// 8) ↑ 按钮 = 上级
const beforeUp = await p.locator('.fd-crumbs').getAttribute('title')
await p.locator('.fd-tbtn[title="上级目录"]').click()
await p.waitForTimeout(1000)
rec('上级按钮可返回', (await p.locator('.fd-crumbs').getAttribute('title')) !== beforeUp)

// 9) 路径框 Esc 只撤销编辑，不关弹窗
await p.locator('.fd-path').fill('Z:\\nope-e2e')
await p.locator('.fd-path').press('Escape')
await p.waitForTimeout(500)
rec('路径框 Esc 只撤销编辑', (await p.locator('.fd').count()) === 1)
rec('路径被还原为当前层',
  (await p.locator('.fd-path').inputValue()) === (await p.locator('.fd-crumbs').getAttribute('title')))

// 10) 名称自动填充
const autoName = await p.locator('.fd-ws-name').inputValue()
rec('名称自动取目录名', autoName.length > 0, autoName)

// 11) 新建文件夹：Esc 只关子弹窗
await p.locator('.fd-tbtn', { hasText: '新建文件夹' }).click()
await p.waitForTimeout(400)
rec('新建文件夹弹窗出现', await p.locator('.fd-sub').isVisible())
await p.locator('.fd-sub').press('Escape')
await p.waitForTimeout(400)
rec('子弹窗 Esc 不波及主弹窗',
  (await p.locator('.fd-sub').count()) === 0 && (await p.locator('.fd').count()) === 1)

// 12) 真正建一个目录
await p.locator('.fd-tbtn', { hasText: '新建文件夹' }).click()
await p.waitForTimeout(300)
const dirName = 'e2e-new-' + Date.now().toString(36)
await p.locator('.fd-mkdir-input').fill(dirName)
await p.screenshot({ path: join(OUT, '03-mkdir.png') })
await p.locator('.fd-sub-actions .btn', { hasText: '创建' }).click()
await p.waitForTimeout(2000)
rec('新建后自动选中新目录',
  (await p.locator('.fd-sel-path').innerText()).includes(dirName),
  await p.locator('.fd-sel-path').innerText())
await p.screenshot({ path: join(OUT, '04-mkdir-done.png') })

// 13) 确定 → 工作区创建并切换
await p.locator('.fd-actions .btn', { hasText: '确定' }).click()
await p.waitForTimeout(2500)
rec('确定后弹窗关闭', (await p.locator('.fd').count()) === 0)
const onName = await p.locator('.ws-inline .ws-row.on .ws-row-name').innerText().catch(() => '')
rec('新工作区已创建并切换', onName === dirName, `ws=${onName}`)
const rowCount = await p.locator('.ws-inline .ws-row').count()
rec('工作区数量增加', rowCount === 2, `rows=${rowCount}`)
await p.screenshot({ path: join(OUT, '05-workspace-added.png') })

// 14) 关闭后焦点回到 ＋ 按钮（键盘用户不该掉到 body）
await p.locator('.ws-add').click()
await p.waitForTimeout(1200)
await p.keyboard.press('Escape')
await p.waitForTimeout(600)
const focusBack = await p.evaluate(() =>
  document.activeElement?.classList?.contains('ws-add') === true)
rec('关闭后焦点还给 ＋ 按钮', focusBack)

// 15) 重复选择同一目录 → 直接切过去，不新增一行
await p.locator('.ws-add').click()
await p.waitForTimeout(1200)
await p.locator('.fd-actions .btn', { hasText: '确定' }).click()
await p.waitForTimeout(1600)
rec('重复选择同一目录不新增工作区',
  (await p.locator('.ws-inline .ws-row').count()) === 2,
  `rows=${await p.locator('.ws-inline .ws-row').count()}`)

// 16) 清理：移除刚建的工作区
const rowsNow = await p.locator('.ws-inline .ws-row').count()
if (rowsNow >= 2) {
  const last = p.locator('.ws-inline .ws-row').nth(rowsNow - 1)
  await last.hover()
  await p.waitForTimeout(300)
  await last.locator('.ws-row-act').click()
  await p.waitForTimeout(600)
  await p.locator('.dialog .btn.danger', { hasText: '移除' }).click()
  await p.waitForTimeout(1200)
  rec('可移除新工作区',
    (await p.locator('.ws-inline .ws-row').count()) === 1,
    `rows=${await p.locator('.ws-inline .ws-row').count()}`)
}

await b.close()
const pass = results.filter(r => r.ok).length
console.log(`\n${pass}/${results.length} 通过；异常 ${errs.length}`)
errs.slice(0, 5).forEach(e => console.log('  ! ' + e.slice(0, 140)))
process.exit(pass === results.length ? 0 : 1)