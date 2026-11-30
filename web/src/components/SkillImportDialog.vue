<template>
  <Transition name="fade">
    <div v-if="dlg.open" ref="dialogEl" class="sk-mask" @click.self="close">
      <div class="sk-dlg" role="dialog" aria-modal="true" aria-label="导入技能" tabindex="-1">
        <div class="sk-head">
          <span class="sk-title"><Icon name="download" :size="14" /> 导入技能</span>
          <span class="sk-sub">从已装的编辑器 / Agent 里挑选技能导入，以插件形式安装</span>
          <button class="sk-x" title="关闭" @click="close">×</button>
        </div>

        <div class="sk-body">
          <!-- 第一步：选来源 -->
          <div class="sk-step">
            <span class="sk-step-no">1</span>
            <span class="sk-label">选择来源</span>
            <button class="btn ghost sm" :disabled="dlg.loading" @click="loadSources">
              {{ dlg.loading ? '检测中…' : '重新检测' }}
            </button>
          </div>

          <div v-if="dlg.loading" class="sk-empty">正在检测可导入来源…</div>
          <div v-else-if="!sources.length" class="sk-empty">
            没有检测到可导入来源。<br />
            支持：Claude Code / Gemini CLI / Codex / VS Code Copilot / VS Code 同步插件 / CodeBuddy。
          </div>

          <div v-else class="sk-sources">
            <button v-for="s in sources" :key="s.id" class="sk-src"
                    :class="{ off: !s.exists || !s.skillNum, on: activeSource === s.id }"
                    :disabled="!s.exists || !s.skillNum"
                    @click="pickSource(s)">
              <span class="sk-src-name">{{ s.name }}</span>
              <span v-if="s.exists" class="sk-badge" :class="{ ok: s.skillNum }">{{ s.skillNum }} 个</span>
              <span v-else class="sk-badge">未检测到</span>
            </button>
          </div>

          <!-- 自定义目录 -->
          <div class="sk-custom">
            <span class="sk-label">或指定目录</span>
            <input v-model="dlg.customDir" class="sk-input" placeholder="任意目录（递归查找 SKILL.md），如 D:\我的技能库" />
            <button class="btn ghost sm" :disabled="!dlg.customDir.trim() || dlg.loading" @click="listCustom">
              列出技能
            </button>
          </div>

          <!-- 第二步：勾选具体技能（600+ 个技能必须逐个选，不能全量导入） -->
          <div v-if="listed.length" class="sk-step">
            <span class="sk-step-no">2</span>
            <span class="sk-label">勾选要导入的技能（{{ pickedCount }}/{{ listed.length }}）</span>
            <input v-model.trim="kw" class="sk-input sm" placeholder="筛选名字/说明…" />
            <button class="btn ghost sm" @click="toggleAll">{{ allPicked ? '取消全选' : '全选' }}</button>
          </div>

          <div v-if="listed.length" class="sk-skills">
            <label v-for="it in filtered" :key="it.name" class="sk-skill"
                   :class="{ exists: it.exists, picked: !!picked[it.name] }">
              <input type="checkbox" :disabled="it.exists" :checked="!!picked[it.name]"
                     @change="togglePick(it.name)" />
              <div class="sk-skill-meta">
                <div class="sk-skill-name">
                  {{ it.name }}
                  <span v-if="it.exists" class="sk-badge">已导入</span>
                </div>
                <div v-if="it.description" class="sk-note">{{ it.description }}</div>
              </div>
            </label>
            <div v-if="!filtered.length" class="sk-empty">没有匹配「{{ kw }}」的技能。</div>
          </div>

          <div v-if="dlg.result" class="sk-result">
            <div v-if="dlg.result.count > 0" class="ok">
              已导入 {{ dlg.result.count }} 个：{{ (dlg.result.imported || []).join('、') }}
            </div>
            <div v-if="(dlg.result.skipped || []).length" class="dim">
              跳过 {{ dlg.result.skipped.length }} 个（同名已存在或无法读取）：{{ dlg.result.skipped.slice(0, 20).join('、') }}
              <span v-if="dlg.result.skipped.length > 20">…</span>
            </div>
            <div class="sk-note">{{ dlg.result.note }}</div>
          </div>

          <p v-if="dlg.msg" class="sk-msg" :class="dlg.msgType">{{ dlg.msg }}</p>
        </div>

        <div class="sk-foot">
          <span class="sk-dim">已导入的技能会出现在内置 Agent 的 skills 列表（skill_list / skill_view 可读）</span>
          <button class="btn ghost" @click="close">关闭</button>
          <button class="btn" :disabled="dlg.busy || !pickedCount" @click="doImport">
            {{ dlg.busy ? '导入中…' : `导入选中（${pickedCount}）` }}
          </button>
        </div>
      </div>
    </div>
  </Transition>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { toast } from '../ui/feedback'
