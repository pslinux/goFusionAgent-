import { reactive, computed } from 'vue'
import { api } from '../api'
import { fileApi, artifactApi } from '../api/file'
import { agentIconName } from '../ui/agentIcon'

const TAB_KEY = 'fusionagent.tabs.v1'

export const state = reactive({
  cwd: '',
  currentDir: '',
  tree: [],
  // 大目录截断提示：treeTotal 是真实条数，treeTruncated 表示是否被后端截断
  treeTotal: 0,
  treeTruncated: false,
  config: { tree: [] },
  agents: [],
  providers: [],
  roots: [],
  gatewayMode: 'unified',
  terminalTabs: [],      // {id, dir, title, agentId, agent, model, provider, status, exitCode}
  activeTab: null,
  // 当前选中的文件（左侧点文件、右侧看内容）。null 表示未选中。
  // 为什么放在全局 store：目录树在 App 的左侧，FilePreview 在工作台右侧，
  // 两者是兄弟组件，没有共同父级可以直接传 props（Workbench 只管终端）。
  selectedFile: null,    // { path, name, dir, size, mtime, ext, kind }
  // 同一个文件被重新选中时，path 不变但内容可能变了（Agent 覆盖写入）。
  // 用自增计数通知预览面板重读，而不是依赖 path 变化。
  fileVersion: 0,
  files: [],             // 当前目录下的文件列表（供目录树渲染）
  // 「Agent 生成的文件」：左侧分组的数据源（后端台账 /api/artifacts）
  artifacts: [],
  artifactsDir: '',
  artifactsLoading: false,
  artifactsError: '',
  view: 'workbench',     // workbench | gateway | agents
  showAll: false,
  error: ''
})

// selectFile 选中一个文件；清空用 null。
// 同时记住「上次打开的文件」，刷新页面后仍停留在同一文件上（用户预期）。
const FILE_KEY = 'fusionagent.file.selected'

export function selectFile(f) {
  state.selectedFile = f || null
  // 每次都递增：同一个文件被 Agent 重新写过之后，用户再点一次也应该看到新内容
  // （只 watch path 的话，path 没变 → 不会重读，看到的是旧内容）
  state.fileVersion = (state.fileVersion || 0) + 1
  try {
    if (f) localStorage.setItem(FILE_KEY, JSON.stringify(f))
    else localStorage.removeItem(FILE_KEY)
  } catch (e) { /* 隐私模式忽略 */ }
}

export function loadSavedFile() {
  try {
    const raw = localStorage.getItem(FILE_KEY)
    if (!raw) return null
    const f = JSON.parse(raw)
    return f && typeof f.path === 'string' && f.path ? f : null
  } catch (e) {
    return null
  }
}

export const boundMap = computed(() => {
  const map = {}
  ;(state.config.tree || []).forEach(n => { map[normalize(n.path)] = n })
  return map
})

