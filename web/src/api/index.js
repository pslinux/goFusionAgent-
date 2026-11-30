// 与 Go 后端交互的 API 封装
const BASE = ''

// DEFAULT_TIMEOUT_MS 是普通请求的超时上限。
//
// 为什么必须有：以前所有 fetch 都没有超时。后端一旦卡住（PTY 死锁、SQLite 锁、
// 网关上游不返回），界面就是永久转圈——用户看到的「没反应」其实是「永远在等」，
// 既没有错误提示，也没有重试入口。没有一个请求应该无限期等下去。
const DEFAULT_TIMEOUT_MS = 20000

// LONG_TIMEOUT_MS 给「本来就慢」的接口用（版本探测要 spawn 13 个命令、
// 修复要跑完整剧本、诊断 deep 要真实问答）。
const LONG_MS = 180000

// 这些路径按长超时处理（前缀匹配）。
const LONG_PATHS = ['/api/agents/versions', '/api/agents/', '/api/inspector/run']

function timeoutFor(path) {
  return LONG_PATHS.some(p => path.startsWith(p)) ? LONG_MS : DEFAULT_TIMEOUT_MS
}

async function request(path, options = {}) {
  const ms = options.timeoutMs || timeoutFor(path)
  // 调用方已给 signal（如聊天流式）时不覆盖它
  const signal = options.signal || AbortSignal.timeout(ms)
  const { timeoutMs, ...rest } = options
  let res
  try {
    res = await fetch(BASE + path, {
      headers: { 'Content-Type': 'application/json' },
      ...rest,
      signal
    })
  } catch (e) {
    // 把「超时」与「网络断开」区分开：两者对用户的含义与动作不同
    if (e.name === 'TimeoutError' || e.name === 'AbortError') {
      throw new Error(`请求超时（${Math.round(ms / 1000)} 秒未响应）：后端可能卡住，请查看服务日志或重试`)
    }
    throw new Error('无法连接后端：' + (e.message || '网络错误'))
  }
  if (!res.ok) {
    let msg = 'HTTP ' + res.status
    try {
      const j = await res.json()
      if (j.error) msg = typeof j.error === 'string' ? j.error : (j.error.message || msg)
    } catch (e) { /* 非 JSON 响应 */ }
    throw new Error(msg)
  }
  if (res.status === 204) return null
  return res.json()
}