import { skillImportDlg, bumpSkillVersion } from '../ui/skillImport'
import Icon from './Icon.vue'

const dlg = skillImportDlg
const sources = computed(() => dlg.sources || [])
const activeSource = ref('')
const listed = ref([])
const picked = reactive({})
const kw = ref('')

const filtered = computed(() => {
  const q = kw.value.toLowerCase()
  if (!q) return listed.value
  return listed.value.filter(it =>
    (it.name || '').toLowerCase().includes(q) || (it.description || '').toLowerCase().includes(q))
})
const pickedCount = computed(() => Object.keys(picked).filter(k => picked[k]).length)
const allPicked = computed(() => filtered.value.length > 0 && filtered.value.every(it => picked[it.name]))

function resetPicks() {
  for (const k of Object.keys(picked)) delete picked[k]
}

function togglePick(name) {
  picked[name] = !picked[name]
}

function toggleAll() {
  const on = !allPicked.value
  for (const it of filtered.value) {
    if (it.exists) continue
    picked[it.name] = on
  }
}

async function loadSources() {
  dlg.loading = true
  dlg.msg = ''
  try {
    const r = await api.skillImportSources()
    dlg.sources = r.sources || []
  } catch (e) {
    dlg.msg = '检测失败：' + e.message
    dlg.msgType = 'bad'
    dlg.sources = []
  } finally {
    dlg.loading = false
  }
}

// pickSource 列出该来源下的技能（只读，不写盘）
async function pickSource(s) {
  activeSource.value = s.id
  listed.value = []
  resetPicks()
  kw.value = ''
  await listSkills(s.id)
}

async function listCustom() {
  const dir = dlg.customDir.trim()
  if (!dir) return
  activeSource.value = 'dir:' + dir
  listed.value = []
  resetPicks()
  kw.value = ''
  await listSkills('dir:' + dir)
}

async function listSkills(source) {
  dlg.loading = true
  dlg.msg = ''
  try {
    const r = await api.importSkills({ source, list: true })
    listed.value = r.items || []
    if (!listed.value.length) {
      dlg.msg = '该来源下没有找到 SKILL.md'
      dlg.msgType = 'bad'
    }
  } catch (e) {
    dlg.msg = '列出失败：' + e.message
    dlg.msgType = 'bad'
    listed.value = []
  } finally {
    dlg.loading = false
  }
}

async function doImport() {
  const names = Object.keys(picked).filter(k => picked[k])
  if (!names.length) return
  dlg.busy = true
  dlg.msg = ''
  try {
    const r = await api.importSkills({ source: activeSource.value, names })
    dlg.result = r
    if (r.count > 0) {
      toast(`已导入 ${r.count} 个技能`)
      bumpSkillVersion()
    } else {
      toast('没有新技能被导入（可能已存在）', 'info', 3200)
    }
    // 重新列一次，把刚导入的标成「已导入」
    await listSkills(activeSource.value)
    resetPicks()
    await loadSources()
  } catch (e) {
    dlg.msg = '导入失败：' + e.message
    dlg.msgType = 'bad'
    toast('导入失败：' + e.message, 'error', 4200)
  } finally {
    dlg.busy = false
  }
}

function close() {
  dlg.open = false
}

// Esc 关闭 + Tab 焦点陷阱（与 PromptRulesDialog 同一套行为）。
// 模态弹窗如果没有键盘出口，纯键盘用户会被困住。
const dialogEl = ref(null)
let lastFocused = null

function onKey(e) {
  if (!dlg.open) return
  if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    close()
    return
  }
  if (e.key === 'Tab') {
    const root = dialogEl.value
    if (!root) return
    const list = Array.from(root.querySelectorAll(
      'button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])'
    )).filter(el => !el.disabled && el.offsetParent !== null)
    if (!list.length) return
    const first = list[0]
    const last = list[list.length - 1]
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault(); last.focus()
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault(); first.focus()
    }
  }
}

watch(() => dlg.open, async (v) => {
  if (v) {
    lastFocused = document.activeElement
    dlg.result = null
    dlg.msg = ''
    listed.value = []
    resetPicks()
    activeSource.value = ''
    loadSources()
    await nextTick()
    dialogEl.value?.focus()
    window.addEventListener('keydown', onKey, true)
  } else {
    window.removeEventListener('keydown', onKey, true)
    if (lastFocused && typeof lastFocused.focus === 'function') {
      try { lastFocused.focus() } catch (e) { /* ignore */ }
    }
  }
})

