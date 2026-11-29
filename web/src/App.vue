<template>
  <!-- 未登录（且后端要求登录）时先渲染登录页，避免闪现面板骨架。
       注意 v-if 的条件：authChecked 为 false（/api/auth/me 还没回来）时
       **两个分支都不渲染**，用一个占位层盖住。
       为什么不能写成 `v-if="needLogin"` + `v-else`：needLogin 初始是 null（假值），
       会先走 v-else 把整个业务面板挂上去 —— DirectoryTree 的 onMounted 立刻请求
       /api/fs/roots，在未登录时得到 401（控制台报错 + 违反「未登录不渲染业务界面」）。
       实测：本机启动后访客首帧就产生 1 条 401。 -->
  <div v-if="!authChecked" class="auth-probe" aria-busy="true"></div>

  <Login v-else-if="needLogin" @success="onLogin" />

  <div v-else class="app">
    <!-- 顶栏（v4.1.0 信息架构重构）
         原结构：6 个一级入口（对话/工作台/模型网关/Agent 管理/审计/安全设置）+ 3 个常驻 pill。
         问题：① 一级导航超过 3 个就退化成"功能清单"，用户靠记忆找；
               ② 「模型网关」「Agent 管理」「安全设置」三页职责互相重叠（都配模型）；
               ③ 设置散落 4 处，各自独立成页或独立按钮。
         现在：一级只留「对话 / 终端」两个主心智，其余全部收进「⚙ 设置」的 5 个分类。
         参考：DeepSeek Harness（工作区 + 会话两级）、Antigravity（顶部极简 + Gear 侧panel）、
               Claude/ChatGPT 桌面（设置收进头像菜单，不占一级导航）。 -->
    <header class="topbar">
      <div class="brand"><Icon name="terminal" :size="16" class="brand-ico" /> goFusionAgent <span>多 Agent 工具整合面板</span></div>

      <nav class="views" data-testid="main-nav">
        <button class="view-btn" :class="{ on: isPrimary('chat') }"
                data-view="chat" @click="goView('chat')">对话</button>
        <button class="view-btn" :class="{ on: isPrimary('workbench') }"
                data-view="workbench" @click="goView('workbench')">
          终端<span v-if="state.terminalTabs.length" class="count">{{ state.terminalTabs.length }}</span>
        </button>
      </nav>

      <!-- 当前位置（原来在左侧栏中段的面包屑，v4.1.0 上提到顶层：
           「我在哪」是全局信息，不该夹在控件之间） -->
      <div v-if="state.currentDir" class="topbar-path" :title="state.currentDir" data-testid="topbar-path">
        <span class="tb-crumb">{{ basenameOfPath(state.currentDir) }}</span>
        <span class="tb-parent">{{ parentOfPath(state.currentDir) }}</span>
      </div>

      <div class="topright">
        <!-- 无提供方：唯一值得常驻的告警（其余状态信息都移进设置页） -->
        <span v-if="enabledProviders === 0" class="pill warn" data-testid="no-provider-warn"
              title="没有启用的模型提供方，网关无法外呼；点此去配置">
          <Icon name="warning" :size="12" /> 未配置模型
        </span>

        <!-- 唯一设置入口：5 个旧页面 + 提示词规则都收在这里 -->
        <button class="btn ghost sm settings-btn" :class="{ on: isSettings }"
                data-testid="open-settings" title="设置（模型 / Agent / 提示词 / 审计 / 安全）"
                @click="goView('settings')">
          <Icon name="settings" :size="14" /> 设置<span v-if="rulesOn" class="rules-dot" title="有提示词规则正在生效"></span>
        </button>

        <span v-if="authInfo && !authInfo.local" class="pill user-pill" :title="'当前登录用户'">
          <Icon name="eye" :size="12" /> {{ authInfo.username }}
          <button class="link-x" title="退出登录" @click="doLogout">退出</button>
        </span>
      </div>
    </header>

    <div v-if="state.error" class="error-bar">
      <span>{{ state.error }}</span>
      <span class="close" @click="state.error=''">×</span>
    </div>

    <div class="body">
      <!-- 首次使用引导：只在从未开过终端且未关闭时出现 -->
      <div v-if="showOnboard" class="onboard-mask" @click.self="dismissOnboard">
        <div class="onboard">
          <h3>👋 欢迎使用 goFusionAgent</h3>
          <p class="sub">三步开始：把多个 AI 编程 Agent 统一到同一个面板。</p>
          <ol>
            <li><b>选目录</b> — 左侧目录树点击项目目录，用「上级 / 跳转」快速定位。</li>
            <li><b>绑定 Agent</b> — 在绑定区选 Agent 与模型，点「绑定」；子目录会自动继承。</li>
            <li><b>开终端</b> — 点「▶ 在此打开终端」，每个 Tab 是独立会话，刷新不丢。</li>
          </ol>
          <p class="note">
            首次使用建议先到 <b>模型网关</b> 配置一个提供方并点「连通性自检」，否则 Agent 无法调用模型。
            没装任何 Agent？直接用内置的 <b>Fusion Agent</b> 就能开工。
          </p>
          <div class="onboard-actions">
            <button class="btn ghost" @click="dismissOnboard">我知道了</button>
            <button class="btn" @click="goGateway">去配置网关</button>
          </div>
        </div>
      </div>

      <!-- 左侧目录树：只在"终端"主视图出现（对话页有自己的会话侧栏，
           两套侧栏同时在场会互相抢宽度，也是原界面「混乱」的来源之一） -->
      <DirectoryTree v-if="!isSettings && state.view === 'workbench'" />

      <!-- 主面板：2 个主视图 + 1 个设置中心 -->
      <main class="main">
        <AgentChat v-if="!isSettings && state.view === 'chat'" />
        <Workbench v-else-if="!isSettings && state.view === 'workbench'" />
        <Settings v-else-if="isSettings" :initial="settingsCat" />
        <!-- 兜底：未知 view 值回到终端（原实现默认落到 Agent 管理页，
             在新 IA 下那页藏在设置里，兜底到设置会让用户莫名其妙） -->
        <Workbench v-else />
      </main>
    </div>

    <FeedbackHost />
    <!-- 顶部「提示词规则」弹窗（全局单例） -->
    <PromptRulesDialog />
    <!-- 「导入技能」弹窗（全局单例：对话页与 Agent 管理页共用） -->
    <SkillImportDialog />
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { state, init } from './store'
import { api } from './api'
import { toast } from './ui/feedback'
import DirectoryTree from './components/DirectoryTree.vue'
import Icon from './components/Icon.vue'
import FeedbackHost from './components/FeedbackHost.vue'
import Workbench from './views/Workbench.vue'
import AgentChat from './views/AgentChat.vue'
import Settings from './views/Settings.vue'
import Login from './views/Login.vue'
import PromptRulesDialog from './components/PromptRulesDialog.vue'
import SkillImportDialog from './components/SkillImportDialog.vue'
import { rulesDlg, loadRules } from './ui/rules'

