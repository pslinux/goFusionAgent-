// 目录选择弹窗专项测试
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

// 1) 点 ＋ 直接弹出选择器
await p.locator('.ws-add').click()
await p.waitForTimeout(1800)
rec('点＋直接弹出选择器', await p.locator('.fd').isVisible())
rec('选择器有标题', (await p.locator('.fd-title').innerText()) === '选择工作区文件夹',
  await p.locator('.fd-title').innerText())
await p.screenshot({ path: join(OUT, '01-picker-open.png') })

// 2) 列表与快捷位置
const itemCount = await p.locator('.fd-item').count()
rec('目录列表有内容', itemCount > 0, `items=${itemCount}`)
rec('有快捷位置', (await p.locator('.fd-root').count()) >= 1, `roots=${await p.locator('.fd-root').count()}`)
rec('有面包屑', (await p.locator('.fd-crumb').count()) >= 1)
const initPath = await p.locator('.fd-sel-path').innerText()
rec('默认选中当前目录', !!initPath && initPath !== '（请选择文件夹）', initPath)

// 3) 进入子目录（双击）
const firstName = await p.locator('.fd-item:not(.parent) .fd-name').first().innerText()
await p.locator('.fd-item:not(.parent)').first().dblclick()
await p.waitForTimeout(1500)
const afterEnter = await p.locator('.fd-sel-path').innerText()
rec('双击可进入子目录', afterEnter.includes(firstName), `${firstName} → ${afterEnter}`)
await p.screenshot({ path: join(OUT, '02-enter-sub.png') })

// 4) 上级
await p.locator('.fd-tbtn[title="上级目录"]').click()
await p.waitForTimeout(1200)
const afterUp = await p.locator('.fd-sel-path').innerText()
rec('上级按钮可返回', afterUp !== afterEnter, `${afterEnter} → ${afterUp}`)

// 5) 单击选中（不进入）
await p.locator('.fd-item:not(.parent)').first().click()
await p.waitForTimeout(400)
const picked = await p.locator('.fd-sel-path').innerText()
rec('单击可选中', picked.includes(firstName), picked)

// 6) 名称自动填充
const autoName = await p.locator('.fd-ws-name').inputValue()
rec('名称自动取目录名', autoName.length > 0, autoName)

// 7) Esc 关闭
await p.keyboard.press('Escape')
await p.waitForTimeout(600)
rec('Esc 可关闭选择器', (await p.locator('.fd').count()) === 0)

// 8) 重新打开 → 新建文件夹
await p.locator('.ws-add').click()
await p.waitForTimeout(1500)
await p.locator('.fd-tbtn', { hasText: '新建文件夹' }).click()
await p.waitForTimeout(400)
rec('新建文件夹行出现', await p.locator('.fd-mkdir').isVisible())
const dirName = 'e2e-new-' + Date.now().toString(36)
await p.locator('.fd-mkdir-input').fill(dirName)
await p.screenshot({ path: join(OUT, '03-mkdir.png') })
await p.locator('.fd-mkdir .btn', { hasText: '创建' }).click()
await p.waitForTimeout(2000)
const created = await p.locator('.fd-item', { hasText: dirName }).count()
rec('新建文件夹成功', created >= 1, `found=${created}`)
await p.screenshot({ path: join(OUT, '04-mkdir-done.png') })

// 9) 选中新建目录并确定 → 生成工作区
//
// 注意选择器：v2.8 起工作区改成「侧栏顶部平铺列表」（.ws-inline + .ws-row），
// 旧的 .ws-picker 下拉已不在展开态可达（.ws-mask 下拉只有收起态工具轨才能打开）。
// 原脚本一直用 .ws-picker，于是这三条断言**恒为 0 命中**——不是失败，是永远在等一个
// 不存在的元素，直到 innerText 30s 超时把整个套件打成「异常退出」。
// 这里改到真实 DOM 上，并且数量断言改成数 .ws-row（真实工作区行数）。
await p.locator('.fd-item', { hasText: dirName }).first().click()
await p.waitForTimeout(300)
await p.locator('.fd-actions .btn', { hasText: '确定' }).click()
await p.waitForTimeout(2500)
rec('确定后弹窗关闭', (await p.locator('.fd').count()) === 0)
const onName = await p.locator('.ws-inline .ws-row.on .ws-row-name').innerText().catch(() => '')
rec('新工作区已创建并切换', onName === dirName, `ws=${onName}`)
const rowCount = await p.locator('.ws-inline .ws-row').count()
rec('工作区数量增加', rowCount === 2, `rows=${rowCount}`)
await p.screenshot({ path: join(OUT, '05-workspace-added.png') })

// 10) 收起态工具轨的「切换工作区」仍能打开下拉 → 「浏览…」再开选择器
//
// 这条路是 .ws-mask 下拉**唯一还活着**的入口：展开态的 ＋ 直接开选择器，
// 只有 rail 上的 🗂 会走 wsOpen=true。所以这里顺带把它钉住。
await p.locator('.ws-collapse').click()
await p.waitForTimeout(700)
await p.locator('.rail-btn[title="切换工作区"]').click()
await p.waitForTimeout(800)
rec('工具轨可打开工作区下拉', (await p.locator('.ws-menu').count()) === 1)
await p.locator('.ws-menu-add').click()
await p.waitForTimeout(1500)
rec('下拉「浏览…」可打开选择器', await p.locator('.fd').isVisible())
await p.locator('.fd-x').click()
await p.waitForTimeout(500)
rec('× 可关闭', (await p.locator('.fd').count()) === 0)
await p.keyboard.press('Escape').catch(() => {})
await p.locator('.ws-mask').click({ position: { x: 4, y: 4 } }).catch(() => {})
await p.waitForTimeout(400)

// 11) 清理：移除刚建的工作区（悬停出现 ×）
//
// 侧栏此刻已经是展开态：点工具轨的「切换工作区」会**自动展开侧栏**
// （expandAndOpenWs 里 collapsed=false 再开 dropdown）。
// 所以这里不能再去点 .rail-btn —— 它已经不存在了，第一版就是这么超时的。
if (!(await p.locator('.sidebar').count())) {
  await p.locator('.rail-btn').first().click()
  await p.waitForTimeout(800)
}
rec('侧栏此时已展开（无需再点工具轨）', (await p.locator('.sidebar').count()) === 1)
const rowsNow = await p.locator('.ws-inline .ws-row').count()
if (rowsNow >= 2) {
  const last = p.locator('.ws-inline .ws-row').nth(rowsNow - 1)
  await last.hover()
  await p.waitForTimeout(300)
  await last.locator('.ws-row-act').click()
  await p.waitForTimeout(600)
  await p.locator('.dialog .btn.danger', { hasText: '移除' }).click()
  await p.waitForTimeout(1200)
  const left = await p.locator('.ws-inline .ws-row').count()
  rec('可移除新工作区', left === 1, `rows=${left}`)
}

await b.close()
const pass = results.filter(r => r.ok).length
console.log(`\n${pass}/${results.length} 通过；异常 ${errs.length}`)
errs.slice(0, 5).forEach(e => console.log('  ! ' + e.slice(0, 140)))
process.exit(pass === results.length ? 0 : 1)