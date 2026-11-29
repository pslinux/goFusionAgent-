// v2.8 新增能力端到端验证：
//   8. 右侧预览（md / txt 切换 + 外部打开入口）
//   9. 左侧工作区式目录（平铺工作区列表）
//  10. 提示词规则并入 Agent 关联（编辑区可改、随保存落盘）
//  11. 默认 Agent 巡检（监察史：默认 10 分钟、可改周期、可立即巡检）
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import http from 'node:http'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const MODEL = 'v28-model'
const STUB = 'v28-stub'
// 桩上游：回一条固定文本，确保终端里有可预览的内容
const upstream = http.createServer((req, res) => {
  req.on('data', () => {})
  req.on('end', () => {
    res.writeHead(200, { 'Content-Type': 'text/event-stream' })
    res.write('data: ' + JSON.stringify({ choices: [{ delta: { content: 'OK' } }] }) + '\n\n')
    res.write('data: ' + JSON.stringify({ choices: [{ delta: {}, finish_reason: 'stop' }] }) + '\n\n')
    res.write('data: [DONE]\n\n')
    res.end()
  })
})
await new Promise(r => upstream.listen(0, '127.0.0.1', r))
const stubURL = `http://127.0.0.1:${upstream.address().port}`

const cfgBefore = await (await fetch(BASE + '/api/config')).json()
// 幂等：剔除本套件残留的桩（上一次异常退出时 restore 会把桩写回快照，再注入同名即「提供方 ID 重复」400）
cfgBefore.gateway.providers = (cfgBefore.gateway.providers || []).filter((p) => p.id !== STUB)
// 剔除后若 default 指向桩，改指首个启用的提供方（否则写回的是悬空默认项）
if (cfgBefore.gateway.default === STUB) cfgBefore.gateway.default = (( cfgBefore.gateway.providers.find((p) => p.enabled) || cfgBefore.gateway.providers[0] ) || {}).id || ''
async function restore() {
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      gateway: cfgBefore.gateway,
      promptRules: cfgBefore.promptRules || { enabled: false, text: '', scope: 'all' },
      inspector: cfgBefore.inspector || { enabled: true, intervalMinutes: 10 }
    })
  })
}

