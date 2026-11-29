// 验证系统标题 goFusionAgent：浏览器标签 + 登录页 + 顶栏品牌。
//
// 注意：页面里的「融合Agent」可能来自**工作目录名**（如 D:\coding\融合Agent），
// 那是用户的文件夹名，不属于系统标题，不应断言为旧名残留。
// 因此这里只检查「标题相关元素 + document.title」，不做全页面文本断言。
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const B = process.env.BASE || 'http://127.0.0.1:8890'
const WANT = 'goFusionAgent'

let pass = 0
let fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

console.log('== 1. 静态 HTML 的 <title> ==')
{
  const html = await (await fetch(B + '/')).text()
  const m = html.match(/<title>([^<]*)<\/title>/i)
  const t = m?.[1] || ''
  ok(t.includes(WANT), `title 含 ${WANT}（"${t}"）`)
  ok(!t.includes('融合Agent'), 'title 不含旧名')
}

const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
await installAuthFetch()
await applyAuthToContext(ctx)
const p = await ctx.newPage()

console.log('== 2. 浏览器标签标题 ==')
await p.goto(B, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => localStorage.clear()).catch(() => {})
await p.goto(B, { waitUntil: 'networkidle' })
const title = await p.title()
ok(title.includes(WANT), `标签标题 = "${title}"`)

console.log('== 3. 登录页标题 ==')
// 未登录时应能看到登录页（cookie 已被 clear，但 addInitScript 可能已注入；
// 这里只断言「如果登录页存在，其标题必须是新名」）
const loginH1 = p.locator('.login-card h1, .login-wrap h1').first()
const loginVisible = await loginH1.isVisible().catch(() => false)
if (loginVisible) {
  const t = await loginH1.innerText()
  ok(t.includes(WANT), `登录页标题 = "${t}"`)
} else {
  // 已登录（cookie 仍有效）→ 直接验证产物里的文案
  const html = await (await fetch(B + '/')).text()
  const m = html.match(/assets\/index-[A-Za-z0-9_-]+\.js/)
  if (m) {
    const js = await (await fetch(B + '/' + m[0])).text()
    ok(js.includes(WANT), '前端产物含新名')
    ok(!/['"`]融合Agent['"`]/.test(js), '产物无「融合Agent」字面量')
  }
  console.log('    （当前已登录，改为校验前端产物文案）')
}

console.log('== 4. 顶栏品牌 ==')
await p.goto(B, { waitUntil: 'networkidle' })
const brand = p.locator('.brand').first()
const hasBrand = await brand.waitFor({ state: 'visible', timeout: 15000 }).then(() => true).catch(() => false)
ok(hasBrand, '顶栏品牌可见')
if (hasBrand) {
  const bt = await brand.innerText()
  ok(bt.includes(WANT), `顶栏品牌 = "${bt.replace(/\n/g, ' ')}"`)
  ok(!bt.includes('融合Agent'), '顶栏品牌无旧名')
}

console.log('== 5. 导出/恢复码等文案已用新名（检查产物）==')
{
  const html = await (await fetch(B + '/')).text()
  const m = html.match(/assets\/index-[A-Za-z0-9_-]+\.js/)
  if (m) {
    const js = await (await fetch(B + '/' + m[0])).text()
    ok(js.includes('goFusionAgent 终端输出导出') || js.includes('goFusionAgent 动态码恢复码') ||
       js.includes('欢迎使用 goFusionAgent'), '导出/恢复码/欢迎语使用新名')
  }
}

await b.close()
console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) process.exit(1)