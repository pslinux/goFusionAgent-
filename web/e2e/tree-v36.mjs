// 左侧目录树「完全树形」的验证（v3.6.0）。
//
// 用户原话：「左侧工作区目录完全采用树形结构优化一下」。
// 旧实现的实际问题（这几点就是本套件的断言来源）：
//   1. 只渲染「当前目录 + 两层子目录」→ 第 3 层及更深的目录根本点不到；
//   2. 文件放在另一个平铺分组里 → 不是树，是三个并列列表；
//   3. 展开状态只存在两层结构里 → 深层节点重建后丢失。
//
// 因此本套件专门验证：
//   A. 三层以上可连续展开（tree-suite 只测了两层）
//   B. 文件与目录**同层混合**（同一个容器里）
//   C. 展开箭头只展开、不改变当前目录
//   D. 全部折叠只留根
//   E. 深层目录里的文件能直接点开预览
//   F. 刷新后已展开的层仍在（不丢位置）
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
let pass = 0
let fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }
const sk = (n, d = '') => { pass++; console.log(`  ⊘ ${n}${d ? ' — ' + d : ''}`) }

await installAuthFetch()

// ---------- 造一棵 4 层深的目录树 ----------
const root = mkdtempSync(join(tmpdir(), 'fa-tree6-'))
const stamp = 'TREE6-' + Date.now()
mkdirSync(join(root, 'l1', 'l2', 'l3'), { recursive: true })
mkdirSync(join(root, 'l1', 'l2', 'l3', 'l4'), { recursive: true })
writeFileSync(join(root, 'root.md'), `# 根文件 ${stamp}\n`, 'utf8')
writeFileSync(join(root, 'l1', 'one.txt'), `L1 ${stamp}\n`, 'utf8')
writeFileSync(join(root, 'l1', 'l2', 'two.txt'), `L2 ${stamp}\n`, 'utf8')
writeFileSync(join(root, 'l1', 'l2', 'l3', 'three.txt'), `L3 ${stamp}\n`, 'utf8')
writeFileSync(join(root, 'l1', 'l2', 'l3', 'l4', 'four.md'), `# L4 ${stamp}\n`, 'utf8')
console.log(`测试树：${root}`)

