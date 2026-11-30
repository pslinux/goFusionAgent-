<template>
  <Transition name="fade">
    <div v-if="rulesDlg.open" ref="dialogEl" class="rules-mask" @click.self="close">
      <div class="rules-dlg" role="dialog" aria-modal="true" aria-label="提示词规则" tabindex="-1">
        <div class="rd-head">
          <span class="rd-title"><Icon name="file-text" :size="14" /> 提示词规则</span>
          <span class="rd-sub">对所有对话生效（内置 Agent 直接进系统提示；外部 CLI 写入其约定文件）</span>
          <button class="rd-x" title="关闭" @click="close">×</button>
        </div>

        <div class="rd-body">
          <label class="rd-switch">
            <input v-model="rulesDlg.enabled" type="checkbox" />
            <span>启用提示词规则</span>
            <small v-if="!rulesDlg.enabled">关闭后不会注入，已写入的区块会在下次打开终端时移除（不影响会话保持）</small>
          </label>

          <div class="rd-row">
            <span class="rd-label">生效范围</span>
            <label class="rd-rd"><input v-model="rulesDlg.scope" type="radio" value="all" /> 内置 Agent + 外部 CLI</label>
            <label class="rd-rd"><input v-model="rulesDlg.scope" type="radio" value="builtin" /> 仅内置 Agent</label>
          </div>

          <div class="rd-presets">
            <span class="rd-label">快速模板</span>
            <button v-for="p in RULE_PRESETS" :key="p.id" class="rd-preset" @click="applyPreset(p.id)">
              {{ p.label }}
            </button>
          </div>

          <div class="rd-editor">
            <div class="rd-editor-head">
              <span>{{ (rulesDlg.text || '').length }} 字符</span>
              <span class="rd-dim">建议 2000 字以内：太长会挤占真正的工作上下文</span>
            </div>
            <textarea ref="textEl" id="rules-text" v-model="rulesDlg.text" class="rd-text" rows="12"
                      placeholder="- 回答用中文，先给结论&#10;- 改动前先读文件，不要凭记忆猜&#10;- 不要引入新依赖除非我同意"></textarea>
          </div>

          <div v-if="rulesDlg.info" class="rd-info">
            <div><b>规则文件</b> <code>{{ rulesDlg.info.file || '（未启用时不落盘）' }}</code></div>
            <div>
              <b>目标文件</b>
              <code v-for="f in rulesDlg.info.targets || []" :key="f">{{ f }}</code>
              <span v-if="(rulesDlg.info.injected || []).length" class="ok">
                （已注入：{{ rulesDlg.info.injected.join('、') }}）
              </span>
              <span v-else class="dim">（当前目录未注入）</span>
            </div>
            <div v-if="rulesDlg.info.affectsCli === false" class="warn">
              当前范围是「仅内置 Agent」，因此不会写外部 CLI 的约定文件。
            </div>
          </div>

          <p v-if="rulesDlg.msg" class="rd-msg" :class="rulesDlg.msgType">{{ rulesDlg.msg }}</p>
        </div>

        <div class="rd-foot">
          <span class="rd-dim">保存后会立即对当前目录注入一次，不用等下一次开终端</span>
          <button class="btn ghost" @click="close">取消</button>
          <button class="btn" :disabled="rulesDlg.saving" @click="save">
            {{ rulesDlg.saving ? '保存中…' : '保存并注入' }}
          </button>
        </div>
      </div>
    </div>
  </Transition>
</template>

<script setup>
import { rulesDlg, RULE_PRESETS, applyPreset, saveRules } from '../ui/rules'
import { api } from '../api'
import { toast } from '../ui/feedback'
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import Icon from './Icon.vue'

const dialogEl = ref(null)
const textEl = ref(null)
// 记录打开前的焦点：关闭时还回去，避免焦点丢失到 <body>
let lastFocused = null

function close() {
  rulesDlg.open = false
}

// Esc 关闭：模态弹窗的基本契约。
// 之前完全没有键盘出口——纯键盘用户打开后就出不去了（E2E 抓到的真问题）。
function onKey(e) {
  if (!rulesDlg.open) return
  if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    close()
    return
  }
  // Tab 焦点陷阱：不处理的话 Tab 会跑到背后页面的按钮上，
  // 屏幕上看得见弹窗、键盘却在操作背后的东西，非常困惑。
  if (e.key === 'Tab') {
    const root = dialogEl.value
    if (!root) return
    const focusables = root.querySelectorAll(
      'button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])'
    )
    const list = Array.from(focusables).filter(el => !el.disabled && el.offsetParent !== null)
    if (!list.length) return
    const first = list[0]
    const last = list[list.length - 1]
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault()
      last.focus()
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault()
      first.focus()
    }
  }
}