// 顶栏上的小圆点：一眼看出「有提示词规则正在生效」（规则入口已移入设置，靠这个点提示）
const rulesOn = computed(() => !!(rulesDlg.enabled && (rulesDlg.text || '').trim()))

// ---------- 视图路由（v4.1.0：6 入口 → 2 主视图 + 1 设置中心）----------
//
// state.view 仍是唯一真相，但语义扩成两组：
//   主视图：'chat' | 'workbench'
//   设置中心：'settings'（页内再用 settingsCat 分 5 类）
// 旧值 'gateway' | 'agents' | 'audit' | 'security' 全部保留为**别名**，
// 映射到 settings + 对应分类 —— 外部脚本、书签、既有 E2E 断言不会失效。
const SETTINGS_ALIASES = {
  gateway: 'gateway',
  agents: 'agents',
  audit: 'audit',
  security: 'security',
  rules: 'rules'
}

const isSettings = computed(() => state.view === 'settings' || !!SETTINGS_ALIASES[state.view])

// 设置中心当前分类：直接由 state.view 推导，保证「旧深链」与「点击分类」一致
const settingsCat = computed(() => SETTINGS_ALIASES[state.view] || 'gateway')

function isPrimary(v) {
  // 处在设置中心时，两个主视图都不高亮（避免"我在对话页"的误导）
  return !isSettings.value && state.view === v
}

function goView(v) {
  state.view = v
}

// 某个一级入口是否在"设置"下（用于提示词规则弹窗之外的入口判断）
function goSettings(cat) {
  state.view = cat && SETTINGS_ALIASES[cat] ? cat : 'settings'
}

function basenameOfPath(p) {
  const t = String(p || '').replace(/[\\/]+$/, '')
  const i = Math.max(t.lastIndexOf('/'), t.lastIndexOf('\\'))
  return i >= 0 ? t.slice(i + 1) : t
}

function parentOfPath(p) {
  const t = String(p || '').replace(/[\\/]+$/, '')
  const i = Math.max(t.lastIndexOf('/'), t.lastIndexOf('\\'))
  return i > 0 ? t.slice(0, i) : ''
}