let browser
try {
  // 网关指向桩，避免真实上游不可用影响 UI 流程
  const providers = cfgBefore.gateway.providers || []
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      gateway: {
        ...cfgBefore.gateway,
        providers: [{
          id: STUB, name: 'v28 桩', baseUrl: stubURL + '/v1', apiKey: 'sk', models: [MODEL],
          enabled: true, priority: -1, custom: true, protocol: 'openai', authStyle: 'bearer', headers: {}
        }, ...providers],
        default: STUB
      }
    })
  })

  // ---------- 11. 巡检：API ----------
  console.log('== 巡检（监察史）API ==')
  let st = await (await fetch(BASE + '/api/inspector')).json()
  ok(st.enabled === true, '默认启用')
  ok(st.intervalMinutes === 10, `默认 10 分钟（实际 ${st.intervalMinutes}）`)
  ok(!!st.agentId, `有承担巡检的 Agent（${st.agentId}）`)
  ok(!!st.nextRun, '给出下次巡检时间')

  const run = await (await fetch(BASE + '/api/inspector/run', { method: 'POST' })).json()
  ok(run.ok === true, '立即巡检成功')
  ok(!!run.report && typeof run.report.summary === 'string', `返回可读总结（${run.report?.summary}）`)
  ok(Array.isArray(run.report.findings), 'findings 为数组')
  ok(typeof run.report.healthy === 'boolean', '给出健康判定')
  // 每条发现都必须带「建议动作」，否则用户不知道下一步点哪
  const noAction = (run.report.findings || []).filter(f => f.severity !== 'info' && !f.action)
  ok(noAction.length === 0, '非 info 级问题都带建议动作', JSON.stringify(noAction.slice(0, 2)))

  // 改周期（30 分钟）
  const saved = await (await fetch(BASE + '/api/inspector/settings', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enabled: true, intervalMinutes: 30, lookbackMinutes: 30, autoFix: false, notify: true })
  })).json()
  ok(saved.status && saved.status.intervalMinutes === 30, '周期改为 30 分钟')
  st = await (await fetch(BASE + '/api/inspector')).json()
  ok(st.intervalMinutes === 30, '状态已反映新周期')

  // 恢复 10 分钟（用户要求默认 10）
  await fetch(BASE + '/api/inspector/settings', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enabled: true, intervalMinutes: 10, lookbackMinutes: 10, autoFix: false, notify: true })
  })

  // ---------- UI ----------
  browser = await chromium.launch()
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 920 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try {
      localStorage.setItem('fusionagent.onboard.v1', 'done')
      localStorage.removeItem('fusionagent.preview.open')
    } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  const errs = []
  page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text()) })
  page.on('pageerror', (e) => errs.push('pageerror: ' + e.message))

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.waitForTimeout(1200)

  // ---------- 9. 左侧工作区式目录 ----------
  console.log('\n== 左侧工作区（DeepSeek Harness 方式） ==')
  ok(await page.locator('.ws-inline').count() === 1, '工作区平铺区存在')
  ok(await page.locator('.ws-rows .ws-row').count() >= 1, '工作区以列表形式可见（不需要先点开菜单）')
  ok(await page.locator('.ws-inline-title').innerText() === '工作区', '有「工作区」标题')
  ok(await page.locator('.ws-inline .ws-add').count() === 1, '有「＋」添加入口')
  // 路径框应体现「工作区内」语义
  const ph = await page.locator('.path-input').getAttribute('placeholder')
  // v4.1.0：路径框与搜索框合并成单框，提示语改为「搜索文件，或输入路径回车跳转（工作区：X）」。
  // 断言口径随之改为「同时说清搜与跳，且带工作区名」—— 原来的意图（提示贴合工作区语义）没变。
  ok(/工作区|绝对路径|路径/.test(ph || '') && /(搜索|跳转)/.test(ph || ''),
    `路径输入框提示贴合工作区（${ph}）`)
  ok(/跳转/.test(ph || ''), '提示里仍有「跳转」——路径跳转能力没丢')

  // ---------- 8. 右侧面板（v3.0.0 起为「文件预览」，不再预览终端输出） ----------
  // 详细断言在 file-preview.mjs；这里只守「入口在、面板在、语义对」。
  console.log('\n== 右侧预览（v3.0.0：预览左侧文件） ==')
  ok(await page.locator('.icon-act', { hasText: '预览' }).count() === 1, '有「📄 预览」开关')
  ok(await page.locator('.preview').count() === 1, '预览面板默认展开')
  // 空态必须说明「看的是文件」，否则用户会以为还是终端预览
  const pvEmpty = await page.locator('.preview .pv-empty').first().innerText()
  ok(/左侧|文件/.test(pvEmpty), '空态说明这是文件预览', pvEmpty.slice(0, 40))
  ok(await page.locator('.preview .seg-btn', { hasText: 'TXT' }).count() === 0,
    '不再有「MD / TXT 终端预览」切换（语义已改）')

  // 收起 / 展开
  await page.locator('.preview .icon-btn[title="收起预览"]').click()
  await page.waitForTimeout(400)
  ok(await page.locator('.preview.collapsed').count() === 1, '预览可收起为工具轨')
  await page.locator('.preview .rail-btn').first().click()
  await page.waitForTimeout(400)
  ok(await page.locator('.preview.collapsed').count() === 0, '可再次展开')
  // 顶栏开关也能关掉
  await page.locator('.icon-act', { hasText: '预览' }).click()
  await page.waitForTimeout(400)
  ok(await page.locator('.preview').count() === 0, '顶栏开关可隐藏预览')
  await page.locator('.icon-act', { hasText: '预览' }).click()
  await page.waitForTimeout(400)
  ok(await page.locator('.preview').count() === 1, '可再次显示（状态持久化）')

  // 文件预览 API 的错误契约：缺 path 400/403；越权要看是否开启「仅绑定目录」
  const noPath = await fetch(BASE + '/api/file/preview')
  ok(noPath.status === 400 || noPath.status === 403, `缺 path 返回 400/403（实际 ${noPath.status}）`)
  // 默认不限制目录（与面板既有能力一致：目录树本就能浏览任意路径、终端本就能执行任意命令），
  // 所以「读白名单外的路径」默认是允许的。要断言拒绝，必须先打开 restrictToBindings
  // —— 否则这条断言与设计相反（v3.0.0 引入时漏改，v3.1.0 发现并修正）。
  const perm = await (await fetch(BASE + '/api/config')).json()
  const restricted = !!(perm.filePreview && perm.filePreview.restrictToBindings)
  const outside = await fetch(BASE + '/api/file/preview?path=' + encodeURIComponent('C:/definitely-no-such-dir-xyz/a.md'))
  ok(outside.status === 404 || outside.status === 403,
    `不存在的越权路径被拒（实际 ${outside.status}，restrict=${restricted}）`)

  // ---------- 10. 提示词规则并入 Agent 关联 ----------
  console.log('\n== 提示词规则并入 Agent 关联 ==')
  await gotoSetting(page, 'agents')
  await page.waitForTimeout(1200)
  ok(await page.locator('.rules-block').count() === 1, 'Agent 编辑区有「提示词规则」块')
  const rbHead = await page.locator('.rules-block .rb-head').innerText()
  ok(/与当前 Agent 关联/.test(rbHead), '明确标注与 Agent 关联', rbHead.slice(0, 50))
  ok(await page.locator('.rules-block .rb-text').count() === 1, '可就地编辑规则正文')
  ok(await page.locator('.rules-block .rb-switch input').count() === 1, '有启用开关')
  ok(await page.locator('.rules-block .rb-rd').count() === 2, '有「仅内置 / 内置+外部」两种范围')

  // 写一条规则并保存，验证真的落盘
  await page.locator('.rules-block .rb-switch input').check()
  await page.locator('.rules-block .rb-text').fill('- v2.8 规则：先给结论')
  // 用「保存规则」而不是「保存 Agent」：后者在未填完 Agent 表单时会提前返回
  await page.locator('.rules-block .rb-foot .btn', { hasText: '保存规则' }).click()
  await page.waitForTimeout(1500)
  const cfgAfter = await (await fetch(BASE + '/api/config')).json()
  ok(cfgAfter.promptRules && cfgAfter.promptRules.enabled === true, '规则 enabled 已落盘')
  ok((cfgAfter.promptRules.text || '').includes('v2.8 规则'), '规则正文已落盘')

  // ---------- 11. 巡检 UI ----------
  console.log('\n== 巡检 UI ==')
  ok(await page.locator('.insp').count() >= 1, 'Agent 管理页有巡检卡片')
  const ipHead = await page.locator('.insp .ip-head').first().innerText()
  ok(/监察史巡检/.test(ipHead), '标题为「监察史巡检」', ipHead.slice(0, 40))
  ok(/分钟/.test(ipHead), '显示巡检周期')
  // 立即巡检
  await page.locator('.insp .btn', { hasText: '立即巡检' }).first().click()
  await page.waitForTimeout(2000)
  const badge = await page.locator('.insp .ip-badge').first().innerText()
  ok(/正常|问题|中风险|待巡检/.test(badge), `巡检后给出健康状态（${badge}）`)
  // 详情展开后能看到设置项（立即巡检会把面板自动展开，此时按钮已是「收起」）
  if (await page.locator('.insp .btn', { hasText: '详情' }).count()) {
    await page.locator('.insp .btn', { hasText: '详情' }).first().click()
    await page.waitForTimeout(600)
  }
  ok(await page.locator('.insp .ip-settings').count() >= 1, '详情里有设置区')
  ok(await page.locator('.insp .st-row select').count() >= 2, '可改周期与回看窗口')

  // 改周期为 5 分钟并确认后端生效
  const selects = page.locator('.insp .st-row select')
  await selects.nth(0).selectOption('5')
  await page.waitForTimeout(1200)
  const st2 = await (await fetch(BASE + '/api/inspector')).json()
  ok(st2.intervalMinutes === 5, `周期改为 5 分钟已生效（实际 ${st2.intervalMinutes}）`)
  // 改回 10
  await selects.nth(0).selectOption('10')
  await page.waitForTimeout(1000)

  // 对话页也有紧凑巡检条
  await page.locator('[data-view="chat"]').click()
  await page.waitForTimeout(1400)
  ok(await page.locator('.chat-inspector .insp.compact').count() === 1, '对话页有紧凑巡检条')

  console.log('\n== 运行期异常 ==')
  const real = [...new Set(errs)].filter(e => !/Failed to load resource.*(401|403|502|404)/.test(e))
  ok(real.length === 0, '无前端异常', real.slice(0, 2).join(' | '))
} finally {
  await restore()
  try { await browser?.close() } catch (e) { /* ignore */ }
  upstream.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)