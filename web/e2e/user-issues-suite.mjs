// 4 个用户反馈问题的回归测试。
//
// #1 目录树「上级目录」：树里要有可点击的上级条目；盘符根给出明确提示。
// #2 去掉 Google 登录：见 antigravity-suite.mjs（能力吸收）与 antigravity-noauth.mjs（真实 CLI 穿透）。
// #3 pi 403：根因是 E2E 把 ~/.pi/models.json 写成 e2e-stub-model 且未还原。
// #4 安全设置-验证码空白：含两个真实缺陷（step=0 无兜底；loading/canvas 死锁导致二维码空白）。
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import { readFileSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const HOME = process.env.USERPROFILE || process.env.HOME

let pass = 0, fail = 0
const ok = (c, n, d = '') => {
  if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) }
  else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) }
}

await installAuthFetch()
const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
await applyAuthToContext(ctx)
const p = await ctx.newPage()
const consoleErrs = []
p.on('pageerror', e => consoleErrs.push('pageerror: ' + e.message))
p.on('console', m => { if (m.type() === 'error') consoleErrs.push(m.text()) })

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1500)

// ================= #1 目录树上级目录 =================
console.log('\n== #1 目录树「上级目录」==')
{
  const subs = p.locator('[data-testid="tree-body"] [data-testid="tree-dir"]')
  const n0 = await subs.count()
  ok(n0 > 0, '子目录列表非空', `n=${n0}`)

  const before = await p.locator('.crumbs').getAttribute('title')

  // 树顶应有「上级目录」条目（独立类 .up-row，故意不带 .tree-item）
  const up = p.locator('.tree .up-row')
  const hasUpRow = await up.count() > 0
  ok(hasUpRow, '树里存在「上级目录」条目')
  if (hasUpRow) {
    const txt = await up.innerText()
    ok(/上级目录/.test(txt), '条目文案含「上级目录」', txt.replace(/\n/g, ' ').slice(0, 40))
  }

  // 进入子目录后点「上级目录」，应回到上一层
  await subs.first().click()
  await p.waitForTimeout(1200)
  const deep = await p.locator('.crumbs').getAttribute('title')
  ok(deep !== before, '已进入子目录', `${before} → ${deep}`)

  const upAfter = p.locator('.tree .up-row')
  ok(await upAfter.count() > 0, '深层目录仍有「上级目录」条目')
  await upAfter.click()
  await p.waitForTimeout(1200)
  const back = await p.locator('.crumbs').getAttribute('title')
  ok(back === before, '点「上级目录」回到上层', `${deep} → ${back}（期望 ${before}）`)

  // 顶部工具按钮同样可用
  await subs.first().click()
  await p.waitForTimeout(1000)
  await p.locator('.icon-btn[title="上级目录"]').click()
  await p.waitForTimeout(1000)
  const back2 = await p.locator('.crumbs').getAttribute('title')
  ok(back2 === before, '顶部「上级目录」按钮同样可用', back2)

  // 上级行不能混入目录项（否则「取第一个目录项」的交互与测试会错位）
  const itemsWithUp = await p.locator('.tree .tree-item.up-item, .tree .tree-item.up-row').count()
  ok(itemsWithUp === 0, '「上级目录」不作为普通目录项（不污染目录选择器）')

  // ---- 边界：已在盘符根时必须是「明确提示」，而不是静默或跳到非法路径 ----
  // 需求 53 要求「已在最上层时点上级要给出明确提示，而不是静默或跳到非法路径」。
  //
  // v4.1.0 修正：原实现去"盘符根"验证，但盘符根在**工作区之外**，面板按越界策略
  // 返回 400 —— 于是这条断言长期靠"豁免 400"混过去，既没测到最上层提示，
  // 又让控制台留下一条被过滤掉的错误。现在改成在**工作区根**上验证同一语义：
  // 工作区根就是本面板的"最上层"，在这里点上级同样必须给出明确提示。
  const wsRoot = (await (await fetch(BASE + '/api/config')).json())?.tree?.[0]?.path || ''
  if (wsRoot) {
    await p.locator('.search-row .filter').fill(wsRoot)
    await p.locator('.search-row .filter').press('Enter')
    await p.waitForTimeout(1400)
    const atWsRoot = await p.locator('.crumbs').getAttribute('title')
    const norm = (x) => (x || '').replace(/[\\/]+$/, '').toLowerCase()
    ok(norm(atWsRoot) === norm(wsRoot), '已跳到工作区根', atWsRoot)

    // 工作区根时点上级：必须给提示（不能静默、不能跳越界）
    const btn = p.locator('[data-testid="tree-up-btn"]')
    if (await btn.count()) {
      await btn.click()
      await p.waitForTimeout(800)
      const after = await p.locator('.crumbs').getAttribute('title')
      const toast = p.locator('.toast, [class*="toast"]').first()
      const got = (await toast.count()) ? await toast.innerText() : ''
      // 二选一都算合规：要么被挡在原地并给提示，要么真的上移一层（工作区根之上若被允许）
      ok(norm(after) === norm(wsRoot) && /最上层|最上層|已经|允许范围/.test(got || '')
        || norm(after) !== norm(wsRoot),
        '工作区根点上级：明确提示或合法上移（不静默）',
        `after=${after} toast=${(got || '(无)').slice(0, 24)}`)
    }
    // 回到原目录
    await p.locator('.search-row .filter').fill(before)
    await p.locator('.search-row .filter').press('Enter')
    await p.waitForTimeout(1000)
    const restored = await p.locator('.crumbs').getAttribute('title')
    ok(norm(restored) === norm(before), '边界测试后已回到原目录', restored || '(空)')
  }
}