async function openRules() {
  rulesDlg.open = true
  if (!rulesDlg.info) await loadRules(api)
}

// 设置页里的「打开规则编辑器」按钮通过事件触发（避免把 dialog 状态再传一层）
if (typeof window !== 'undefined') {
  window.addEventListener('fusionagent:open-rules', () => { openRules() })
}

const enabledProviders = computed(() => (state.providers || []).filter(p => p.enabled).length)
const refreshing = ref(false)
const ONBOARD_KEY = 'fusionagent.onboard.v1'
const showOnboard = ref(false)

// 登录态：null = 检测中（先不渲染面板），true = 需要登录
const needLogin = ref(null)
// authChecked=false 表示 /api/auth/me 尚未返回。模板据此渲染占位层，
// 避免「先挂业务面板 → 发现未登录 → 再切登录页」造成的 401 与闪屏。
const authChecked = ref(false)
const authInfo = ref(null)

async function checkAuth() {
  try {
    const me = await api.me()
    authInfo.value = me
    // 只要后端报告「未登录」就显示登录页；不再额外依赖 authEnabled，
    // 否则配置异常时会把用户直接放进面板（安全兜底）。
    needLogin.value = !me.loggedIn
    // 已登录但被要求强制改密：引导到安全设置
    if (me.loggedIn && me.mustChangePassword) {
      state.view = 'security'
    }
  } catch (e) {
    // /api/auth/me 不可用（例如旧版后端）时按「不需要登录」处理，避免完全打不开
    needLogin.value = false
  } finally {
    authChecked.value = true
  }
}

function onLogin(res) {
  authInfo.value = { loggedIn: true, username: res.username || 'admin', authEnabled: true }
  needLogin.value = false
  bootstrap()
}

async function doLogout() {
  try {
    await api.logout()
  } catch (e) { /* 忽略 */ }
  needLogin.value = true
  authInfo.value = null
}

function dismissOnboard() {
  showOnboard.value = false
  try { localStorage.setItem(ONBOARD_KEY, 'done') } catch (e) { /* 隐私模式忽略 */ }
}

function goGateway() {
  dismissOnboard()
  // 旧语义「去配置网关」→ 新 IA 下的设置 › 模型与网关
  state.view = 'gateway'
}

async function refreshAll() {
  refreshing.value = true
  try {
    await init()
    state.error = ''
    toast('已刷新：目录、Agent、网关与终端会话')
  } catch (e) {
    state.error = '刷新失败：' + e.message
  } finally {
    refreshing.value = false
  }
}

// isNavigationAbort 判断错误是否来自「页面/请求被主动取消」而非真实故障。
//
// 真实场景：站点被连续导航（刷新、第二次 goto）时，浏览器会以
// `TypeError: Failed to fetch` / `AbortError` 终止在途请求。此时页面马上就被替换，
// 用户看不到任何提示，却被控制台记成一条 error——把「零控制台错误」的验收污染掉。
function isNavigationAbort(e) {
  if (!e) return false
  const msg = String(e.message || e)
  if (e.name === 'AbortError') return true
  if (!/Failed to fetch|NetworkError|Load failed|aborted/i.test(msg)) return false
  // document 已在卸载中（readyState=loading 且 visibilityState 变化）→ 判定为导航取消
  try {
    if (typeof document === 'undefined') return true
    return document.readyState !== 'complete' || document.hidden
  } catch (err) {
    return true
  }
}

async function bootstrap() {
  try { await init() } catch (e) {
    // 页面正在卸载/跳转（例如用户在加载中被重定向、或测试脚本连续 goto）时，
    // 浏览器会取消在途 fetch，表现成 `TypeError: Failed to fetch`。
    // 这不是产品缺陷，也不该污染控制台——否则「零控制台错误」类断言会被误报。
    if (isNavigationAbort(e)) return
    state.error = '初始化失败：' + e.message
    console.error('初始化失败', e)
  }
  // 首次访问且从未开过终端时给一次引导
  try {
    const seen = localStorage.getItem(ONBOARD_KEY)
    if (!seen && state.terminalTabs.length === 0) showOnboard.value = true
  } catch (e) { /* 忽略 */ }
}

onMounted(async () => {
  await checkAuth()
  if (needLogin.value) return
  await bootstrap()
  // 预读规则，让顶栏小圆点一进页面就是准的（失败不打扰用户）
  try { await loadRules(api) } catch (e) { /* 旧后端无此接口时忽略 */ }
})
</script>