export const api = {
  // 目录与文件系统
  tree: (dir, all) => request('/api/tree?dir=' + encodeURIComponent(dir || '') + (all ? '&all=1' : '')),
  roots: () => request('/api/fs/roots'),
  mkdir: (path) => request('/api/fs/mkdir', { method: 'POST', body: JSON.stringify({ path }) }),
  // 选择器单层列举：只回目录 + 祖先链。
  //
  // 为什么不复用 tree：tree 要同时给目录与文件、绑定信息、时间大小，还按 1200 截断；
  // 选择器只需要「能进去的目录」+「我在哪」，多出来的字段是噪音，
  // 而截断语义不同会让「看不到目标目录」变成难查的 bug。
  // signal 由调用方给（用户下一次点击要能中止上一次扫描，而不是让它白跑）。
  browse: (path, signal) => request('/api/fs/browse?path=' + encodeURIComponent(path || ''), { signal }),

  // 默认 Agent 权限策略（一处设置，内置 Agent 与外部 CLI 同时生效）
  permissions: () => request('/api/permissions'),
  savePermissions: (body) => request('/api/permissions', { method: 'POST', body: JSON.stringify(body || {}) }),

  // 配置
  config: () => request('/api/config'),
  saveTree: (tree) => request('/api/config', { method: 'POST', body: JSON.stringify({ tree }) }),
  saveConfigFull: (body) => request('/api/config/full', { method: 'POST', body: JSON.stringify(body) }),

  // Agent
  agents: () => request('/api/agents'),
  saveAgent: (a) => request('/api/agents', { method: 'POST', body: JSON.stringify(a) }),
  updateAgent: (id, a) => request('/api/agents/' + encodeURIComponent(id), { method: 'PUT', body: JSON.stringify(a) }),
  deleteAgent: (id) => request('/api/agents/' + encodeURIComponent(id), { method: 'DELETE' }),
  checkAgent: (id) => request('/api/agents/' + encodeURIComponent(id) + '/check'),
  // 生成 / 写入该 Agent 指向面板网关的配置
  agentConfigPlan: (id) => request('/api/agents/' + encodeURIComponent(id) + '/config'),
  writeAgentConfig: (id) => request('/api/agents/' + encodeURIComponent(id) + '/config', { method: 'POST', body: '{}' }),

  // 网关
  providers: () => request('/api/providers'),
  testProvider: (id) => request('/api/providers/test?id=' + encodeURIComponent(id), { method: 'POST', body: '{}' }),
  gatewayStats: () => request('/api/gateway/stats'),

  // 终端
  terminals: () => request('/api/terminals'),
  closeTerminal: (id) => request('/api/terminal/' + encodeURIComponent(id), { method: 'DELETE' }),

  // 终端输出导出（落盘到服务端 exports/）
  exportTerminal: (body) => request('/api/export/terminal', { method: 'POST', body: JSON.stringify(body) }),

  // 版本 / 升级 / 诊断 / 修复 / 默认 Agent
  agentVersion: (id) => request('/api/agents/' + encodeURIComponent(id) + '/version'),
  checkAgentVersion: (id) => request('/api/agents/' + encodeURIComponent(id) + '/version/check', { method: 'POST', body: '{}' }),
  // fresh=true 绕过后端 15 秒缓存：用户主动点「检查更新」时必须真的重探，
  // 否则刚装完新版会显示旧版本号（后端缓存是为了避免连点打爆本机进程）。
  allAgentVersions: (fresh) => request('/api/agents/versions' + (fresh ? '?fresh=1' : '')),
  upgradeAgent: (id) => request('/api/agents/' + encodeURIComponent(id) + '/upgrade', { method: 'POST', body: '{}' }),
  diagnoseAgent: (id, deep) => request('/api/agents/' + encodeURIComponent(id) + '/diagnose' + (deep ? '?deep=1' : '')),
  repairAgent: (id) => request('/api/agents/' + encodeURIComponent(id) + '/repair', { method: 'POST', body: '{}' }),
  setDefaultAgent: (id) => request('/api/agents/' + encodeURIComponent(id) + '/default', { method: 'POST', body: '{}' }),
  // 设置「代修工具」：某个 Agent 损坏时由它推动修复（与 defaultAgent 独立）
  setRepairAgent: (id) => request('/api/agents/' + encodeURIComponent(id) + '/repair-agent', { method: 'POST', body: '{}' }),

  // 审计 / 会话历史
  audit: (q) => request('/api/audit?' + new URLSearchParams(q || {}).toString()),
  auditActions: () => request('/api/audit/actions'),
  // 可查询的日期范围（库内 + logs/ 归档）
  auditDays: () => request('/api/audit/days'),
  // 立即归档：把今天之前的记录搬进 logs/，清理超过保留期的文件
  auditRotate: () => request('/api/audit/rotate', { method: 'POST', body: '{}' }),
  // 会话轮次（问题 + 反馈结果）
  sessionTurns: (id, q) => request('/api/sessions/' + encodeURIComponent(id) + '/turns?' + new URLSearchParams(q || {}).toString()),
  // 续接会话：alive 时可直接重新附加，否则返回该 Agent 的 resume 提示
  sessionResume: (id) => request('/api/sessions/' + encodeURIComponent(id) + '/resume', { method: 'POST', body: '{}' }),
  purgeAudit: (days) => request('/api/audit/purge', { method: 'POST', body: JSON.stringify({ days }) }),
  sessions: (q) => request('/api/sessions?' + new URLSearchParams(q || {}).toString()),
  session: (id) => request('/api/sessions/' + encodeURIComponent(id)),
  dbStats: () => request('/api/db/stats'),
  version: () => request('/api/version'),
  ready: () => request('/api/ready'),

  // 认证
  me: () => request('/api/auth/me'),
  login: (body) => request('/api/auth/login', { method: 'POST', body: JSON.stringify(body) }),
  logout: () => request('/api/auth/logout', { method: 'POST', body: '{}' }),
  totpSetup: () => request('/api/auth/totp/setup', { method: 'POST', body: '{}' }),
  totpVerify: (code) => request('/api/auth/totp/verify', { method: 'POST', body: JSON.stringify({ code }) }),
  totpDisable: (password) => request('/api/auth/totp/disable', { method: 'POST', body: JSON.stringify({ password }) }),
  changePassword: (oldPassword, newPassword) =>
    request('/api/auth/password', { method: 'POST', body: JSON.stringify({ oldPassword, newPassword }) }),
  forgotPassword: (body) => request('/api/auth/forgot', { method: 'POST', body: JSON.stringify(body) }),
  regenerateRecovery: (password) =>
    request('/api/auth/recovery/regenerate', { method: 'POST', body: JSON.stringify({ password }) }),
  mySessions: () => request('/api/auth/sessions'),
  revokeSessions: (body) => request('/api/auth/sessions/revoke', { method: 'POST', body: JSON.stringify(body || {}) }),
  authSettings: (body) => body
    ? request('/api/auth/settings', { method: 'POST', body: JSON.stringify(body) })
    : request('/api/auth/settings'),

  // 用户管理
  users: () => request('/api/users'),
  createUser: (body) => request('/api/users', { method: 'POST', body: JSON.stringify(body) }),
  resetUserPassword: (id) => request(`/api/users/${id}/reset`, { method: 'POST', body: '{}' }),
  toggleUserDisabled: (id, disabled) =>
    request(`/api/users/${id}/disable`, { method: 'POST', body: JSON.stringify({ disabled }) }),
  deleteUser: (id) => request(`/api/users/${id}`, { method: 'DELETE' }),

  // 会话保持：读取注入状态 / 立即注入（开关在 config.keepAlive）
  keepAlive: (q) => request('/api/keepalive?' + new URLSearchParams(q || {}).toString()),
  injectKeepAlive: (body) => request('/api/keepalive', { method: 'POST', body: JSON.stringify(body || {}) }),
  // 提示词规则：读取 / 立即注入（开关在 config.promptRules）
  promptRules: (q) => request('/api/prompt-rules?' + new URLSearchParams(q || {}).toString()),
  injectPromptRules: (body) => request('/api/prompt-rules', { method: 'POST', body: JSON.stringify(body || {}) }),
  // 技能导入：列出可导入来源 / 执行导入
  skillImportSources: () => request('/api/skills/import-sources'),
  importSkills: (body) => request('/api/skills/import', { method: 'POST', body: JSON.stringify(body || {}) }),
  skills: (q) => request('/api/skills?' + new URLSearchParams(q || {}).toString()),

  // 健康检查
  health: () => request('/api/health')
}
