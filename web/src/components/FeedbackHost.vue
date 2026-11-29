<template>
  <!-- 全局提示条 -->
  <div class="toasts">
    <TransitionGroup name="toast">
      <div v-for="t in ui.toasts" :key="t.id" class="toast" :class="t.type" @click="dismiss(t.id)">
        <span class="ico">{{ t.type === 'error' ? '✕' : t.type === 'info' ? 'ℹ' : '✓' }}</span>
        <span class="msg">{{ t.message }}</span>
      </div>
    </TransitionGroup>
  </div>

  <!-- 全局确认框 -->
  <Transition name="fade">
    <div v-if="ui.confirm" class="mask" @click.self="settleConfirm(false)">
      <div ref="dlgEl" class="dialog" role="dialog" aria-modal="true" :aria-label="ui.confirm.title" tabindex="-1">
        <h3>{{ ui.confirm.title }}</h3>
        <p v-if="ui.confirm.message">{{ ui.confirm.message }}</p>
        <div class="actions">
          <button class="btn ghost" @click="settleConfirm(false)">{{ ui.confirm.cancelText }}</button>
          <button class="btn" :class="{ danger: ui.confirm.danger }" @click="settleConfirm(true)">
            {{ ui.confirm.confirmText }}
          </button>
        </div>
      </div>
    </div>
  </Transition>
</template>

<script setup>
import { ui, dismiss, settleConfirm } from '../ui/feedback'
import { nextTick, ref, watch } from 'vue'

const dlgEl = ref(null)
// 确认框也要「打开即聚焦」：否则键盘用户按 Enter/Esc 时，
// 事件落在背后的元素上，看起来像「快捷键失灵」。
// 默认聚焦「取消」而不是「确定」——破坏性操作的默认动作应当是可撤销的那个。
watch(() => ui.confirm, async (c) => {
  if (!c) return
  await nextTick()
  const btns = dlgEl.value?.querySelectorAll('.actions .btn')
  const cancel = btns && btns[0]
  if (cancel) cancel.focus()
  else dlgEl.value?.focus()
})

function onKey(e) {
  if (!ui.confirm) return
  if (e.key === 'Escape') { e.preventDefault(); settleConfirm(false) }
  if (e.key === 'Enter') { e.preventDefault(); settleConfirm(true) }
}
window.addEventListener('keydown', onKey)
</script>

<style scoped>
.toasts {
  position: fixed; bottom: 20px; left: 50%; transform: translateX(-50%);
  display: flex; flex-direction: column; gap: 8px; z-index: 9000; pointer-events: none;
}
.toast {
  pointer-events: auto; cursor: pointer;
  display: flex; align-items: center; gap: 8px;
  background: #1b2130; border: 1px solid var(--border);
  color: var(--text); font-size: 12.5px; padding: 9px 14px; border-radius: 8px;
  box-shadow: 0 8px 24px rgba(0,0,0,.45); max-width: 520px;
}
.toast.ok { border-color: rgba(63,185,80,.55); }
.toast.ok .ico { color: var(--green); }
.toast.error { border-color: rgba(248,81,73,.6); }
.toast.error .ico { color: var(--red); }
.toast.info .ico { color: var(--accent); }
.toast .ico { font-weight: 700; }
.toast-enter-active, .toast-leave-active { transition: all .22s ease; }
.toast-enter-from, .toast-leave-to { opacity: 0; transform: translateY(10px); }

.mask {
  position: fixed; inset: 0; background: rgba(4,6,10,.62);
  display: flex; align-items: center; justify-content: center; z-index: 9100;
}
.dialog {
  background: var(--bg-panel); border: 1px solid var(--border); border-radius: 10px;
  padding: 20px 22px; min-width: 340px; max-width: 520px;
  box-shadow: 0 18px 50px rgba(0,0,0,.6);
}
.dialog h3 { font-size: 14px; margin-bottom: 10px; }
.dialog p { color: var(--text-dim); font-size: 12.5px; line-height: 1.7; margin-bottom: 16px; word-break: break-all; }
.dialog .actions { display: flex; justify-content: flex-end; gap: 10px; }
.fade-enter-active, .fade-leave-active { transition: opacity .16s ease; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>