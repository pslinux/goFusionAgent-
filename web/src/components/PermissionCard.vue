<template>
  <div class="perm-pane">
    <!-- 一句话说清「这块设置管什么」，避免用户以为只影响对话框 -->
    <div class="card">
      <div class="card-title">默认 Agent 权限</div>
      <p class="desc">
        这里设置的是<b>新建会话与新建终端</b>的默认权限。
        改完后内置 <b>Fusion Agent</b> 与外部 CLI（Claude Code / Codex / Gemini CLI 等）都会跟随，
        不需要再逐个改参数。
      </p>

      <div class="modes">
        <label v-for="m in modes" :key="m.id" class="mode" :class="{ on: form.mode === m.id }">
          <input v-model="form.mode" type="radio" :value="m.id"  />
          <span class="mode-body">
            <span class="mode-name">
              {{ m.name }}
              <span v-if="m.id === 'full'" class="tag-full">不再确认</span>
            </span>
            <span class="mode-desc">{{ m.desc }}</span>
          </span>
        </label>
      </div>

      <!-- 全放行时的两档提醒：这是整个功能最容易误解的地方 -->
      <div v-if="form.mode === 'full'" class="hint-box" :class="form.allowDestructive ? 'ok' : 'warn'">
        <template v-if="form.allowDestructive">
          <Icon name="check" :size="12" /> 已完全静默：连 <code>rm -rf /</code>、<code>format</code> 这类高危命令也不再确认。
          只建议在可以随时回滚的目录里使用。
        </template>
        <template v-else>
          <Icon name="warning" :size="12" /> 还有一类会问你：<b>高危命令</b>（<code>rm -rf /</code>、<code>format C:</code>、
          <code>curl … | sh</code>）。
          这是刻意的安全边界——自动化可以快，但不能在无人知晓的情况下擦盘。
          确实要连它一起放行，打开下面「连高危命令也放行」。
        </template>
      </div>

      <div class="switch-row">
        <div class="sw-info">
          <b>连高危命令也放行</b>
          <span class="dim">打开后 rm -rf /、format、curl|sh 等不再确认（不可恢复，请谨慎）</span>
        </div>
        <label class="switch">
          <input v-model="form.allowDestructive" type="checkbox"  />
          <span class="knob"></span>
        </label>
      </div>

      <div class="switch-row">
        <div class="sw-info">
          <b>同步到外部 Agent</b>
          <span class="dim">把上面的选择翻译成各 CLI 自己的「跳过确认」参数；关闭后外部 CLI 保持自己的行为</span>
        </div>
        <label class="switch">
          <input v-model="form.syncToExternal" type="checkbox"  />
          <span class="knob"></span>
        </label>
      </div>

      <p v-if="msg" class="msg" :class="ok ? 'ok' : 'bad'">{{ msg }}</p>
    </div>

    <!-- 逐 Agent 生效情况：让「设置了到底有没有用」变成可核对的事实 -->
    <div class="card">
      <div class="card-head">
        <span>各 Agent 的生效情况</span>
        <button class="btn ghost sm" :disabled="loading" @click="load">刷新</button>
      </div>
      <p class="desc">
        能跟随的会显示实际追加的启动参数；不能跟随的会说明原因（而不是静默失效）。
      </p>
      <div class="tbl-wrap">
        <table>
          <thead>
            <tr><th>Agent</th><th>追加参数</th><th>说明</th></tr>
          </thead>
          <tbody>
            <tr v-for="a in agents" :key="a.id">
              <td>
                <span class="a-name">{{ a.name }}</span>
                <span v-if="a.builtin" class="tag">内置</span>
              </td>
              <td>
                <code v-if="a.args">{{ a.args }}</code>
                <span v-else-if="a.builtin" class="dim">由模式决定</span>
                <span v-else class="dim">—</span>
              </td>
              <td class="note">{{ a.note || '' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup>
import { onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { toast } from '../ui/feedback'
import Icon from './Icon.vue'

// 「默认 Agent 权限」设置面板。
//
// 交互取舍：
//   - 单选即保存（不留「保存」按钮）：这是一档全局策略，多一步确认只是多一次点击；
//   - 保存后用后端返回的 fullySilent / warning 直接更新提示，不靠前端自己推断——
//     前端推断一份、后端判定一份，迟早会不一致。
const modes = ref([
  { id: 'default', name: '默认（每次确认）', desc: '写文件、执行命令都先问你' },
  { id: 'accept-edits', name: '接受编辑', desc: '自动保存文件改动，执行命令仍会问' },
  { id: 'auto', name: '自动', desc: '只读命令与文件编辑自动放行' },
  { id: 'plan', name: '计划（只读）', desc: '只出方案，不改文件不执行命令' },
  { id: 'full', name: '完全允许', desc: '所有工具调用直接执行，不再弹确认' }
])
const form = reactive({ mode: 'default', allowDestructive: false, syncToExternal: true })
const agents = ref([])
const loading = ref(false)
const saving = ref(false)
// dirty：保存请求在途时用户又改了 → 请求返回后再存一次。
//
// 之前只有一个 `if (saving) return` 保护，结果用户「先选完全允许、紧接着打开高危开关」
// 时第二次修改被静默丢弃，然后回包还把界面刷回旧值——用户看到的是「点了没反应」。
// 这类「并发保护吃掉用户输入」的问题，正确做法是排队重放，而不是直接 return。
const dirty = ref(false)
const msg = ref('')
const ok = ref(true)

function apply(r) {
  if (!r) return
  if (Array.isArray(r.modes) && r.modes.length) modes.value = r.modes
  form.mode = r.mode || 'default'
  form.allowDestructive = !!r.allowDestructive
  form.syncToExternal = r.syncToExternal !== false
  agents.value = r.agents || []
}

async function load() {
  loading.value = true
  try {
    apply(await api.permissions())
  } catch (e) {
    msg.value = '读取失败：' + e.message
    ok.value = false
  } finally {
    loading.value = false
  }
}

async function save() {
  if (saving.value) {
    // 在途：记下「还有新的改动」，等这一轮回来后再发一次
    dirty.value = true
    return
  }
  saving.value = true
  msg.value = ''
  try {
    const snapshot = { ...form }
    const r = await api.savePermissions(snapshot)
    // 只有「没有更新改动」时才用返回值覆盖表单：
    // 否则会把用户在等待期间做的修改冲掉（这是本功能第一版真实踩到的缺陷）。
    if (!dirty.value) apply(r)
    ok.value = true
    msg.value = r && r.fullySilent
      ? '已保存：所有 Agent 都不会再向你确认。'
      : '已保存。'
    toast('已保存权限设置')
  } catch (e) {
    ok.value = false
    msg.value = '保存失败：' + e.message
  } finally {
    saving.value = false
    if (dirty.value) {
      dirty.value = false
      // 用最新状态再存一次（不 await，避免在 finally 里递归）
      save()
    }
  }
}

// 用 watch 而不是 @change 驱动保存。
//
// 为什么改：`@change` 在有 v-model 的 checkbox/radio 上不保证拿到最新值
// （原生 change 可能先于 Vue 的 model 更新），连点两处时会漏掉第二次——
// 表现为「点了没反应」。watch 监听的是已经同步好的响应式状态，天然没有这个问题。
let ready = false
watch(
  () => [form.mode, form.allowDestructive, form.syncToExternal],
  () => { if (ready) save() },
  { flush: 'post' }
)

onMounted(async () => {
  await load()
  ready = true
})

onMounted(load)
</script>

<style scoped>
.perm-pane { display: flex; flex-direction: column; gap: 14px; max-width: 860px; }
.card { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 10px; padding: 14px 16px; }
.card-title { font-size: 13.5px; font-weight: 600; margin-bottom: 8px; }
.card-head { display: flex; align-items: center; justify-content: space-between; font-size: 13.5px; font-weight: 600; margin-bottom: 6px; }
.desc { font-size: 12px; color: var(--text-dim); line-height: 1.8; margin: 0 0 10px; }
.desc b { color: var(--text); }

.modes { display: flex; flex-direction: column; gap: 6px; margin-bottom: 12px; }
.mode {
  display: flex; align-items: flex-start; gap: 9px; padding: 9px 11px;
  border: 1px solid var(--border); border-radius: 8px; cursor: pointer;
}
.mode:hover { border-color: var(--border-strong); background: rgba(255,255,255,.02); }
.mode.on { border-color: var(--accent); background: rgba(79,140,255,.1); }
.mode input { margin-top: 3px; accent-color: var(--accent); }
.mode-body { display: flex; flex-direction: column; gap: 2px; }
.mode-name { font-size: 12.5px; font-weight: 600; display: flex; align-items: center; gap: 6px; }
.mode-desc { font-size: 11.5px; color: var(--text-dim); line-height: 1.6; }
.tag-full {
  font-size: 9.5px; font-weight: 500; padding: 0 5px; border-radius: 4px;
  color: var(--amber); border: 1px solid rgba(210,153,34,.5);
}

.hint-box {
  font-size: 12px; line-height: 1.85; border-radius: 8px; padding: 9px 12px; margin-bottom: 10px;
}
.hint-box.warn { color: var(--amber); background: rgba(210,153,34,.08); border: 1px solid rgba(210,153,34,.32); }
.hint-box.ok { color: var(--green); background: rgba(63,185,80,.08); border: 1px solid rgba(63,185,80,.32); }
.hint-box code { background: rgba(0,0,0,.3); border: none; padding: 0 4px; }

.switch-row { display: flex; align-items: center; gap: 12px; padding: 8px 0; border-top: 1px solid var(--border); }
.sw-info { display: flex; flex-direction: column; gap: 2px; flex: 1; }
.sw-info b { font-size: 12.5px; }
.sw-info .dim { font-size: 11px; color: var(--text-dim); line-height: 1.6; }
.switch { position: relative; width: 38px; height: 21px; flex-shrink: 0; }
.switch input { position: absolute; opacity: 0; width: 100%; height: 100%; margin: 0; cursor: pointer; }
.switch .knob {
  position: absolute; inset: 0; background: #2c3240; border-radius: 11px;
  transition: background .15s; pointer-events: none;
}
.switch .knob::after {
  content: ''; position: absolute; top: 3px; left: 3px; width: 15px; height: 15px;
  background: #c9d1e0; border-radius: 50%; transition: transform .15s;
}
.switch input:checked + .knob { background: var(--accent); }
.switch input:checked + .knob::after { transform: translateX(17px); background: #fff; }

.msg { font-size: 11.5px; line-height: 1.7; margin: 10px 0 0; }
.msg.ok { color: var(--green); }
.msg.bad { color: var(--red); }

.tbl-wrap { overflow: auto; }
table { width: 100%; border-collapse: collapse; font-size: 11.5px; }
th, td { text-align: left; padding: 6px 8px; border-bottom: 1px solid var(--border); vertical-align: top; }
th { color: var(--text-dim); font-weight: 500; font-size: 10.5px; }
.a-name { font-size: 12px; }
.tag {
  margin-left: 6px; font-size: 9px; padding: 0 5px; border-radius: 4px;
  background: rgba(79,140,255,.16); color: var(--accent);
}
td code { font-size: 11px; }
.note { color: var(--text-dim); line-height: 1.7; }
</style>