onBeforeUnmount(() => window.removeEventListener('keydown', onKey, true))
</script>

<style scoped>
.sk-mask {
  position: fixed; inset: 0; background: rgba(4,6,10,.62);
  display: flex; align-items: center; justify-content: center; z-index: 9150;
}
.sk-dlg {
  background: var(--bg-panel); border: 1px solid var(--border); border-radius: 12px;
  width: min(760px, 94vw); max-height: 90vh; display: flex; flex-direction: column;
  box-shadow: 0 20px 60px rgba(0,0,0,.65);
}
.sk-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; padding: 14px 18px; border-bottom: 1px solid var(--border); }
.sk-title { font-size: 14px; font-weight: 600; }
.sk-sub { font-size: 11px; color: var(--text-mute); flex: 1; }
.sk-x { background: transparent; border: none; color: var(--text-dim); font-size: 18px; cursor: pointer; }
.sk-x:hover { color: var(--red); }

.sk-body { padding: 14px 18px; overflow-y: auto; display: flex; flex-direction: column; gap: 12px; }
.sk-step { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.sk-step-no {
  width: 18px; height: 18px; border-radius: 50%; display: grid; place-items: center;
  background: rgba(79,140,255,.18); color: var(--accent); font-size: 10.5px; font-weight: 700;
}
.sk-label { font-size: 11.5px; color: var(--text-dim); }
.sk-empty { font-size: 12.5px; color: var(--text-dim); line-height: 1.9; padding: 6px 0; }

.sk-sources { display: flex; flex-wrap: wrap; gap: 8px; }
.sk-src {
  display: flex; align-items: center; gap: 7px; padding: 6px 11px;
  background: rgba(255,255,255,.02); border: 1px solid var(--border);
  border-radius: 8px; color: var(--text); font-size: 12px; cursor: pointer;
}
.sk-src:hover:not(.off), .sk-src.on { border-color: var(--accent); background: rgba(79,140,255,.12); }
.sk-src.off { opacity: .5; cursor: default; }
.sk-src-name { white-space: nowrap; }
.sk-badge {
  font-size: 10px; border: 1px solid var(--border); border-radius: 10px;
  padding: 0 6px; color: var(--text-mute);
}
.sk-badge.ok { color: var(--green); border-color: rgba(63,185,80,.45); }

.sk-custom { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.sk-input {
  flex: 1; min-width: 200px; background: #0b0d11; border: 1px solid var(--border);
  border-radius: 6px; color: var(--text); font-size: 12px; padding: 6px 9px;
}
.sk-input.sm { flex: 0 1 180px; min-width: 120px; }
.sk-input:focus { outline: none; border-color: var(--accent); }

.sk-skills {
  border: 1px solid var(--border); border-radius: 8px; background: #0e1116;
  max-height: 300px; overflow-y: auto; padding: 6px;
  display: flex; flex-direction: column; gap: 2px;
}
.sk-skill { display: flex; gap: 9px; align-items: flex-start; padding: 5px 7px; border-radius: 6px; cursor: pointer; }
.sk-skill:hover { background: rgba(255,255,255,.04); }
.sk-skill.exists { opacity: .5; cursor: default; }
.sk-skill input { margin-top: 3px; accent-color: var(--accent); }
.sk-skill-meta { min-width: 0; flex: 1; }
.sk-skill-name { font-size: 12px; display: flex; align-items: center; gap: 7px; flex-wrap: wrap; }
.sk-note { font-size: 10.5px; color: var(--text-mute); line-height: 1.55; }

.sk-result {
  background: rgba(79,140,255,.06); border: 1px solid rgba(79,140,255,.22);
  border-radius: 8px; padding: 10px 12px; font-size: 11.5px;
  display: flex; flex-direction: column; gap: 5px;
}
.sk-result .ok { color: var(--green); }
.sk-result .dim { color: var(--text-dim); }
.sk-msg { font-size: 11.5px; }
.sk-msg.ok { color: var(--green); }
.sk-msg.bad { color: var(--red); }

.sk-foot { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; padding: 12px 18px; border-top: 1px solid var(--border); }
.sk-foot .sk-dim { margin-right: auto; font-size: 11px; color: var(--text-mute); }
.fade-enter-active, .fade-leave-active { transition: opacity .16s ease; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>