// normalize 统一分隔符为 `/` 并去除尾部分隔符，保证 D:/Proj 与 d:\proj\ 视为同一路径
function normalize(p) {
  return String(p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
}

// boundFor 客户端最长前缀匹配，仅用于展示；实际启动以服务端为准
export function boundFor(dir) {
  if (!dir) return null
  const d = normalize(dir)
  let best = null
  let bestLen = -1
  for (const n of state.config.tree || []) {
    const p = normalize(n.path)
    if (!p) continue
    if (d === p || d.startsWith(p + '/')) {
      if (p.length > bestLen) { best = n; bestLen = p.length }
    }
  }
  return best
}

// directBoundFor 只匹配「当前目录自身」的绑定，不继承上级。
// 为什么要单独有它（D-140 / FR-2）：
//   boundFor 是最长前缀匹配，子目录会继承父目录绑定——这是产品要的行为，
//   但「解绑」只能删掉本目录自己的那条记录。两者必须能区分，否则：
//     · 界面上看不出「这是自己绑的」还是「继承来的」；
//     · 解绑成功后仍显示已绑定（因为继承还在），用户以为没生效。
// 返回值：该目录自己的绑定对象，没有则 null。
export function directBoundFor(dir) {
  if (!dir) return null
  const d = normalize(dir)
  for (const n of state.config.tree || []) {
    if (normalize(n.path) === d) return n
  }
  return null
}

// inheritSource 返回当前目录「继承自哪个上级」的绑定；若当前目录自己就有直接绑定则返回 null。
export function inheritSource(dir) {
  if (!dir || directBoundFor(dir)) return null
  return boundFor(dir)
}

export function basename(p) {
  if (!p) return ''
  const parts = String(p).split(/[\\/]/).filter(Boolean)
  return parts[parts.length - 1] || p
}

export function agentById(id) {
  return state.agents.find(a => a.id === id) || null
}

// agentIcon 返回**图标名**（给 <Icon name> 用），不再返回 emoji。
//
// 为什么改语义而不是改调用处：它是「Agent 的图标」唯一入口，
// 4 个地方（目录树绑定标签、树节点、下拉框、Agent 卡片）都靠它。
// 让它继续返回 emoji，就得在每个调用处再判一次「这是不是 emoji」。
//
// 映射规则见 ui/agentIcon.js：按 agentId 给形状，不读后端 Icon 字段——
// 后者是纯文本、会进 <option>，无法渲染成 svg。
export function agentIcon(idOrName) {
  const a = state.agents.find(x => x.id === idOrName || x.name === idOrName)
  return agentIconName(a ? a.id : idOrName)
}

export async function init() {
  const [treeRes, agentRes, provRes, cfgRes] = await Promise.all([
    api.tree(''),
    api.agents(),
    api.providers().catch(() => ({ providers: [], mode: 'unified', default: '' })),
    api.config().catch(() => ({ tree: [] }))
  ])
  state.cwd = treeRes.current || ''
  state.currentDir = treeRes.current || ''
  state.tree = treeRes.items || []
  state.agents = agentRes || []
  state.providers = provRes.providers || []
  state.gatewayMode = provRes.mode || 'unified'
  state.config = cfgRes || { tree: [] }
  // 恢复「上次查看的文件」：刷新页面后右侧不该变回空白板。
  // 只在还没有选中项时恢复，避免覆盖用户刚点的文件；
  // 文件若已被删除，预览会给出「文件不存在」的可读提示（不会静默清空）。
  if (!state.selectedFile) state.selectedFile = loadSavedFile()
  await restoreTabs()
  // 首次进入就把「Agent 生成」取回来：openDir 不一定会被调用
  //（工作区已存在时可能只恢复 currentDir），否则左侧分组会一直是空的。
  await loadArtifacts({ dir: state.currentDir })
}

export async function openDir(dir) {
  const res = await api.tree(dir, state.showAll)
  state.currentDir = res.current
  state.tree = res.items || []
  // 大目录会被后端截断（上限 1200 项）。把这件事记在 state 里，
  // 让目录树能显示「共 N 项，已显示前 1200」——否则用户会以为文件夹是空的。
  state.treeTotal = res.total ?? state.tree.length
  state.treeTruncated = !!res.truncated
  // 同一次进入目录顺便把文件列表取回来：目录树要同时显示「目录 + 文件」，
  // 分两次请求会让用户看到目录先出现、文件几百毫秒后才跳出来。
  await loadFiles(state.currentDir)
  // 同一次进入目录也把「Agent 生成的文件」取回来：左侧要同时显示
  // 「目录 / 文件 / 生成物」，分三次请求会让分组一个接一个跳出来。
  await loadArtifacts({ dir: state.currentDir })
  return res
}

// loadFiles 取当前目录下的文件列表（只文件，不含子目录）。
// 失败不抛错：文件列表读不到时目录树仍应可用（只显示目录）。
export async function loadFiles(dir) {
  try {
    const res = await fileApi.list(dir, state.showAll)
    state.files = (res.items || []).map(f => ({
      ...f,
      isDir: false
    }))
  } catch (e) {
    state.files = []
  }
}

// ---------- Agent 生成的文件 ----------

// loadArtifacts 取「Agent 生成的文件」清单。
//
// 为什么放在全局 store 而不是组件里：
// 目录树（左侧）负责渲染，工作台（右侧）在被点开时要判断「这个文件存在吗」，
// 两侧必须看到同一份数据；组件内各拉一次会出现「左边有、右边说文件不存在」。
//
// 失败不抛错：台账不可用时左侧只显示空分组，目录树仍要能用。
export async function loadArtifacts(opts = {}) {
  const dir = opts.dir !== undefined ? opts.dir : state.currentDir
  state.artifactsLoading = true
  try {
    const res = await artifactApi.list(dir, 80)
    state.artifacts = res.items || []
    state.artifactsDir = dir || ''
    state.artifactsError = ''
  } catch (e) {
    state.artifacts = []
    state.artifactsError = e.message
  } finally {
    state.artifactsLoading = false
  }
  return state.artifacts
}

// scanArtifacts 按修改时间发现「外部 CLI 在终端里写的文件」。
// 内置 Agent 的写入由后端自动记账，不需要扫描；这条路径是给终端用户的。
export async function scanArtifacts(minutes = 120) {
  const dir = state.currentDir
  if (!dir) return []
  state.artifactsLoading = true
  try {
    const res = await artifactApi.scan(dir, minutes)
    state.artifacts = res.items || []
    state.artifactsDir = dir
    state.artifactsError = ''
  } catch (e) {
    state.artifactsError = e.message
  } finally {
    state.artifactsLoading = false
  }
  return state.artifacts
}

// clearArtifacts 清空台账（只清列表，不删文件）。
export async function clearArtifacts(dir) {
  await artifactApi.clear(dir === undefined ? state.currentDir : dir)
  await loadArtifacts({ dir: dir === undefined ? state.currentDir : dir })
}

export function persistTabs() {
  try {
    const slim = state.terminalTabs.map(t => ({
      id: t.id, dir: t.dir, title: t.title,
      agentId: t.agentId, agent: t.agent, model: t.model, provider: t.provider
    }))
    localStorage.setItem(TAB_KEY, JSON.stringify({ tabs: slim, active: state.activeTab }))
  } catch (e) { /* 忽略隐私模式下的存储异常 */ }
}

// 读取本地保存的 tab 列表与激活项（兼容旧格式：纯数组）
export function loadSavedTabs() {
  try {
    const raw = localStorage.getItem(TAB_KEY)
    if (!raw) return { tabs: [], active: null }
    const parsed = JSON.parse(raw)
    if (Array.isArray(parsed)) return { tabs: parsed, active: null }
    return { tabs: parsed.tabs || [], active: parsed.active || null }
  } catch (e) {
    return { tabs: [], active: null }
  }
}

// restoreTabs 以服务端会话为准恢复 tab，避免刷新页面丢终端
export async function restoreTabs() {
  const savedState = loadSavedTabs()
  const saved = savedState.tabs
  let sessions = []
  try {
    const res = await api.terminals()
    sessions = res.sessions || []
  } catch (e) {
    sessions = []
  }
  if (sessions.length === 0) {
    state.terminalTabs = []
    state.activeTab = null
    persistTabs()
    return
  }
  const savedById = {}
  saved.forEach(t => { savedById[t.id] = t })
  const tabs = sessions.map(s => {
    const prev = savedById[s.id] || {}
    return {
      id: s.id,
      dir: s.dir,
      title: prev.title || basename(s.dir) || s.agentName || '终端',
      agentId: s.agentId || prev.agentId,
      agent: s.agentName || prev.agent,
      model: s.model || prev.model,
      provider: s.provider || prev.provider,
      status: s.status || 'running',
      exitCode: s.exitCode || 0
    }
  })
  tabs.sort((a, b) => (a.id > b.id ? 1 : -1))
  state.terminalTabs = tabs
  const target = state.activeTab || savedState.active
  state.activeTab = tabs.some(t => t.id === target) ? target : (tabs[0] ? tabs[0].id : null)
  persistTabs()
}

export function newTabId() {
  return 't' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6)
}

