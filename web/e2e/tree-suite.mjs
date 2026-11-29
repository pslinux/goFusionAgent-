// 目录树专项功能测试（新版：树根 / 逐层展开 / 搜索高亮 / 收起 / 最近访问 / 右键）
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const OUT = 'D:\\coding\\融合Agent\\scratch\\tree-shots'
mkdirSync(OUT, { recursive: true })

const results = []
const rec = (n, ok, d = '') => { results.push({ n, ok, d }); console.log(`${ok ? 'PASS' : 'FAIL'}  ${n}${d ? '  — ' + d : ''}`) }

const b = await chromium.launch()
// 授予剪贴板权限：否则 navigator.clipboard 被浏览器拒绝，
// 「复制路径」只能测到失败提示——那样断言永远为真，等于没测。
const ctx = await b.newContext({
  viewport: { width: 1440, height: 900 },
  permissions: ['clipboard-read', 'clipboard-write']
})
await installAuthFetch()
await applyAuthToContext(ctx)
const p = await ctx.newPage()
const errs = []
p.on('pageerror', e => errs.push('pageerror: ' + e.message))
p.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => { localStorage.clear(); localStorage.setItem('fusionagent.onboard.v1', 'done') })
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1500)

// 1) 树根作为标题，不与子项混排
const rootText = await p.locator('.tree-root .root-name').innerText().catch(() => '')
// 子项现在就在树体里（v3.6.0 起「子目录」分组已被真树取代）。
// 根这一行也算 tree-dir，但它就是 rootText 本身，下面的断言自然排除它。
const childNames = await p.locator('[data-testid="tree-body"] [data-testid="tree-dir"] .nm').allTextContents()
rec('树根显示当前目录名', !!rootText, rootText)
rec('子目录列表不含当前目录自身', childNames.length > 0 && !childNames.includes(rootText),
  `children=${childNames.slice(0, 5).join(',')}`)
rec('树根刷新按钮', (await p.locator('[data-testid="tree-root-refresh"]').count()) === 1)
rec('树根有三个按钮（折叠/全部折叠/刷新）', (await p.locator('.tree-root .root-act').count()) === 3)
// 当前目录不得在「已绑定目录」分组里重复出现（同一目录出现两次会让点击看起来无反应）
const boundNames = await p.locator('.tree .bound-item .nm').allTextContents()
rec('当前目录不在「已绑定目录」中重复', !boundNames.includes(rootText), `bound=${boundNames.join(',') || '(空)'}`)

// 2) 逐层展开 / 折叠
const chevCount = await p.locator('.tree .chev-btn').count()
rec('子目录有展开箭头', chevCount > 0, `arrows=${chevCount}`)
if (chevCount) {
  const n0 = await p.locator('.tree .tree-item').count()
  await p.locator('.tree .chev-btn').first().click()
  await p.waitForTimeout(1800)
  const n1 = await p.locator('.tree .tree-item').count()
  rec('展开后出现子项', n1 > n0, `${n0} → ${n1}`)
  // 缩进层级正确
  const indents = await p.evaluate(() =>
    Array.from(document.querySelectorAll('.tree .tree-item')).map(e => parseInt(e.style.paddingLeft) || 8))
  rec('子层有视觉缩进', Math.max(...indents) > Math.min(...indents), `min=${Math.min(...indents)} max=${Math.max(...indents)}`)
  // 折叠恢复
  await p.locator('.tree .chev-btn').first().click()
  await p.waitForTimeout(700)
  const n2 = await p.locator('.tree .tree-item').count()
  rec('折叠后子项收起', n2 === n0, `${n1} → ${n2}`)
}

// 3) 搜索（跨层 + 高亮 + 显示相对路径）
await p.locator('.tree .chev-btn').first().click().catch(() => {})
await p.waitForTimeout(1500)
const someName = childNames[1] || childNames[0] || ''
await p.locator('.search-row .filter').fill(someName)
await p.waitForTimeout(1000)
const hits = await p.locator('.tree .tree-item').count()
rec('搜索命中', hits >= 1, `hits=${hits} kw=${someName}`)
rec('命中词高亮', (await p.locator('.tree .tree-item mark').count()) >= 1)
// 搜索框 Esc 清空
await p.locator('.search-row .filter').press('Escape')
await p.waitForTimeout(500)
rec('Esc 清空搜索', (await p.locator('.search-row .filter').inputValue()) === '')

