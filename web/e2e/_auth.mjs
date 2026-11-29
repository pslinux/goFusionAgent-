// 测试用登录辅助：默认开启登录后，所有 E2E 都需要先拿到会话 cookie。
//
// 用法：
//   import { loginHeaders, ensureSession, apiFetch } from './_auth.mjs'
//   const h = await loginHeaders()          // { Cookie: 'fa_session=...' }
//   await fetch(BASE + '/api/agents', { headers: h })
//
// 环境变量：
//   FA_USER     默认 admin
//   FA_PASS     默认 Admin123（config 里的默认密码）
//   FA_TOTP     若账号已绑定动态码，用它或 FA_RECOVERY 通过登录
//   FA_RECOVERY 恢复码

export const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const USER = process.env.FA_USER || 'admin'
const PASS = process.env.FA_PASS || 'Admin123'

// 复用同一个 cookie，避免每个请求都重新登录
let cachedCookie = ''

/**
 * 登录并返回可复用的请求头。
 * 失败时返回空对象（让调用方看到 401 并自行报错），但会打印原因。
 */
export async function loginHeaders(force = false) {
  if (cachedCookie && !force) return { Cookie: cachedCookie }
  try {
    // 先看是否已登录（例如 localBypass 开启时）
    const me = await fetch(BASE + '/api/auth/me')
    const meJson = await me.json().catch(() => ({}))
    if (meJson.loggedIn && (meJson.local || meJson.loggedInAsSession)) {
      // 免登录模式：不需要 cookie
      return {}
    }
    if (meJson.loggedIn && !meJson.authEnabled) return {}

    const tryLogin = async (pw) => {
      const body = { username: USER, password: pw }
      if (process.env.FA_TOTP) body.totp = process.env.FA_TOTP
      if (process.env.FA_RECOVERY) body.recovery = process.env.FA_RECOVERY
      const r = await fetch(BASE + '/api/auth/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      })
      return r
    }

    let r = await tryLogin(PASS)
    // 若配置的密码失败，尝试默认密码（测试可能把密码改过又改回/改成了别的）
    if (!r.ok && PASS !== 'Admin123') {
      r = await tryLogin('Admin123')
    }
    if (!r.ok) {
      const t = await r.text().catch(() => '')
      console.error(`[auth] 登录失败 ${r.status}：${t.slice(0, 200)}`)
      console.error(`[auth] 当前 ${USER}/${PASS}；可设置 FA_PASS / FA_TOTP 环境变量，`)
      console.error(`[auth] 或用「忘记密码」/ 管理接口把密码重置回 Admin123`)
      return {}
    }
    const setCookies = r.headers.getSetCookie?.() || []
    const c = setCookies.find(x => x.startsWith('fa_session='))
    if (c) cachedCookie = c.split(';')[0]
    return cachedCookie ? { Cookie: cachedCookie } : {}
  } catch (e) {
    console.error('[auth] 登录异常：', e.message)
    return {}
  }
}

/** 带登录态的 fetch：自动合并 cookie 与 Content-Type。 */
export async function apiFetch(path, init = {}) {
  const h = await loginHeaders()
  return fetch(BASE + path, {
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...h,
      ...(init.headers || {})
    }
  })
}

/**
 * 带登录态 + **自动重登**的 JSON 请求。
 *
 * 为什么需要：长跑测试（如 Agent 10 轮压测）拿到的会话可能被别的测试吊销
 * （security-suite 有「下线其它所有设备」的用例）。此时后续请求全部 401，
 * 若不重登，整段压测的「网关命中」统计都会静默失真（实测踩到：hits 全为 -1）。
 */
export async function apiJSONRetry(path, init = {}, tries = 2) {
  for (let i = 0; i < tries; i++) {
    const r = await apiFetch(path, init)
    if (r.status !== 401) {
      let body = null
      try { body = await r.json() } catch { body = null }
      return { status: r.status, body, headers: r.headers }
    }
    // 401：强制重新登录后再试
    await loginHeaders(true)
  }
  return { status: 401, body: null, headers: null }
}

/** 带登录态取 JSON。 */
export async function apiJSON(path, init = {}) {
  const r = await apiFetch(path, init)
  let body = null
  try { body = await r.json() } catch { body = null }
  return { status: r.status, body, headers: r.headers }
}

/** 返回纯 cookie 字符串（供 playwright context.addCookies 使用）。 */
export async function sessionCookie() {
  const h = await loginHeaders()
  if (!h.Cookie) return null
  const v = h.Cookie.replace(/^fa_session=/, '')
  return { name: 'fa_session', value: v, domain: '127.0.0.1', path: '/' }
}

/**
 * 给 Playwright BrowserContext 注入登录态。
 * 在 page.goto 之前调用即可，页面加载时就是已登录状态。
 */
export async function applyAuthToContext(ctx) {
  const c = await sessionCookie()
  if (c) {
    await ctx.addCookies([c])
    return true
  }
  return false
}

// ---------- 一键引导 ----------

let installed = false

/**
 * 给全局 fetch 打补丁：指向本面板的请求自动带上登录 cookie。
 *
 * 这样任何既有脚本（大量 `fetch(BASE + path)`）无需逐处改造，
 * 只需在文件顶部加两行：
 *   import { installAuthFetch } from './_auth.mjs'
 *   await installAuthFetch()
 *
 * Playwright 脚本还需在创建 context 后调用 applyAuthToContext(ctx)。
 */
export async function installAuthFetch() {
  if (installed) return
  installed = true

  const h = await loginHeaders()
  const cookie = h.Cookie || ''
  if (!cookie) {
    console.warn('[auth] 未取得登录 cookie，脚本内的请求可能被 401 拒绝')
    return
  }

  const orig = globalThis.fetch
  globalThis.fetch = (input, init = {}) => {
    const url = typeof input === 'string' ? input : (input && input.url) || ''
    // 只给本面板的请求加 cookie，避免把令牌泄露给外部站点
    if (url.startsWith(BASE) || url.startsWith('/')) {
      const headers = new Headers(init.headers || {})
      if (!headers.has('Cookie')) headers.set('Cookie', cookie)
      return orig(input, { ...init, headers })
    }
    return orig(input, init)
  }
}

/** fetch 打补丁 + 返回 context 注入器，Playwright 脚本用这个。 */
export async function bootstrapAuth() {
  await installAuthFetch()
  return { applyAuthToContext, sessionCookie, loginHeaders }
}

export { BASE as AuthBase }