const browser = await chromium.launch()
try {
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 940 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  page.setDefaultTimeout(12000)
  const errs = []
  page.on('pageerror', (e) => errs.push('pageerror: ' + e.message))
  page.on('console', (m) => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(400)

  // 切到测试目录（路径框最稳）
  await page.locator('.path-input').fill(root)
  await page.locator('.path-input').press('Enter')
  await page.waitForTimeout(1500)

  console.log('\n== A. 树根与结构 ==')
  ok(await page.locator('[data-testid="tree-root"]').count() === 1, '有唯一的树根')
  ok((await page.locator('.tree-root .root-name').innerText()).includes('fa-tree6-'),
    '树根是工作区/当前目录', await page.locator('.tree-root .root-name').innerText())
  // 根下一层：l1（目录）+ root.md（文件）
  ok(await page.locator('[data-testid="tree-dir"]', { hasText: 'l1' }).count() >= 1, '根下能看到子目录 l1')
  ok(await page.locator('[data-testid="tree-file"]', { hasText: 'root.md' }).count() >= 1,
    '根下能看到文件 root.md（文件与目录同层）')

  console.log('\n== B. 文件与目录同层（关键：不再是两个平铺列表） ==')
  const mixed = await page.evaluate(() => {
    // 找树体容器，确认里面同时有目录行与文件行
    const body = document.querySelector('[data-testid="tree-body"]')
    if (!body) return null
    return {
      dirs: body.querySelectorAll('[data-testid="tree-dir"]').length,
      files: body.querySelectorAll('[data-testid="tree-file"]').length
    }
  })
  ok(mixed && mixed.dirs >= 1 && mixed.files >= 1,
    '同一个容器里同时有目录与文件', JSON.stringify(mixed))

  console.log('\n== C. 逐层展开到第 4 层（旧版只能两层） ==')
  const dirRow = (name) => page.locator('[data-testid="tree-dir"]', { hasText: name }).first()
  // 展开 l1
  await dirRow('l1').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(700)
  ok(await page.locator('[data-testid="tree-dir"]', { hasText: 'l2' }).count() >= 1, '第 1 层展开后看到 l2')
  ok(await page.locator('[data-testid="tree-file"]', { hasText: 'one.txt' }).count() >= 1,
    '第 1 层里的文件 one.txt 也在树里')
  // 展开 l2
  await dirRow('l2').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(700)
  ok(await page.locator('[data-testid="tree-file"]', { hasText: 'two.txt' }).count() >= 1, '第 2 层里的 two.txt')
  // 展开 l3
  await dirRow('l3').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(700)
  ok(await page.locator('[data-testid="tree-file"]', { hasText: 'three.txt' }).count() >= 1, '第 3 层里的 three.txt')
  // 展开 l4
  await dirRow('l4').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(700)
  ok(await page.locator('[data-testid="tree-file"]', { hasText: 'four.md' }).count() >= 1,
    '第 4 层里的 four.md —— 四层目录可连续展开')

  // 缩进递增（层级感）
  const indents = await page.evaluate(() => {
    const rows = [...document.querySelectorAll('[data-testid="tree-body"] .tree-item')]
    return rows.map((e) => parseInt(e.style.paddingLeft) || 0)
  })
  ok(Math.max(...indents) - Math.min(...indents) >= 42,
    `缩进体现层级（min=${Math.min(...indents)} max=${Math.max(...indents)}）`)

  console.log('\n== D. 点箭头只展开，不切换当前目录 ==')
  const beforeDir = await page.locator('.path-input').inputValue().catch(() => '')
  const curDirText = await page.locator('.crumbs').innerText()
  // 折叠 l3 再展开（纯箭头操作）。
  // 注意：必须选「有子目录」的层来点箭头 —— l4 里只有 four.md，是叶子目录，
  // 按文件管理器惯例叶子不渲染箭头（hasKids=false），点它只能点名字（会切目录）。
  await dirRow('l3').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(400)
  const foldedOut = await page.locator('[data-testid="tree-file"]', { hasText: 'four.md' }).count()
  ok(foldedOut === 0, '折叠后深层文件从树里消失（只隐藏，不删数据）')
  await dirRow('l3').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(600)
  const afterDirText = await page.locator('.crumbs').innerText()
  ok(curDirText === afterDirText, '箭头操作没有改变当前目录（面包屑未变）', afterDirText.slice(0, 40))

  console.log('\n== E. 深层文件可直接点开预览 ==')
  await page.locator('[data-testid="tree-file"]', { hasText: 'four.md' }).first().click()
  await page.waitForTimeout(1000)
  ok(await page.locator('.preview .pv-sub').innerText() === 'four.md', '右侧打开的是深层文件')
  const md = await page.locator('.preview .pv-md').innerHTML().catch(() => '')
  ok(md.includes('L4'), '内容来自该文件（唯一标记命中）')
  // 点文件不应改变当前工作目录（用户是在预览，不是进入目录）
  ok((await page.locator('.crumbs').innerText()) === afterDirText, '点文件没有改变当前目录')

  console.log('\n== F. 全部折叠只留根 ==')
  await page.locator('[data-testid="tree-collapse-all"]').click()
  await page.waitForTimeout(600)
  const afterCollapse = await page.evaluate(() => {
    const body = document.querySelector('[data-testid="tree-body"]')
    return body ? [...body.querySelectorAll('[data-testid="tree-dir"]')].map((e) => e.innerText.trim()) : []
  })
  ok(afterCollapse.length <= 1, `折叠后只剩根下第一层（当前 ${afterCollapse.length} 行）`,
    afterCollapse.slice(0, 5).join(','))

  console.log('\n== G. 刷新后展开状态保留 ==')
  // 「全部折叠」会保留根这一层，所以 l1 现在是收起态，直接从这里往下展开。
  await dirRow('l1').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(600)
  await dirRow('l2').locator('[data-testid="tree-chev"]').click()
  await page.waitForTimeout(700)
  const beforeReload = await page.locator('[data-testid="tree-dir"]').count()
  ok(beforeReload >= 3, `刷新前已展开到第 3 层（${beforeReload} 个目录可见）`)
  await page.locator('[data-testid="tree-root-refresh"]').click()
  await page.waitForTimeout(2500)
  const afterReload = await page.locator('[data-testid="tree-dir"]').count()
  ok(afterReload === beforeReload,
    `刷新后仍保留展开层级（${beforeReload} → ${afterReload}）`)

  console.log('\n== H. 搜索 ==')
  // 搜「已加载」的层：two.txt 在第 2 层，上面刚展开过。
  // 注意不能搜 four.md —— 它在第 4 层，刷新后只恢复到第 2 层，
  // 未加载的层按设计不进搜索索引（避免为一次搜索全盘递归）。
  await page.locator('.filter').fill('two')
  await page.waitForTimeout(900)
  const hits = await page.locator('.tree .tree-item').count()
  const hitFile = await page.locator('.tree .tree-item', { hasText: 'two.txt' }).count()
  ok(hits >= 1 && hitFile >= 1, `搜索能命中树里的文件（${hits} 项，two.txt=${hitFile}）`)
  await page.locator('.filter').fill('')
  await page.waitForTimeout(400)

  console.log('\n== 零控制台异常 ==')
  ok(errs.length === 0, '无控制台错误', errs.slice(0, 2).join(' | '))

  await page.screenshot({ path: join(process.cwd(), 'e2e', 'shots', 'tree-v36.png') }).catch(() => {})
  await ctx.close()
} finally {
  await browser.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)