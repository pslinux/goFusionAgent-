<template>
  <div class="workbench" :class="{ 'is-fs': fullscreen }">
    <!-- 终端 tab 栏 -->
    <div class="tabbar">
      <div v-for="tab in state.terminalTabs" :key="tab.id" class="tab"
           :class="{ on: tab.id === state.activeTab, dead: tab.status === 'exited' }"
           :title="tabTip(tab)"
           @click="activate(tab.id)"
           @dblclick="startRename(tab)"
           @contextmenu.prevent="openMenu($event, tab)">
        <span class="tab-ico">{{ agentIcon(tab.agentId || tab.agent) }}</span>
        <span class="status-dot" :class="tab.status"></span>

        <!-- 内联重命名 -->
        <input v-if="renamingId === tab.id" ref="renameEl" v-model="renameText" class="rename-input"
               @click.stop @keyup.enter="commitRename" @keyup.esc="cancelRename" @blur="commitRename" />

        <span v-else class="tab-title">{{ tab.title }}</span>
        <span v-if="tab.status === 'exited'" class="tab-code" :title="'退出码 ' + tab.exitCode">{{ tab.exitCode }}</span>
        <span class="close" title="关闭（Ctrl+W）" @click.stop="close(tab.id)">×</span>
      </div>
      <button class="new-tab" title="新建终端（Ctrl+T）" @click="newTerminal">＋</button>

      <div class="tab-right" v-if="state.terminalTabs.length">
        <span class="run-count" :title="'运行中 ' + runningCount + ' / 共 ' + state.terminalTabs.length">
          <span class="mini-dot"></span>{{ runningCount }}<span class="sep">/</span>{{ state.terminalTabs.length }}
        </span>
        <button class="icon-act" title="把当前终端输出导出为 txt / md 文件" @click="openExport(state.activeTab)">
          ⤓ 导出
        </button>
        <button class="icon-act" title="清空已退出 Tab" v-if="exitedCount > 0" @click="clearExited">
          清理 {{ exitedCount }}
        </button>
        <button class="icon-act" :class="{ on: fullscreen }"
                :title="fullscreen ? '退出全屏（Esc）' : '全屏终端（F11 或 Esc 退出）'"
                @click="toggleFullscreen">
          {{ fullscreen ? '⤡ 退出全屏' : '⤢ 全屏' }}
        </button>
      </div>
      <!-- 预览开关放在 tab-right 之外：没有终端时也要能点开/收起预览面板，
           否则用户在空工作台里找不到这个入口（E2E 抓到的真问题）。
           注意语义（v3.0.0）：这是「文件预览」，看的是左侧选中的文件，不是终端输出。 -->
      <button class="icon-act preview-toggle" :class="{ on: showPreview }"
              title="右侧预览左侧选中的文件（md / txt / 代码 / csv / xlsx / docx / 图片）"
              @click="togglePreview">
        <Icon name="eye" :size="14" /> 预览<span v-if="state.selectedFile" class="pv-file-dot" :title="state.selectedFile.name"></span>
      </button>
    </div>

    <!-- 终端区域 + 右侧文件预览 -->
    <div class="term-row">
      <div class="term-area">
        <TerminalPane v-for="tab in state.terminalTabs" :key="tab.id"
                      v-show="tab.id === state.activeTab"
                      :ref="el => setPaneRef(tab.id, el)"
                      :tab="tab"
                      :active="tab.id === state.activeTab"
                      @restart="restart"
                      @export="exportTab"
                      @open-preview="onTerminalOpenPreview" />
        <div v-if="state.terminalTabs.length === 0" class="term-empty">
          <div>
            <p class="title">欢迎使用 goFusionAgent</p>
            <p class="hint">在左侧选择目录并绑定 Agent / 模型，点击「在此打开终端」，即可在独立 Tab 中启动对应 Agent（Claude Code、Codex、Gemini CLI 等）。</p>
            <p class="hint">想直接看文件？在左侧「文件」分组里点任意文件，右侧就会显示它的内容（不会打开终端）。</p>
            <div class="empty-actions">
              <button class="btn" @click="newTerminal">＋ 新建终端</button>
              <button class="btn ghost" @click="state.view='gateway'">配置模型网关</button>
              <button class="btn ghost" @click="state.view='agents'">管理 Agent</button>
            </div>
            <p class="tips">
              <kbd>Ctrl</kbd>+<kbd>T</kbd> 新建 · <kbd>Ctrl</kbd>+<kbd>W</kbd> 关闭 · 双击 Tab 重命名 · 右键更多操作
            </p>
          </div>
        </div>
      </div>
      <FilePreview v-if="showPreview" @float="openFloat" @dock-float="closeFloat" />
    </div>

    <!-- 预览浮窗（v3.3.0）：与侧边栏是同一个预览组件，只是换了容器 -->
    <PreviewFloat :open="floatOpen" @close="closeFloat" @dock="closeFloat" />

    <!-- Tab 右键菜单 -->
    <div v-if="menu.show" class="ctx-mask" @click="closeMenu" @contextmenu.prevent="closeMenu">
      <div class="ctx" :style="{ left: menu.x + 'px', top: menu.y + 'px' }">
        <div class="ctx-item" @click="doRename">重命名</div>
        <div class="ctx-item" @click="doRestart">重新启动</div>
        <div class="ctx-item" @click="doDuplicate">复制为新终端</div>
        <div class="ctx-sep"></div>
        <div class="ctx-item" @click="doExport">导出输出…</div>
        <div class="ctx-item" @click="doExportAll">导出全部终端…</div>
        <div class="ctx-sep"></div>
        <div class="ctx-item" @click="doCloseOthers">关闭其他 Tab</div>
        <div class="ctx-item danger" @click="doClose">关闭</div>
      </div>
    </div>

    <!-- 导出弹窗 -->
    <div v-if="exp.open" class="exp-mask" @click.self="closeExport">
      <div class="exp-dlg">
        <div class="exp-head">
          <span>⤓ 导出终端输出</span>
          <button class="exp-x" @click="closeExport">×</button>
        </div>
        <div class="exp-body">
          <div class="exp-row">
            <span class="exp-label">范围</span>
            <label class="rd"><input v-model="exp.scope" type="radio" value="active" /> 当前终端</label>
            <label class="rd"><input v-model="exp.scope" type="radio" value="all" /> 全部（{{ state.terminalTabs.length }}）</label>
          </div>
          <div class="exp-row">
            <span class="exp-label">格式</span>
            <label class="rd"><input v-model="exp.format" type="radio" value="md" /> Markdown（含元数据）</label>
            <label class="rd"><input v-model="exp.format" type="radio" value="txt" /> 纯文本</label>
            <label class="rd"><input v-model="exp.format" type="radio" value="json" /> JSON</label>
          </div>
          <div class="exp-row">
            <span class="exp-label">文件名</span>
            <input v-model="exp.name" class="exp-input" placeholder="留空自动生成（含时间戳）" />
          </div>
          <p class="exp-hint">
            文件会保存到服务端的 <code>exports/</code> 目录（可在 <code>config/config.json</code> 的
            <code>exportsDir</code> 修改）。导出后可直接打开所在文件夹，或再从浏览器下载一份。
          </p>
          <p v-if="exp.msg" class="exp-msg" :class="exp.ok ? 'ok' : 'bad'">{{ exp.msg }}</p>
        </div>
        <div class="exp-foot">
          <button class="btn ghost" @click="closeExport">取消</button>
          <button class="btn" :disabled="exp.busy" @click="doExportRun">
            {{ exp.busy ? '导出中…' : '导出到文件' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { state, openTab, closeTab, renameTab, agentIcon, boundFor, persistTabs } from '../store'
import { api } from '../api'
import { toast, confirmBox } from '../ui/feedback'
import TerminalPane from '../components/TerminalPane.vue'
import FilePreview from '../components/FilePreview.vue'
import PreviewFloat from '../components/PreviewFloat.vue'
import Icon from '../components/Icon.vue'

// 右侧预览开关（持久化：用户关掉后不希望每次进工作台又被打开）
const PREVIEW_KEY = 'fusionagent.preview.open'
const showPreview = ref(localStorage.getItem(PREVIEW_KEY) !== '0')
function togglePreview() {
  showPreview.value = !showPreview.value
  try { localStorage.setItem(PREVIEW_KEY, showPreview.value ? '1' : '0') } catch (e) { /* ignore */ }
  // 侧栏宽度变化后终端必须重新测量，否则右侧会被裁掉一截
  nextTick(() => window.dispatchEvent(new Event('resize')))
}

// 预览浮窗：与侧边栏共用同一个预览组件（只是容器不同）。
// 「浮窗打开」时让侧边栏继续显示同一份内容也无害，但用户通常是想放大看，
// 所以这里顺手把侧边栏收起，屏幕上只留一个预览，减少干扰。
const floatOpen = ref(false)
function openFloat() {
  floatOpen.value = true
}

// 终端里点了路径 → 按用户选的去向打开（v4.1.3）。
// 这里而不是 TerminalPane 里做，是因为「预览容器」的状态（侧栏是否可见、
// 浮窗是否打开）都在 Workbench 手上；子组件只管把意图抛上来。
function onTerminalOpenPreview({ mode }) {
  if (mode === 'float') {
    openFloat()
    // 浮窗与侧栏共用同一份 selectedFile，侧栏不必同时展开
    return
  }
  if (!showPreview.value) {
    showPreview.value = true
    try { localStorage.setItem(PREVIEW_KEY, '1') } catch (e) { /* ignore */ }
    nextTick(() => window.dispatchEvent(new Event('resize')))
  }
}
function closeFloat() {
  floatOpen.value = false
  // 回到侧栏时确保面板可见（否则用户点「回侧栏」看不到任何东西）
  if (!showPreview.value) {
    showPreview.value = true
    try { localStorage.setItem(PREVIEW_KEY, '1') } catch (e) { /* ignore */ }
    nextTick(() => window.dispatchEvent(new Event('resize')))
  }
}

// 用户关掉预览后，若又去左侧点了文件（或 Agent 刚生成一个文件并自动选中），
// 面板必须自己回来——否则「点了文件右边没反应」看起来像功能坏了。
watch(() => state.selectedFile?.path, (p) => {
  if (!p) return
  if (showPreview.value) return
  showPreview.value = true
  try { localStorage.setItem(PREVIEW_KEY, '1') } catch (e) { /* ignore */ }
  nextTick(() => window.dispatchEvent(new Event('resize')))
})

const renamingId = ref('')
const renameText = ref('')
const renameEl = ref(null)
const menu = ref({ show: false, x: 0, y: 0, tab: null })

// 终端组件实例表：导出时需要读取每个 Tab 的实际输出
const paneRefs = ref({})

function setPaneRef(id, el) {
  if (el) paneRefs.value[id] = el
  else delete paneRefs.value[id]
}

// E2E 钩子：往当前终端缓冲写一行文本。
//
// 为什么需要：验证「终端里的路径可点」必须在缓冲里出现一行确定的文本，
// 而键盘输入会受 Agent 模式（输入被当工具调用）、shell 回显、编码影响。
// 这个钩子只调用 TerminalPane 暴露的 writeTestLine（= term.write），不碰 PTY。
//
// 开关方式：构建时传 FA_E2E_HOOKS=1（见 test.bat 的 E2E 段）。
// 为什么不用 import.meta.env.PROD 判断：E2E 跑的就是生产构建，
// PROD 恒为 true，钩子永远不存在，测试只能「跳过」——那等于没有测试。
// 用显式构建参数，生产发布时默认不带钩子（npm run build 不传这个变量）。
// E2E 钩子：往当前终端缓冲写一行文本。
//
// 为什么需要：验证「终端里的路径可点」必须在缓冲里出现一行确定的文本，
// 而键盘输入会受 Agent 模式（输入被当工具调用）、shell 回显、编码影响。
// 这个钩子只调用 TerminalPane 暴露的 writeTestLine（= term.write），不碰 PTY。
//
// 触发方式：URL 带 ?e2e=1 时才挂载（不需要专门的构建变体）。
//   · 为什么不用 import.meta.env.PROD：E2E 跑的就是生产构建，PROD 恒为 true，
//     钩子永远不存在，测试只能「跳过」——那等于没有测试；
//   · 为什么不改成单独的 build:e2e 产物：多一份产物就多一处漂移，
//     E2E 测的必须是「真正要发布的那份 bundle」；
//   · 为什么不是无条件挂载：生产环境不该有任何 __fa 前缀的全局入口，
//     哪怕它只做 term.write。URL 参数足够表达「这是测试」，且零构建成本。
if (new URLSearchParams(location.search).get('e2e') === '1') {
  window.__faWriteTermLine = (text) => {
    // 先试活动 Tab；取不到就退回第一个已挂载的 pane。
    // 为什么需要兜底：activeTab 在「刚创建但还没激活」或「旧会话恢复」时
    // 可能与 paneRefs 的键不一致（实测 activeId 为空 → 直接写入失败）。
    const direct = paneRefs.value[state.activeTab]
    const pane = (direct && typeof direct.writeTestLine === 'function')
      ? direct
      : Object.values(paneRefs.value).find(p => p && typeof p.writeTestLine === 'function')
    if (pane) {
      pane.writeTestLine(text)
      return true
    }
    return false
  }
  // 同时暴露「当前终端行文本」，避免测试依赖 DOM 文本（受折行/裁剪影响）
  window.__faReadTermRows = () => {
    const pane = Object.values(paneRefs.value).find(p => p && typeof p.readAll === 'function')
    return pane ? pane.readAll() : ''
  }
}

// 导出弹窗
const exp = reactive({ open: false, scope: 'active', format: 'md', name: '', busy: false, msg: '', ok: false, tabs: [] })

// localExport 供「没有服务端」的极端情况兜底：直接把内容下载到浏览器
function downloadLocal(filename, content, mime) {
  const blob = new Blob([content], { type: mime || 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  URL.revokeObjectURL(url)
}

// 终端全屏：只保留终端区域，把目录树与顶栏让出去。
//
// 为什么不用浏览器 Fullscreen API：
//   - 需要用户手势、且在某些嵌入/受管环境会被拒绝（Promise reject），
//     失败时用户看到的是「点了没反应」；
//   - xterm 在 fullscreenchange 后需要重新 fit，容易出现尺寸错乱。
// 因此用「布局级全屏」（position: fixed 覆盖整个视口），行为可预期、可 Esc 退出。
const fullscreen = ref(false)

function toggleFullscreen() {
  fullscreen.value = !fullscreen.value
  document.body.classList.toggle('term-fullscreen', fullscreen.value)
  if (!fullscreen.value) document.body.classList.remove('term-fullscreen')
  // 切换后必须让 xterm 重新测量：容器尺寸变了，不 fit 会出现半个月亮屏
  nextTick(() => window.dispatchEvent(new Event('resize')))
}

function onFsKey(e) {
  if (e.key === 'Escape' && fullscreen.value) {
    e.preventDefault()
    toggleFullscreen()
  }
  // F11 是浏览器级全屏，这里不拦截；用 Ctrl+Shift+F 作为应用内快捷键
  if (e.key === 'F' && e.shiftKey && (e.ctrlKey || e.metaKey)) {
    e.preventDefault()
    toggleFullscreen()
  }
}

onMounted(() => window.addEventListener('keydown', onFsKey))
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onFsKey)
  document.body.classList.remove('term-fullscreen')
})

const runningCount = computed(() => state.terminalTabs.filter(t => t.status !== 'exited').length)
const exitedCount = computed(() => state.terminalTabs.filter(t => t.status === 'exited').length)

// 一次性清理所有已退出的 Tab，避免长时间使用后堆积
async function clearExited() {
  const dead = state.terminalTabs.filter(t => t.status === 'exited')
  if (!dead.length) return
  const ok = await confirmBox({
    title: '清理已退出终端',
    message: `将移除 ${dead.length} 个已退出的 Tab（进程已结束，不影响运行中的会话）。`,
    confirmText: '清理'
  })
  if (!ok) return
  for (const t of dead) await closeTab(t.id)
  toast(`已清理 ${dead.length} 个已退出终端`)
}

function tabTip(tab) {
  return `${tab.agent || ''} | ${tab.model || ''}\n${tab.dir || ''}\n双击重命名 · 右键更多`
}

function activate(id) {
  state.activeTab = id
  persistTabs()
}

async function close(id) {
  await closeTab(id)
}

function startRename(tab) {
  renamingId.value = tab.id
  renameText.value = tab.title
  nextTick(() => {
    const el = Array.isArray(renameEl.value) ? renameEl.value[0] : renameEl.value
    if (el) { el.focus(); el.select() }
  })
}

function commitRename() {
  if (!renamingId.value) return
  const v = renameText.value.trim()
  if (v) renameTab(renamingId.value, v)
  renamingId.value = ''
}

function cancelRename() {
  renamingId.value = ''
}

function openMenu(e, tab) {
  menu.value = { show: true, x: e.clientX, y: e.clientY, tab }
}

function closeMenu() {
  menu.value.show = false
}

function doRename() {
  const t = menu.value.tab
  closeMenu()
  if (t) startRename(t)
}

function doRestart() {
  const t = menu.value.tab
  closeMenu()
  if (t) restart(t)
}

function doDuplicate() {
  const t = menu.value.tab
  closeMenu()
  if (!t) return
  openTab({ dir: t.dir, agentId: t.agentId, agent: t.agent, model: t.model, provider: t.provider })
  toast('已复制为新终端')
}

// ---------- 导出 ----------

function openExport(tabId) {
  if (!state.terminalTabs.length) { toast('还没有终端可以导出', 'info'); return }
  exp.open = true
  exp.tabs = []
  exp.msg = ''
  exp.ok = false
  exp.name = ''
  // 记录要导出的 Tab：单 Tab 时只有它，批量时全部
  const one = state.terminalTabs.find(t => t.id === tabId)
  exp.scope = one ? 'active' : 'all'
  exp.targetId = one ? one.id : null
}

function closeExport() {
  exp.open = false
  exp.busy = false
  exp.msg = ''
}

// collectTabs 读取各 Tab 的文本内容。
function collectTabs() {
  const list = exp.scope === 'all'
    ? state.terminalTabs
    : state.terminalTabs.filter(t => t.id === exp.targetId)
  return list.map(t => {
    const pane = paneRefs.value[t.id]
    let content = ''
    try {
      content = pane && pane.readAll ? pane.readAll() : ''
    } catch (e) { content = '' }
    if (!content) content = '（该终端没有输出）'
    return {
      title: t.title,
      agent: t.agent,
      agentId: t.agentId,
      model: t.model,
      provider: t.provider,
      dir: t.dir,
      status: t.status,
      exitCode: t.exitCode || 0,
      startedAt: t.startedAt || '',
      content
    }
  })
}

async function doExportRun() {
  if (exp.busy) return
  const tabs = collectTabs()
  if (!tabs.length) { exp.msg = '没有可导出的内容'; exp.ok = false; return }
  exp.busy = true
  exp.msg = ''
  try {
    const r = await api.exportTerminal({ name: exp.name, format: exp.format, tabs })
    exp.ok = true
    exp.msg = `已导出 ${tabs.length} 个终端到 ${r.path}（${r.lines} 行，指纹 ${r.fingerprint}）`
    toast(`已导出：${r.filename}`)

    // 同时给一份浏览器下载，方便用户直接保存到本地
    const text = exp.format === 'json'
      ? JSON.stringify({ generatedAt: r.generatedAt, tabs }, null, 2)
      : buildLocalText(tabs, exp.format, r)
    downloadLocal(r.filename, text, exp.format === 'json' ? 'application/json' : 'text/plain;charset=utf-8')
  } catch (e) {
    exp.ok = false
    exp.msg = '导出失败：' + e.message
    // 后端不可用时至少让用户拿到内容
    try {
      const text = buildLocalText(tabs, exp.format === 'json' ? 'json' : exp.format, null)
      downloadLocal('terminal-' + Date.now() + '.' + exp.format, text)
      exp.msg += '（已改为本地下载）'
    } catch (e2) { /* 忽略 */ }
  } finally {
    exp.busy = false
  }
}

// buildLocalText 在前端生成与后端一致的文本（后端不可用时的兜底）。
function buildLocalText(tabs, format, meta) {
  if (format === 'json') {
    return JSON.stringify({ generatedAt: new Date().toISOString(), tabs }, null, 2)
  }
  const now = new Date()
  if (format === 'txt') {
    const head = [
      'goFusionAgent 终端输出导出',
      '导出时间: ' + now.toLocaleString(),
      '终端数量: ' + tabs.length,
      '='.repeat(72)
    ].join('\n')
    return head + '\n' + tabs.map((t, i) => [
      '',
      `[${i + 1}] ${t.title}`,
      `    Agent : ${t.agent || '-'} (${t.agentId || '-'})`,
      `    模型   : ${t.model || '-'}`,
      `    目录   : ${t.dir || '-'}`,
      '-'.repeat(72),
      t.content
    ].join('\n')).join('\n')
  }
  // markdown
  const fp = meta && meta.fingerprint ? meta.fingerprint : 'FP-local'
  let out = '---\n'
  out += 'title: 终端输出导出\n'
  out += 'generated: ' + now.toISOString() + '\n'
  out += 'terminals: ' + tabs.length + '\n'
  out += 'content_fingerprint: ' + fp + '\n'
  out += 'tags: [TAG-终端, TAG-导出]\n'
  out += '---\n\n# 终端输出导出\n\n'
  out += `> 导出时间：${now.toLocaleString()} ｜ 终端数：${tabs.length} ｜ 内容指纹：\`${fp}\`\n\n`
  tabs.forEach((t, i) => {
    out += `## ${i + 1}. ${t.title}\n\n`
    out += '| 项 | 值 |\n|---|---|\n'
    out += `| Agent | ${t.agent || '-'} |\n`
    out += `| 模型 | ${t.model || '-'} |\n`
    out += `| 目录 | \`${t.dir || '-'}\` |\n`
    out += `| 状态 | ${t.status === 'exited' ? '已退出 (code ' + t.exitCode + ')' : '运行中'} |\n\n`
    out += '```text\n' + t.content + '\n```\n\n'
  })
  return out
}

function doExport() {
  const t = menu.value.tab
  closeMenu()
  if (t) openExport(t.id)
}

function doExportAll() {
  closeMenu()
  openExport(null)
}

// 终端退出条上的「导出…」按钮：导出该 Tab
function exportTab(tab) {
  if (tab && tab.id) openExport(tab.id)
}

async function doClose() {
  const t = menu.value.tab
  closeMenu()
  if (t) await closeTab(t.id)
}

async function doCloseOthers() {
  const keep = menu.value.tab
  closeMenu()
  if (!keep) return
  const others = state.terminalTabs.filter(t => t.id !== keep.id)
  if (!others.length) return
  const ok = await confirmBox({
    title: '关闭其他终端',
    message: `将关闭 ${others.length} 个终端（其 Agent 进程会被回收）。确定继续？`,
    confirmText: '全部关闭',
    danger: true
  })
  if (!ok) return
  for (const t of others) await closeTab(t.id)
  state.activeTab = keep.id
  persistTabs()
  toast(`已关闭 ${others.length} 个终端`)
}

function newTerminal() {
  const dir = state.currentDir || state.cwd
  const bind = boundFor(dir)
  if (bind) {
    openTab({ dir, agentId: bind.agentId, agent: bind.agent, model: bind.model, provider: bind.provider })
    return
  }
  const agent = state.agents[0]
  openTab({ dir, agentId: agent?.id, agent: agent?.name || 'Shell', model: agent?.model })
}

function restart(tab) {
  const { dir, agentId, agent, model, provider, title } = tab
  closeTab(tab.id).then(() => {
    openTab({ dir, agentId, agent, model, provider, title })
    toast('已重新启动终端')
  })
}

function onKey(e) {
  if (!e.ctrlKey || e.altKey) return
  const k = (e.key || '').toLowerCase()
  // xterm 会接管终端内的键盘事件，因此用捕获阶段在 window 上先处理面板级快捷键，
  // 否则用户在终端里按 Ctrl+T / Ctrl+W 无法新建/关闭 Tab。
  if (k === 't') {
    e.preventDefault()
    e.stopPropagation()
    newTerminal()
  }
  if (k === 'w') {
    e.preventDefault()
    e.stopPropagation()
    if (state.activeTab) closeTab(state.activeTab)
  }
}

onMounted(() => window.addEventListener('keydown', onKey, true))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey, true))
</script>

