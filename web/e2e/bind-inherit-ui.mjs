// 专门验证「继承态」UI：需要先造一个父目录绑定，再进子目录看 data-bound-kind。
// 这是 FR-2 / 验收 3 的核心能力，且只有在"父目录已绑定"的前提下才会出现，
// 常规套件跑完后 tree 往往被清空，所以单独做一个脚本（可手动跑，也可接进一键）。
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const BS = String.fromCharCode(92)
const PARENT = 'D:' + BS + 'coding' + BS + '融合Agent'

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }

async function login() {
  const r = await fetch(BASE + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: 'Admin123' })
  })
  const cookie = (r.headers.get('set-cookie') || '').split(';')[0]
  return (p, init = {}) => fetch(BASE + p, { ...init, headers: { 'Content-Type': 'application/json', Cookie: cookie, ...(init.headers || {}) } })
}

const api = await login()

// 1) 记录原 tree，最后还原
const cfg0 = await (await api('/api/config')).json()
const savedTree = JSON.parse(JSON.stringify(cfg0.tree || []))
console.log('原 tree = ' + JSON.stringify(savedTree))

try {
  // 2) 只保留父目录绑定（方向 fusion），确保子目录会继承
  await api('/api/config', {
    method: 'POST',
    body: JSON.stringify({ tree: [{ path: PARENT, agentId: 'fusion', agent: 'Fusion Agent（自带）', model: 'deepseek-v4-flash', provider: 'qhbig' }] })
  })
  const t1 = (await (await api('/api/config')).json()).tree
  ok(t1.length === 1 && t1[0].path === PARENT, '父目录绑定已就位', t1[0] && t1[0].path)

  const { chromium } = await import('playwright')
  const b = await chromium.launch()
  const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
  const p = await ctx.newPage()

  // 登录态注入（复用 e2e 的辅助）
  const { installAuthFetch, applyAuthToContext } = await import('./_auth.mjs')
  await installAuthFetch()
  await applyAuthToContext(ctx)

  await p.goto(BASE, { waitUntil: 'domcontentloaded' })
  await p.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
  await p.goto(BASE, { waitUntil: 'networkidle' })
  await p.waitForTimeout(1500)

  const kind = async () => (await p.locator('[data-testid="bind-summary"]').getAttribute('data-bound-kind')) || ''

  // 3) 父目录本身：direct
  await p.locator('.path-input').fill(PARENT)
  await p.locator('.path-input').press('Enter')
  await p.waitForTimeout(1200)
  ok(await kind() === 'direct', '父目录 = 直接绑定', 'kind=' + await kind())

  // 4) 进入子目录：应显示 inherited
  const sub = p.locator('[data-testid="tree-body"] [data-testid="tree-dir"]').first()
  const hasSub = await sub.count() > 0
  ok(hasSub, '有子目录可进入')
  if (hasSub) {
    const subName = await sub.locator('.nm').innerText()
    await sub.click()
    await p.waitForTimeout(1200)
    const k = await kind()
    ok(k === 'inherited', '子目录 = 继承自上级', `kind=${k} sub=${subName}`)

    if (k === 'inherited') {
      const tag = await p.locator('.bind-summary .inherit-tag').innerText().catch(() => '')
      ok(/继承/.test(tag), '继承态有「继承」标记', tag)

      const tip = await p.locator('[data-testid="bind-summary"]').getAttribute('title').catch(() => '')
      ok(tip.includes('继承自上级') && tip.includes(PARENT), 'tip 给出继承来源路径', (tip || '').slice(0, 60))

      // 展开面板看解绑按钮
      await p.locator('[data-testid="bind-summary"]').click()
      await p.waitForTimeout(600)
      const btn = p.locator('.bind-actions button', { hasText: '解绑' })
      const dis = await btn.isDisabled().catch(() => null)
      ok(dis === true, '继承态「解绑」按钮禁用（没有直接绑定可解）', `disabled=${dis}`)
    }
  }

  await b.close()
} finally {
  // 5) 还原原 tree
  const r = await api('/api/config', { method: 'POST', body: JSON.stringify({ tree: savedTree }) })
  const back = (await (await api('/api/config')).json()).tree
  const same = JSON.stringify(back) === JSON.stringify(savedTree)
  ok(r.status === 200 && same, '环境已还原为原 tree', `status=${r.status} same=${same}`)
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)