watch(() => rulesDlg.open, async (open) => {
  if (open) {
    lastFocused = document.activeElement
    await nextTick()
    // 优先把焦点放到正文编辑区（用户最可能要改的东西）
    if (textEl.value) textEl.value.focus()
    else dialogEl.value?.focus()
    window.addEventListener('keydown', onKey, true)
  } else {
    window.removeEventListener('keydown', onKey, true)
    if (lastFocused && typeof lastFocused.focus === 'function') {
      try { lastFocused.focus() } catch (e) { /* 元素可能已被移除 */ }
    }
  }
})

onBeforeUnmount(() => window.removeEventListener('keydown', onKey, true))

async function save() {
  await saveRules(api, () => toast('提示词规则已保存'))
}
</script>

<style scoped>
.rules-mask {
  position: fixed; inset: 0; background: rgba(4,6,10,.62);
  display: flex; align-items: center; justify-content: center; z-index: 9150;
}
.rules-dlg {
  background: var(--bg-panel); border: 1px solid var(--border); border-radius: 12px;
  width: min(760px, 94vw); max-height: 88vh; display: flex; flex-direction: column;
  box-shadow: 0 20px 60px rgba(0,0,0,.65);
}
.rd-head {
  display: flex; align-items: center; gap: 10px; flex-wrap: wrap;
  padding: 14px 18px; border-bottom: 1px solid var(--border);
}
.rd-title { font-size: 14px; font-weight: 600; }
.rd-sub { font-size: 11px; color: var(--text-mute); flex: 1; }
.rd-x {
  background: transparent; border: none; color: var(--text-dim);
  font-size: 18px; line-height: 1; cursor: pointer; padding: 0 4px;
}
.rd-x:hover { color: var(--red); }

.rd-body { padding: 14px 18px; overflow-y: auto; display: flex; flex-direction: column; gap: 14px; }
.rd-switch { display: flex; align-items: center; gap: 9px; font-size: 12.5px; flex-wrap: wrap; }
.rd-switch small { color: var(--text-mute); font-size: 10.5px; }
.rd-row { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; font-size: 12.5px; }
.rd-label { font-size: 11.5px; color: var(--text-dim); min-width: 62px; }
.rd-rd { display: flex; align-items: center; gap: 5px; cursor: pointer; }
.rd-presets { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.rd-preset {
  background: rgba(79,140,255,.1); border: 1px solid rgba(79,140,255,.3);
  color: var(--accent); border-radius: 14px; padding: 3px 11px; font-size: 11.5px; cursor: pointer;
}
.rd-preset:hover { background: rgba(79,140,255,.2); }

.rd-editor { display: flex; flex-direction: column; gap: 6px; }
.rd-editor-head { display: flex; justify-content: space-between; font-size: 11px; color: var(--text-dim); }
.rd-text {
  width: 100%; background: #0b0d11; border: 1px solid var(--border); border-radius: 8px;
  color: var(--text); font-family: ui-monospace, Consolas, monospace; font-size: 12.5px;
  line-height: 1.65; padding: 11px 12px; resize: vertical; min-height: 160px;
}
.rd-text:focus { outline: none; border-color: var(--accent); }

.rd-info {
  background: rgba(79,140,255,.06); border: 1px solid rgba(79,140,255,.22);
  border-radius: 8px; padding: 10px 12px; font-size: 11.5px; color: var(--text-dim);
  display: flex; flex-direction: column; gap: 6px;
}
.rd-info b { color: var(--text); margin-right: 6px; }
.rd-info code {
  background: #0b0d11; border: 1px solid var(--border); border-radius: 4px;
  padding: 1px 6px; margin-right: 6px; color: #9ece6a; word-break: break-all;
}
.rd-info .ok { color: var(--green); }
.rd-info .warn { color: var(--amber); }
.rd-info .dim, .rd-dim { color: var(--text-mute); }
.rd-msg { font-size: 11.5px; }
.rd-msg.ok { color: var(--green); }
.rd-msg.bad { color: var(--red); }

.rd-foot {
  display: flex; align-items: center; gap: 10px; flex-wrap: wrap;
  padding: 12px 18px; border-top: 1px solid var(--border);
}
.rd-foot .rd-dim { margin-right: auto; font-size: 11px; }
.fade-enter-active, .fade-leave-active { transition: opacity .16s ease; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>