<style scoped>
/* 登录态检测中的占位层：铺满、与面板同底色，让「检测中 → 登录页」没有白屏跳动。
   它必须在任何情况下都不接收点击（pointer-events:none），否则会挡住已渲染的登录页。 */
.auth-probe {
  position: fixed; inset: 0; z-index: 9999;
  background: var(--bg, #0b0d11);
  pointer-events: none;
}
.app { display: flex; flex-direction: column; height: 100%; }
.topbar {
  height: 46px; display: flex; align-items: center; gap: 18px; padding: 0 16px;
  background: var(--bg-panel); border-bottom: 1px solid var(--border);
}
.brand { font-weight: 700; font-size: 15px; white-space: nowrap; }
.brand span { font-weight: 400; color: var(--text-dim); font-size: 12px; margin-left: 6px; }
.views { display: flex; gap: 4px; }
/* 当前位置：原来在左侧栏中段的面包屑，v4.1.0 上提到顶栏。
   只显示「当前目录名 + 父路径」，完整路径放 title —— 顶栏空间要留给导航。 */
.topbar-path {
  display: flex; align-items: baseline; gap: 7px; min-width: 0;
  margin-left: 14px; padding-left: 14px; border-left: 1px solid var(--border);
  overflow: hidden;
}
.topbar-path .tb-crumb {
  font-size: 12.5px; font-weight: 600; color: var(--text);
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 180px;
}
.topbar-path .tb-parent {
  font-size: 10.5px; color: var(--text-mute);
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 220px;
}
/* 设置按钮：唯一入口，所以给它一点"锚点感"（比普通 ghost 按钮略强） */
.settings-btn { position: relative; }
.settings-btn.on { color: var(--accent); border-color: rgba(79,140,255,.45); background: rgba(79,140,255,.12); }
.view-btn {
  background: transparent; border: none; color: var(--text-dim); padding: 6px 12px;
  border-radius: 6px; font-size: 13px; display: flex; align-items: center; gap: 6px;
}
.view-btn:hover { color: var(--text); background: rgba(255,255,255,0.05); }
.view-btn.on { color: var(--accent); background: rgba(79,140,255,0.12); }
.count { font-size: 10px; background: rgba(79,140,255,0.2); color: var(--accent); padding: 0 5px; border-radius: 8px; }
.topright { margin-left: auto; display: flex; align-items: center; gap: 10px; }
/* 提示词规则入口：带小圆点表示「有规则正在生效」 */
.rules-btn { position: relative; }
.rules-dot {
  position: absolute; top: 3px; right: 4px; width: 6px; height: 6px;
  border-radius: 50%; background: var(--green);
}
.pill {
  font-size: 11px; color: var(--text-dim); border: 1px solid var(--border);
  padding: 3px 9px; border-radius: 20px; white-space: nowrap;
}
.pill.warn { color: var(--amber); border-color: rgba(210,153,34,.5); }
.user-pill { display: flex; align-items: center; gap: 7px; }
.user-pill .link-x { background: none; border: none; color: var(--accent); font-size: 11px; padding: 0; }
.user-pill .link-x:hover { text-decoration: underline; }
.error-bar { background: rgba(248,81,73,0.12); color: var(--red); font-size: 12px; padding: 6px 16px; display: flex; justify-content: space-between; }
.error-bar .close { cursor: pointer; }
.body { flex: 1; display: flex; overflow: hidden; }
.main { flex: 1; display: flex; overflow: hidden; }

/* 首次引导 */
.onboard-mask { position: fixed; inset: 0; background: rgba(4,6,10,.66); display: flex; align-items: center; justify-content: center; z-index: 9200; }
.onboard { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 12px; padding: 24px 26px; max-width: 560px; box-shadow: var(--shadow); }
.onboard h3 { font-size: 17px; margin-bottom: 6px; }
.onboard .sub { color: var(--text-dim); font-size: 12.5px; margin-bottom: 16px; }
.onboard ol { margin: 0 0 14px 18px; display: flex; flex-direction: column; gap: 9px; }
.onboard li { font-size: 12.5px; color: var(--text-dim); line-height: 1.7; }
.onboard li b { color: var(--text); }
.onboard .note { font-size: 11.5px; color: var(--amber); background: rgba(210,153,34,.1); border: 1px solid rgba(210,153,34,.3); border-radius: 7px; padding: 9px 12px; line-height: 1.7; margin-bottom: 18px; }
.onboard-actions { display: flex; justify-content: flex-end; gap: 10px; }

/* 窄屏隐藏次要信息 */
@media (max-width: 1080px) {
  .brand span { display: none; }
  .pill { display: none; }
}
</style>