// 4) 搜索预扫描（能搜到未展开的深层目录）
await p.locator('.search-row .filter').fill('server')
await p.waitForTimeout(2500)
const deepHit = await p.locator('.tree .tree-item .hit-path').allTextContents()
rec('可搜到未展开的深层目录', deepHit.some(t => t.includes('/')), deepHit.slice(0, 3).join(' | '))
await p.screenshot({ path: join(OUT, '30-search-deep.png') })
await p.locator('.search-row .filter').fill('')
await p.waitForTimeout(400)

// 5) 收起 / 展开侧栏 + 状态持久化
await p.locator('.ws-collapse').click()
await p.waitForTimeout(600)
rec('侧栏收起为工具轨', (await p.locator('.rail').count()) === 1)
await p.reload({ waitUntil: 'networkidle' })
await p.waitForTimeout(1500)
rec('收起状态刷新后保持', (await p.locator('.rail').count()) === 1)
await p.locator('.rail-btn').first().click()
await p.waitForTimeout(700)
rec('工具轨可展开回来', (await p.locator('.sidebar').count()) === 1)

// 6) 最近访问
// 明确点两行**目录**（tree-dir）：.tree .tree-item 里还混着「上级目录」行与文件行，
// 用序号取会点到语义不同的东西（早期就因此让「最近访问」恒为 0）。
const dirRows = p.locator('[data-testid="tree-body"] [data-testid="tree-dir"]')
await dirRows.first().click()
await p.waitForTimeout(1200)
await dirRows.nth(1).click()
await p.waitForTimeout(1200)
const recentCount = await p.locator('.recent-item').count()
rec('切换目录后记录最近访问', recentCount >= 1, `recent=${recentCount}`)

// 7) 右键菜单
// 注意：树顶现在有「上级目录」行（也是 .tree-item）。
// 早期用 `.tree-item` 的第一个元素，会点到它——那行的语义是「上跳」，
// 断言「4 项菜单」就会因对象不对而失败（真实回归过）。
// 这里显式排除 .up-item，锚定真实目录项。
const realItems = p.locator('.tree .tree-item:not(.up-item)')
await realItems.first().click({ button: 'right' })
await p.waitForTimeout(500)
const ctxItems = await p.locator('.ctx-item').count()
rec('目录右键菜单完整', ctxItems === 4, `items=${ctxItems}`)
await p.screenshot({ path: join(OUT, '31-ctx.png') })
await p.locator('.ctx-mask').click({ position: { x: 5, y: 5 } }).catch(() => {})
await p.waitForTimeout(400)

// 8) 键盘导航（先回到有子目录的层级，再测方向键）
await p.locator('.icon-btn[title="上级目录"]').click()
await p.waitForTimeout(900)
await p.locator('.icon-btn[title="上级目录"]').click()
await p.waitForTimeout(1000)
await p.locator('.tree').focus()
await p.waitForTimeout(300)
const keyBefore = await p.evaluate(() => document.querySelector('.crumbs')?.getAttribute('title') || '')
await p.keyboard.press('ArrowDown')
await p.waitForTimeout(1200)
const keyAfter = await p.evaluate(() => document.querySelector('.crumbs')?.getAttribute('title') || '')
rec('方向键可切换目录', keyBefore !== keyAfter, `${keyBefore} → ${keyAfter}`)

// 9) 复制路径
const pathBeforeCopy = await p.locator('.crumbs').getAttribute('title')
await p.locator('.copy-btn').click()
await p.waitForTimeout(700)
const toastTxt = (await p.locator('.toast').innerText().catch(() => '')).replace(/\n/g, ' ')
rec('复制路径有成功反馈', /已复制/.test(toastTxt), toastTxt.slice(0, 30))
// 真正校验剪贴板内容，而不是只看提示语
const clip = await p.evaluate(() => navigator.clipboard.readText()).catch(() => '')
rec('剪贴板内容为当前路径', !!clip && clip === pathBeforeCopy, `clip=${JSON.stringify(clip)}`)

// 10) 窄屏
await p.setViewportSize({ width: 1024, height: 700 })
await p.waitForTimeout(700)
rec('1024px 无横向溢出',
  await p.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 2))
await p.screenshot({ path: join(OUT, '32-narrow.png') })

await b.close()
const pass = results.filter(r => r.ok).length
console.log(`\n${pass}/${results.length} 通过；异常 ${errs.length}`)
errs.slice(0, 6).forEach(e => console.log('  ! ' + e.slice(0, 140)))
process.exit(pass === results.length && errs.length === 0 ? 0 : 1)