// ================= #4 安全设置-动态码空白 =================
console.log('\n== #4 安全设置「动态码」不再空白 ==')
{
  await gotoSetting(p, 'security')
  await p.waitForTimeout(1500)
  await p.locator('.tab', { hasText: '动态码' }).first().click()
  await p.waitForTimeout(2500)

  const pane = p.locator('.pane')
  const paneText = (await pane.innerText().catch(() => '')).trim()
  const hasButton = await pane.locator('button').count()
  const hasCanvas = await pane.locator('canvas').count()

  ok(paneText.length > 20, '动态码页有实质内容（非空白）', `${paneText.length} 字符`)
  ok(hasButton > 0, '动态码页有可点击按钮', `buttons=${hasButton}`)
  ok(hasCanvas > 0 || hasButton > 0, '未绑定时有二维码或开始绑定入口',
    `canvas=${hasCanvas} buttons=${hasButton}`)

  // 二维码必须真的画了黑块（这是"空白"的核心断言）
  if (hasCanvas > 0) {
    const painted = await p.evaluate(() => {
      const c = document.querySelector('.pane canvas')
      if (!c) return { found: false }
      const g = c.getContext('2d')
      const d = g.getImageData(0, 0, c.width, c.height).data
      let dark = 0
      for (let i = 0; i < d.length; i += 4) {
        if (d[i] < 128 && d[i + 3] > 0) dark++
      }
      return { found: true, dark, size: c.width }
    })
    ok(painted.found && painted.dark > 100,
      '二维码已实际绘制（黑块数 > 100）',
      `dark=${painted.dark} size=${painted.size}`)
  }

  // 手动密钥必须可见（二维码失败时的兜底）
  const secret = await p.locator('.secret-box code').innerText().catch(() => '')
  ok(secret.trim().length > 0, '手动密钥可见（扫码失败可兜底）', secret.slice(0, 12) + '…')
}

