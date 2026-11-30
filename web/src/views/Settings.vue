<template>
  <!-- 设置中心（v4.1.0）：把原来 4 个一级入口 + 1 个常驻按钮收成一个带分类的页面。
       设计依据（主流 Agent 产品的共同做法）：
         · 一级导航 ≤3 个，设置不占一级导航（Cursor/Windsurf/Claude 都走弹窗或 Gear）；
         · 分类按「用户要办的事」而不是「代码里的模块」命名
           （模型与网关 / Agent 与工具 / 提示词规则 / 审计与会话 / 安全与账号）；
         · 旧深链（state.view='gateway'|'agents'|'audit'|'security'）必须仍然有效，
           否则外部脚本与书签全废 —— 由 props.initial 映射保证。 -->
  <div class="settings" data-testid="settings-center">
    <aside class="set-nav">
      <div class="set-title"><Icon name="settings" :size="14" /> 设置</div>
      <button v-for="c in cats" :key="c.id" class="set-item"
              :class="{ on: cat === c.id }" :data-cat="c.id"
              :data-testid="'settings-cat-' + c.id"
              :title="c.hint" @click="pick(c.id)">
        <span class="si-ico"><Icon :name="c.icon" :size="15" /></span>
        <span class="si-txt">
          <b>{{ c.name }}</b>
          <small>{{ c.hint }}</small>
        </span>
      </button>
      <div class="set-foot">
        <span v-if="providers === 0" class="warn-line" data-testid="settings-no-provider">
          <Icon name="warning" :size="13" /> 还没有可用的模型提供方
        </span>
        <span v-else class="dim-line">{{ providers }} 个提供方已配置</span>
      </div>
    </aside>

    <section class="set-body">
      <GatewayConfig v-if="cat === 'gateway'" />
      <AgentConfig v-else-if="cat === 'agents'" />
      <!-- 提示词规则：原来是一个全局弹窗，这里复用同一个单例状态 -->
      <div v-else-if="cat === 'rules'" class="rules-host">
        <div class="page-head">
          <h2>提示词规则</h2>
          <p class="sub">对所有对话生效的团队规范 / 语气 / 技术栈禁忌。与「会话保持」互不影响。</p>
        </div>
        <div class="rules-card">
          <p class="rules-state">
            当前状态：<b :class="rulesDlg.enabled ? 'on' : 'off'">{{ rulesDlg.enabled ? '已启用' : '已关闭' }}</b>
            <span v-if="(rulesDlg.text || '').trim()" class="dim">· {{ (rulesDlg.text || '').trim().length }} 字</span>
          </p>
          <button class="btn" @click="openRules">打开规则编辑器</button>
          <p class="rules-hint">
            生效范围：{{ rulesDlg.scope === 'builtin' ? '仅内置 Agent' : '内置 Agent + 外部 CLI（写约定文件）' }}
          </p>
        </div>
      </div>
      <Audit v-else-if="cat === 'audit'" />
      <Security v-else />
    </section>
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { state } from '../store'
import GatewayConfig from '../views/GatewayConfig.vue'
import AgentConfig from '../views/AgentConfig.vue'
import Audit from '../views/Audit.vue'
import Security from '../views/Security.vue'
import { rulesDlg, loadRules } from '../ui/rules'
import Icon from '../components/Icon.vue'

const props = defineProps({
  // 初始分类：由 App 从旧 state.view 映射进来（深链兼容）
  initial: { type: String, default: 'gateway' }
})

const cat = ref(props.initial)

const cats = [
  { id: 'gateway', icon: 'link', name: '模型与网关', hint: '提供方、模型映射、连通性自检' },
  { id: 'agents', icon: 'terminal', name: 'Agent 与工具', hint: '外部 CLI 清单、内置 Agent、工具集' },
  { id: 'rules', icon: 'file-text', name: '提示词规则', hint: '对所有对话生效的团队规范' },
  { id: 'audit', icon: 'file-code', name: '审计与会话', hint: '操作流水、会话档案、导出' },
  { id: 'security', icon: 'settings', name: '安全与账号', hint: '登录、动态码、设备、Agent 权限' }
]

const providers = computed(() => (state.providers || []).filter((p) => p.enabled !== false).length)

watch(() => props.initial, (v) => { if (v) cat.value = v })

function pick(id) {
  cat.value = id
  // 分类是页内状态，不动 state.view（否则旧深链映射会打架）；
  // 但让 hash 能读到，便于刷新后回到同一分类。
  try { history.replaceState(null, '', '#settings/' + id) } catch (e) { /* ignore */ }
}

function openRules() {
  if (typeof window !== 'undefined') window.dispatchEvent(new CustomEvent('fusionagent:open-rules'))
}

onMounted(() => { try { loadRules() } catch (e) { /* 规则加载失败不阻塞设置页 */ } })
</script>

<style scoped>
.settings { display: flex; height: 100%; min-height: 0; background: var(--bg-panel); }

/* 左侧分类栏：比主导航更"重"（图标 + 两行说明），因为它承载的选项更多 */
.set-nav {
  width: 208px; flex-shrink: 0; display: flex; flex-direction: column;
  background: var(--bg-sidebar); border-right: 1px solid var(--border);
  padding: 10px 8px 8px;
}
.set-title {
  font-size: 11px; letter-spacing: .7px; text-transform: uppercase;
  color: var(--text-mute); padding: 2px 6px 8px;
}
.set-item {
  display: flex; align-items: flex-start; gap: 8px; width: 100%;
  padding: 7px 8px; margin-bottom: 2px;
  background: none; border: 1px solid transparent; border-radius: 7px;
  color: var(--text-dim); text-align: left; cursor: pointer;
}
.set-item:hover { background: rgba(255, 255, 255, .04); color: var(--text); }
.set-item.on {
  background: rgba(79, 140, 255, .13); border-color: rgba(79, 140, 255, .35); color: var(--text);
}
.si-ico { font-size: 13px; line-height: 1.5; flex-shrink: 0; }
.si-txt { display: flex; flex-direction: column; gap: 1px; min-width: 0; }
.si-txt b { font-size: 12.5px; font-weight: 600; }
.si-txt small {
  font-size: 10px; color: var(--text-mute); line-height: 1.35;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.set-foot { margin-top: auto; padding: 8px 6px 2px; font-size: 10.5px; }
.warn-line { color: var(--amber); }
.dim-line { color: var(--text-mute); }

.set-body { flex: 1; min-width: 0; overflow: auto; }

/* 提示词规则是个"薄"分类（只有开关 + 编辑器入口），给卡片而不是整页表单 */
.rules-host { padding: 16px 18px; }
.rules-host .page-head { margin-bottom: 12px; }
.rules-host .page-head h2 { margin: 0 0 4px; font-size: 15px; }
.rules-host .sub { margin: 0; font-size: 12px; color: var(--text-dim); }
.rules-card {
  max-width: 560px; padding: 14px 16px; border-radius: 9px;
  background: rgba(255, 255, 255, .02); border: 1px solid var(--border);
}
.rules-state { margin: 0 0 10px; font-size: 12.5px; }
.rules-state .on { color: var(--green); }
.rules-state .off { color: var(--text-mute); }
.rules-hint { margin: 10px 0 0; font-size: 11.5px; color: var(--text-mute); }
</style>