export function openTab({ dir, agentId, agent, model, provider, title }) {
  const id = newTabId()
  const tab = {
    id,
    dir: dir || state.currentDir || state.cwd,
    title: title || basename(dir || state.currentDir) || '终端',
    agentId: agentId || '',
    agent: agent || 'Shell',
    model: model || '',
    provider: provider || '',
    status: 'running',
    exitCode: 0
  }
  state.terminalTabs.push(tab)
  state.activeTab = id
  persistTabs()
  return tab
}

export async function closeTab(id) {
  const idx = state.terminalTabs.findIndex(t => t.id === id)
  if (idx < 0) return
  state.terminalTabs.splice(idx, 1)
  if (state.activeTab === id) {
    const next = state.terminalTabs[Math.max(0, idx - 1)] || state.terminalTabs[0]
    state.activeTab = next ? next.id : null
  }
  persistTabs()
  try { await api.closeTerminal(id) } catch (e) { /* 会话可能已退出 */ }
}

export function renameTab(id, title) {
  const t = state.terminalTabs.find(x => x.id === id)
  if (t && title && title.trim()) {
    t.title = title.trim()
    persistTabs()
  }
}

export function setTabStatus(id, status, exitCode) {
  const t = state.terminalTabs.find(x => x.id === id)
  if (t) { t.status = status; if (exitCode !== undefined) t.exitCode = exitCode }
}