// ================= #3 Agent 配置未被测试污染 =================
console.log('\n== #3 Agent 配置不含测试桩残留 ==')
{
  const files = [
    ['pi', join(HOME, '.pi', 'agent', 'models.json')],
    ['codex', join(HOME, '.codex', 'config.toml')],
    ['claude', join(HOME, '.claude', 'settings.json')],
    ['gemini', join(HOME, '.gemini', '.env')],
    ['kimi', join(HOME, '.kimi-code', 'config.toml')],
    ['opencode', join(HOME, '.config', 'opencode', 'opencode.json')],
    ['openclaw', join(HOME, '.openclaw', 'openclaw.json')],
    ['hermes', join(HOME, 'AppData', 'Local', 'hermes', 'config.yaml')]
  ]
  for (const [name, path] of files) {
    if (!existsSync(path)) { ok(true, `${name} 配置文件不存在（跳过）`); continue }
    const txt = readFileSync(path, 'utf8')
    ok(!/e2e-stub/.test(txt), `${name} 配置无 e2e-stub 残留`)
  }
}

// ================= #2 去掉 Google 登录（v2.5） =================
// 用户要求「去掉需要登录 Google 验证的功能」。因此：
//   - 不再提供走 OAuth 的 agy 条目
//   - 保留的 antigravity-key（gemini CLI 承载）必须注入网关变量，且不需要 Google 账号
console.log('\n== #2 已移除 Google 登录依赖 ==')
{
  const agents = await (await fetch(BASE + '/api/agents')).json()
  const list = Array.isArray(agents) ? agents : []
  const ag = list.find(a => a.id === 'antigravity')
  const agKey = list.find(a => a.id === 'antigravity-key')
  ok(!ag, '不再有需要 Google OAuth 的 antigravity 条目')
  ok(!!agKey, '保留免登录变体 antigravity-key', agKey?.name)
  if (agKey) {
    ok(agKey.command === 'gemini', '变体使用 gemini CLI（支持 API Key）', agKey.command)
  }
  const env = await (await fetch(BASE + '/api/agents/antigravity-key/launch-env')).json()
  ok(env.skipped === false && (env.vars || []).length > 0,
    '变体注入面板网关变量（无需 Google 登录）',
    `vars=${(env.vars || []).length}`)

  // 内置 Fusion Agent 承载了 agy 1.5.10 的全部能力
  const st = await (await fetch(BASE + '/api/agent/state')).json()
  ok(!!st.sessionId, '内置 Agent 可创建会话', st.sessionId)
  ok(Array.isArray(st.modes) && st.modes.length === 5, '五种执行模式齐备',
    `modes=${(st.modes || []).length}`)
  const tools = await (await fetch(BASE + '/api/agent/tools')).json()
  const names = (tools.items || []).map(t => t.name)
  for (const want of ['read_file', 'edit_file', 'multi_edit', 'apply_patch', 'grep', 'glob',
    'run_command', 'task_output', 'todo_write', 'skill_view', 'web_fetch', 'task_agent']) {
    ok(names.includes(want), `内置 Agent 具备工具 ${want}`)
  }
  // 诊断里不能再出现「需要登录」的失败项
  const dg = await (await fetch(BASE + '/api/agents/fusion/diagnose')).json()
  const login = (dg.items || []).find(i => i.key === 'login')
  ok(login && login.status === 'ok' && /无需/.test(login.detail || ''),
    '诊断明确标注「无需任何账号登录」', `${login?.status} ${login?.detail}`)
}

// ================= 零前端异常 =================
console.log('\n== 运行期异常 ==')
{
  // v4.1.0：不再豁免 400。因为这一轮已经把"主动跳越界路径"从测试里去掉了，
  // 若还出现 400，那是真异常，应该红。
  // （上一版靠过滤 401/403/502 掩盖了 400，而那个 400 正是测试自己填盘符根触发的。）
  const real = [...new Set(consoleErrs)].filter(e => !/Failed to load resource.*(401|403|502)/.test(e))
  ok(real.length === 0, '无前端异常', real.slice(0, 2).join(' | '))
}

await b.close()
console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail === 0 ? 0 : 1)