<style scoped>
.workbench { flex: 1; display: flex; flex-direction: column; background: var(--term-bg); overflow: hidden; }
/* 全屏：脱离文档流覆盖整个视口，把目录树与顶栏都让出去 */
.workbench.is-fs {
  position: fixed; inset: 0; z-index: 8800;
  border: none; border-radius: 0;
}
.tabbar { display: flex; align-items: flex-end; gap: 2px; background: var(--bg-panel); border-bottom: 1px solid var(--border); padding: 4px 6px 0 6px; min-height: 38px; overflow-x: auto; }
.tab { display: flex; align-items: center; gap: 6px; padding: 7px 10px; background: var(--bg-sidebar); color: var(--text-dim); border: 1px solid var(--border); border-bottom: none; border-radius: 6px 6px 0 0; cursor: pointer; font-size: 12px; max-width: 240px; white-space: nowrap; user-select: none; }
.tab:hover { color: var(--text); background: #1a1f28; }
.tab.on { background: var(--term-bg); color: var(--text); border-color: #313a4d; }
.tab.dead { opacity: .68; }
.tab.rename { }
.tab-title { overflow: hidden; text-overflow: ellipsis; }
.rename-input { background: #05070b; border: 1px solid var(--accent); border-radius: 3px; padding: 0 4px; font-size: 12px; width: 110px; color: var(--text); }
.tab-code { font-size: 10px; color: var(--red); }
.tab .close { color: var(--text-dim); padding: 0 2px; border-radius: 3px; }
.tab .close:hover { color: var(--red); background: rgba(248,81,73,0.15); }
.status-dot { width: 6px; height: 6px; border-radius: 50%; background: var(--green); flex-shrink: 0; }
.status-dot.exited { background: var(--red); }
.new-tab { background: transparent; border: none; color: var(--text-dim); font-size: 16px; padding: 4px 10px; }
.new-tab:hover { color: var(--accent); }
.tab-right { margin-left: auto; padding: 0 8px 6px 8px; display: flex; align-items: center; gap: 10px; flex-shrink: 0; }
.run-count { font-size: 10.5px; color: var(--text-dim); display: flex; align-items: center; gap: 4px; }
.run-count .mini-dot { width: 6px; height: 6px; border-radius: 50%; background: var(--green); }
.run-count .sep { opacity: .5; margin: 0 1px; }
.icon-act { background: transparent; border: 1px solid var(--border); color: var(--text-dim); font-size: 10.5px; padding: 2px 8px; border-radius: 20px; }
.icon-act:hover { color: var(--amber); border-color: rgba(210,153,34,.5); }
.icon-act.on { color: var(--accent); border-color: rgba(79,140,255,.55); background: rgba(79,140,255,.12); }
/* 预览开关：无终端时也常驻，靠 margin-left:auto 贴到右侧 */
.preview-toggle { margin-left: auto; flex-shrink: 0; position: relative; }
.tab-right + .preview-toggle { margin-left: 0; }
/* 有选中文件时点亮的小圆点：一眼看出「右侧显示的是某个文件」 */
.pv-file-dot {
  display: inline-block; width: 5px; height: 5px; margin-left: 4px;
  border-radius: 50%; background: var(--accent); vertical-align: middle;
}
.term-area { flex: 1; position: relative; overflow: hidden; min-width: 0; }
/* 终端 + 右侧预览同一行：预览固定宽度，终端自适应 */
.term-row { flex: 1; display: flex; min-height: 0; overflow: hidden; }
.term-empty { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; color: var(--text-dim); padding: 0 40px; text-align: center; line-height: 1.9; }
.term-empty .title { font-size: 17px; color: var(--text); margin-bottom: 8px; }
.term-empty .hint { max-width: 640px; margin: 0 auto 18px; }
.empty-actions { display: flex; gap: 10px; justify-content: center; margin-bottom: 18px; }
.tips { font-size: 11px; color: #6b7280; }
kbd { background: #1b2130; border: 1px solid var(--border); border-radius: 4px; padding: 1px 5px; font-size: 10px; }

.ctx-mask { position: fixed; inset: 0; z-index: 8000; }
.ctx { position: absolute; background: #1b2130; border: 1px solid var(--border); border-radius: 8px; padding: 5px; min-width: 156px; box-shadow: 0 12px 32px rgba(0,0,0,.55); }
.ctx-item { padding: 7px 10px; font-size: 12.5px; border-radius: 5px; cursor: pointer; color: var(--text); }
.ctx-item:hover { background: rgba(79,140,255,.16); color: var(--accent); }
.ctx-item.danger:hover { background: rgba(248,81,73,.16); color: var(--red); }
.ctx-sep { height: 1px; background: var(--border); margin: 4px 2px; }

/* 导出弹窗 */
.exp-mask { position: fixed; inset: 0; background: rgba(4,6,10,.66); display: flex; align-items: center; justify-content: center; z-index: 9400; }
.exp-dlg { width: min(560px, 92vw); background: var(--bg-panel); border: 1px solid var(--border); border-radius: 11px; box-shadow: 0 22px 60px rgba(0,0,0,.6); display: flex; flex-direction: column; }
.exp-head { display: flex; align-items: center; padding: 12px 14px; border-bottom: 1px solid var(--border); font-size: 13.5px; font-weight: 600; }
.exp-x { margin-left: auto; background: none; border: none; color: var(--text-dim); font-size: 17px; }
.exp-x:hover { color: var(--red); }
.exp-body { padding: 14px; display: flex; flex-direction: column; gap: 12px; }
.exp-row { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; font-size: 12px; }
.exp-label { width: 52px; color: var(--text-dim); flex-shrink: 0; }
.rd { display: flex; align-items: center; gap: 5px; color: var(--text); cursor: pointer; font-size: 12px; }
.exp-input { flex: 1; min-width: 180px; background: #0b0f16; border: 1px solid var(--border); border-radius: 7px; padding: 6px 10px; color: var(--text); font-size: 12.5px; }
.exp-hint { font-size: 11.5px; color: var(--text-dim); line-height: 1.8; margin: 0; }
.exp-hint code { background: #0e1116; padding: 1px 5px; border-radius: 4px; font-size: 11px; }
.exp-msg { font-size: 11.5px; line-height: 1.7; margin: 0; word-break: break-all; }
.exp-msg.ok { color: var(--green); }
.exp-msg.bad { color: var(--red); }
.exp-foot { display: flex; justify-content: flex-end; gap: 8px; padding: 10px 14px; border-top: 1px solid var(--border); }
</style>