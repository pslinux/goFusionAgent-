<template>
  <div class="agentchat">
    <!-- 左：会话列表 -->
    <aside class="side" :class="{ collapsed: sideCollapsed }">
      <div class="side-head">
        <span class="side-title">会话<span v-if="sessions.length" class="side-count">{{ sessions.length }}</span></span>
        <button class="icon-btn" title="新建会话" @click="newSession">＋</button>
        <button class="icon-btn" :class="{ on: selectMode }"
                :title="selectMode ? '退出批量选择' : '批量选择（可多选后一次删除）'"
                @click="toggleSelectMode"><Icon name="check" :size="12" /></button>
        <button class="icon-btn" :title="sideCollapsed ? '展开' : '收起'" @click="sideCollapsed = !sideCollapsed">
          {{ sideCollapsed ? '»' : '«' }}
        </button>
      </div>
      <div v-show="!sideCollapsed" class="side-list scroll">
        <div v-for="s in sessions" :key="s.id" class="side-item"
             :data-testid="'side-' + s.id"
             :class="{ on: s.id === sessionId, picked: selected[s.id], selecting: selectMode }"
             @click="onItemClick(s.id)"
             :title="s.title + '\n' + s.workDir">
          <input v-if="selectMode" class="si-check" type="checkbox" :checked="!!selected[s.id]"
                 @click.stop="togglePick(s.id)" />
          <div class="si-title">{{ s.title || '(未命名)' }}</div>
          <div class="si-meta">
            <span>{{ s.messages }} 条</span>
            <span class="dot">·</span>
            <span>{{ shortTime(s.updatedAt) }}</span>
            <span v-if="s.parentId" class="forkmark" title="从其它会话分叉">⑂</span>
          </div>
          <button v-if="!selectMode" class="si-del" title="删除该会话" @click.stop="removeSession(s)"><Icon name="close" :size="12" /></button>
        </div>
        <div v-if="!sessions.length" class="side-empty">还没有会话<br />点 ＋ 开始</div>
      </div>
      <!-- 批量操作条：只在多选模式出现，避免误触 -->
      <div v-if="selectMode && !sideCollapsed" class="side-bulk">
        <span class="bulk-count">已选 {{ pickedIds.length }} 个</span>
        <button class="btn ghost sm" @click="pickAll">{{ allPicked ? '取消全选' : '全选' }}</button>
        <button class="btn danger sm" :disabled="!pickedIds.length" @click="removePicked">
          删除{{ pickedIds.length ? `（${pickedIds.length}）` : '' }}
        </button>
        <button class="btn ghost sm" @click="toggleSelectMode">取消</button>
      </div>
    </aside>

    <!-- 中：对话 -->
    <section class="main">
      <!-- 监察史巡检（紧凑态）：总管视角，一眼看到各 Agent/终端是否有故障 -->
      <div class="chat-inspector">
        <InspectorCard compact />
      </div>
      <header class="chat-head">
        <div class="ch-left">
          <span class="ch-ico"><Icon name="terminal" :size="15" /></span>
          <div class="ch-title">
            <b>{{ title || 'Fusion Agent' }}</b>
            <span class="ch-sub">
              {{ cwdLabel }} · {{ sessionId ? sessionId : '新会话' }}
              <span v-if="busy" class="busy">回复中…</span>
            </span>
          </div>
        </div>
        <div class="ch-right">
          <select v-model="mode" class="mode-sel" title="执行模式（对应 agy 的 --mode / Shift+Tab）" @change="applyMode">
            <option v-for="m in modes" :key="m.id" :value="m.id">{{ m.label }}</option>
          </select>
          <select v-model="model" class="model-sel" title="模型（provider/model）" @change="applyModel">
            <option v-if="!models.length" :value="model">{{ model || '未配置模型' }}</option>
            <option v-for="m in models" :key="m" :value="m">{{ m }}</option>
          </select>
          <button class="btn ghost sm" title="压缩上下文（折叠较早对话为摘要）" @click="compact">压缩</button>
          <!-- v4.0.0：思考流开关（对齐 agy 的 /thinking）。只影响终端式显示，
               面板里的思考始终可折叠查看，所以这里用「流式」而不是「显示/隐藏」措辞。 -->
          <button class="btn ghost sm" :class="{ on: showThinking }" data-testid="toggle-thinking"
                  :title="showThinking
                    ? '思考流已开启：回答时实时展开模型思考。点此关闭（仍会归档）'
                    : '思考流已关闭：思考仍会归档，可展开查看。点此实时显示'"
                  @click="toggleThinking">
            {{ showThinking ? '思考流·开' : '思考流' }}
          </button>
          <input v-model.trim="compactAt" class="compact-at" data-testid="compact-at"
                 placeholder="压缩点 如 800K / 80%"
                 title="上下文到多少就自动压缩：可写 700000 / 800K / 0.5M / 80%；留空＝按比例（默认 75%）"
                 @change="applyCompactAt" />
          <button class="btn ghost sm" title="打检查点（可回退）" @click="checkpoint">检查点</button>
          <button class="btn ghost sm" title="导出当前会话" @click="exportSession">导出</button>
          <button class="btn ghost sm danger-text" title="删除当前会话（不可恢复）"
                  :disabled="!sessionId" @click="removeCurrent">删除</button>
          <button v-if="busy" class="btn danger sm" @click="stop">停止</button>
          <!-- 「全部同意」（v3.4.0）：会话级放行开关。
               与「允许一次 / 本次会话都允许」的区别：那两个只对同类操作生效，
               换个文件或换条命令又会问；这里打开后常规操作一律不再打断。
               高危命令仍会问，除非再点「连高危也放行」。 -->
          <button class="btn sm allow-all" :class="{ on: perm.allowAll }"
                  data-testid="perm-allowall"
                  :title="perm.allowAll
                    ? '已全部同意（本会话）：常规操作不再询问。点此恢复逐个确认'
                    : '全部同意：本会话不再逐个询问常规操作（高危命令仍会问）'"
                  @click="toggleAllowAll()">
            {{ perm.allowAll ? '已全部同意' : '全部同意' }}
          </button>
          <button v-if="perm.allowAll && !perm.fullySilent" class="btn sm danger-text"
                  data-testid="perm-allowall-danger"
                  title="连高危命令（rm -rf /、format、curl|sh…）也不再询问"
                  @click="toggleAllowAll(true)">连高危也放行</button>
        </div>
      </header>

      <!-- 本轮步骤进度（update_steps）：对标 agy 1.5.16 状态行的 N/M + 清单。
           全部结束后自动隐藏，避免长期占位；点击可展开完整清单。 -->
      <div v-if="steps.total > 0 && !steps.allDone" class="stepbar" data-testid="stepbar">
        <button class="sb-toggle" :title="stepsExpanded ? '收起步骤清单' : '展开步骤清单'"
                @click="stepsExpanded = !stepsExpanded">
          <span class="chev" :class="{ open: stepsExpanded }"><Icon name="chevron-right" :size="11" /></span> {{ steps.label || `${steps.done}/${steps.total} steps` }}
        </button>
        <div class="sb-track" :title="`${steps.done}/${steps.total} 已完成`">
          <div class="sb-fill" :style="{ width: pct(steps.done, steps.total) }"></div>
        </div>
        <span class="sb-cur" :title="steps.current || ''">{{ steps.current || '' }}</span>
      </div>
      <div v-if="stepsExpanded && steps.total > 0" class="steplist" data-testid="steplist">
        <div v-if="steps.earlier" class="sl-more">⋮ {{ steps.earlier }} 条更早的步骤</div>
        <div v-for="s in steps.checklist" :key="s.id" class="sl-row" :class="s.status">
          <span class="sl-mark">{{ { pending: '○', in_progress: '◐', done: '●', skipped: '–', failed: '✕' }[s.status] || '○' }}</span>
          <span class="sl-title">{{ s.title }}</span>
          <span v-if="s.note" class="sl-note" :title="s.note">{{ s.note }}</span>
        </div>
        <div v-if="steps.more" class="sl-more">⋮ 还有 {{ steps.more }} 条</div>
      </div>

      <!-- 消息区 -->
      <div ref="scroller" class="msgs scroll">
        <div v-if="!messages.length && !streaming" class="welcome">
          <h2>Fusion Agent</h2>
          <p class="w-sub">
            内置自研 Agent，已吸收 Antigravity CLI 1.5.10 的全部能力，<b>无需任何 Google 登录</b>：
            模型全部来自你在「模型网关」里配置的提供方（任意 OpenAI / Anthropic / Gemini 兼容上游）。
          </p>
          <div class="w-grid">
            <div class="w-card" v-for="s in starters" :key="s.t" @click="useStarter(s.p)">
              <div class="wc-t">{{ s.t }}</div>
              <div class="wc-d">{{ s.d }}</div>
            </div>
          </div>
          <p class="w-tips">
            <kbd>Enter</kbd> 发送 · <kbd>Shift</kbd>+<kbd>Enter</kbd> 换行 · 行首 <code>/</code> 命令 ·
            <code>@文件</code> 引用 · <code>!命令</code> 直跑 shell
          </p>
        </div>

        <div v-for="(m, idx) in messages" :key="idx" class="msg" :class="'role-' + m.role">
          <div class="avatar">{{ avatarOf(m.role) }}</div>
          <div class="bubble">
            <div v-if="m.compressed" class="compressed-tag">已压缩的历史摘要</div>
            <div v-if="m.role === 'user'" class="user-text">{{ m.content }}</div>
            <div v-else-if="m.role === 'tool'" class="tool-result">
              <div class="tr-head">
                <span class="tr-name"><Icon name="settings" :size="12" /> {{ m.name || 'tool' }}</span>
                <button class="tr-toggle" @click="toggleTool(idx)">
                  {{ openTools[idx] ? '收起' : '展开' }}
                </button>
              </div>
              <pre v-show="openTools[idx]" class="tr-body">{{ m.content }}</pre>
            </div>
            <template v-else>
              <div v-if="m.thinking" class="thinking">
                <button class="th-toggle" @click="toggleThink(idx)">
                  {{ openThink[idx] ? '▾' : '▸' }} 思考过程
                </button>
                <pre v-show="openThink[idx]" class="th-body">{{ m.thinking }}</pre>
              </div>
              <MarkdownMessage v-if="m.content" :text="m.content" />
              <div v-for="(c, ci) in (m.toolCalls || [])" :key="ci" class="toolcall">
                <span class="tc-name"><Icon name="settings" :size="12" /> {{ c.name }}</span>
                <code class="tc-args">{{ shortArgs(c.args) }}</code>
              </div>
            </template>
          </div>
        </div>

        <!-- 流式中的当前回复 -->
        <div v-if="streaming" class="msg role-assistant">
          <div class="avatar"><Icon name="terminal" :size="16" /></div>
          <div class="bubble">
            <div v-if="streamThinking" class="thinking">
              <button class="th-toggle" @click="showStreamThink = !showStreamThink">
                {{ showStreamThink ? '▾' : '▸' }} 思考过程
              </button>
              <pre v-show="showStreamThink" class="th-body">{{ streamThinking }}</pre>
            </div>
            <div v-for="(t, i) in liveTools" :key="'lt' + i" class="toolcall">
              <span class="tc-name"><Icon name="settings" :size="12" /> {{ t.name }}</span>
              <code class="tc-args">{{ shortArgs(t.args) }}</code>
            </div>
            <MarkdownMessage v-if="streamText" :text="streamText" />
            <div v-else-if="!streamThinking" class="typing"><span></span><span></span><span></span></div>
          </div>
        </div>

        <!-- 权限确认卡片 -->
        <div v-if="approval" class="approval">
          <div class="ap-head">
            <span class="ap-risk" :class="approval.risk">{{ riskLabel(approval.risk) }}</span>
            <b>{{ approval.title }}</b>
          </div>
          <pre v-if="approval.detail" class="ap-detail">{{ approval.detail }}</pre>
          <pre v-if="approval.diff" class="ap-diff">{{ approval.diff }}</pre>
          <div class="ap-actions">
            <button class="btn sm" @click="replyApproval(true, false)">允许一次</button>
            <button class="btn ghost sm" @click="replyApproval(true, true)">本次会话都允许（同类）</button>
            <button class="btn sm allow-all" data-testid="approval-allowall"
                    title="本会话常规操作全部同意，不再逐个询问（高危命令仍会问）"
                    @click="replyApproval(true, false, { allowAll: true })">全部同意</button>
            <button class="btn sm" data-testid="approval-allowall-danger"
                    title="本会话连高危命令也放行（rm -rf / 之类不再询问）"
                    @click="replyApproval(true, false, { allowAll: true, allowAllDanger: true })">全部同意（含高危）</button>
            <button class="btn danger sm" @click="replyApproval(false, false)">拒绝</button>
          </div>
          <p v-if="perm.allowAll" class="ap-note">
            已开启「全部同意」，常规操作不会再问；这张卡片只会在**高危命令**（或禁用了高危放行时）出现。
          </p>
        </div>
      </div>

      <!-- 底部：清单/任务/MCP 折叠条 + 输入框 -->
      <div class="dock">
        <div class="dock-tabs">
          <!-- 折叠条本身可折叠：长会话里它占的是一条输入框高度，能收起来更省地方 -->
          <button class="dock-fold" :class="{ off: dock }"
                  :title="dock ? '收起底部面板' : '展开底部面板'" @click="dock = dock ? '' : 'todo'">
            {{ dock ? '▾' : '▸' }}
          </button>
          <button class="dock-tab" :class="{ on: dock === 'todo' }" @click="dock = dock === 'todo' ? '' : 'todo'">
            <Icon name="check" :size="12" /> 清单<span v-if="todos.length" class="badge">{{ doneCount }}/{{ todos.length }}</span>
          </button>
          <button class="dock-tab" :class="{ on: dock === 'tasks' }" @click="dock = dock === 'tasks' ? '' : 'tasks'">
            ⏱ 后台<span v-if="tasks.length" class="badge">{{ tasks.length }}</span>
          </button>
          <button class="dock-tab" :class="{ on: dock === 'skills' }" @click="dock = dock === 'skills' ? '' : 'skills'">
            <Icon name="cpu" :size="12" /> 技能<span v-if="skills.length" class="badge">{{ skills.length }}</span>
          </button>
          <button class="dock-tab" :class="{ on: dock === 'mcp' }" @click="dock = dock === 'mcp' ? '' : 'mcp'">
            <Icon name="link" :size="12" /> MCP<span v-if="mcp.length" class="badge">{{ mcp.length }}</span>
          </button>
          <button class="dock-tab" :class="{ on: dock === 'cp' }" @click="dock = dock === 'cp' ? '' : 'cp'">
            <Icon name="panel-right" :size="12" /> 检查点<span v-if="checkpoints.length" class="badge">{{ checkpoints.length }}</span>
          </button>
          <button class="dock-tab" :class="{ on: dock === 'tools' }" @click="toggleToolsDock">
            <Icon name="settings" :size="12" /> 工具<span v-if="tools.length" class="badge">{{ tools.length }}</span>
          </button>
          <span class="dock-stat">{{ tokens.prompt }} in / {{ tokens.completion }} out</span>
        </div>
        <div v-if="dock" class="dock-body">
          <template v-if="dock === 'todo'">
            <div v-for="t in todos" :key="t.id" class="todo-row" :class="t.status">
              <span class="ts-mark">{{ { pending: '○', in_progress: '◐', done: '●' }[t.status] || '○' }}</span>
              <span class="ts-text">{{ t.text }}</span>
            </div>
            <div v-if="!todos.length" class="dock-empty">模型还没列清单。长任务时它会用 todo_write 分步推进。</div>
          </template>
          <template v-else-if="dock === 'tasks'">
            <div v-for="t in tasks" :key="t.id" class="task-row">
              <span class="tk-id">{{ t.id }}</span>
              <span class="tk-status" :class="t.status">{{ t.status }}</span>
              <span class="tk-cmd">{{ t.command }}</span>
              <button v-if="t.status === 'running'" class="btn danger sm" @click="killTask(t.id)">终止</button>
            </div>
            <div v-if="!tasks.length" class="dock-empty">没有后台任务（长命令会自动转后台）。</div>
          </template>
          <template v-else-if="dock === 'skills'">
            <div class="dock-head">
              <span class="dock-hint">
                技能来自项目 <code>.fusion/skills</code>、用户 <code>~/.fusion/skills</code>、
                跨工具 <code>~/.agents/skills</code> 与已启用插件。
              </span>
              <button class="btn ghost sm" title="从 VS Code / CodeBuddy / Claude / Gemini 等导入技能" @click="openSkillImport">
                <Icon name="download" :size="12" /> 导入技能
              </button>
            </div>
            <!-- 来源明细：以前只说「来自哪几处」，用户不知道到底扫到了没有。
                 现在逐个来源报数量，0 也显示 —— 「扫了但没东西」和「没扫」是两回事。 -->
            <div v-if="skillRoots.length" class="skill-roots">
              <span v-for="r in skillRoots" :key="r.dir" class="sr-chip" :class="{ empty: r.count === '0' }"
                    :title="r.dir">
                {{ r.label }} <b>{{ r.count }}</b>
              </span>
            </div>
            <div v-for="s in skills" :key="s" class="chip">{{ s }}</div>
            <div v-if="!skills.length" class="dock-empty">
              没有 skills。新增：<code>&lt;项目&gt;/.fusion/skills/&lt;名字&gt;/SKILL.md</code>（可用 YAML front matter 写 name/description），
              或点上方「导入技能」从已装的编辑器/Agent 里搬过来。
            </div>
          </template>
          <template v-else-if="dock === 'tools'">
            <div class="dock-head">
              <span class="dock-hint">
                共 {{ tools.length }} 个工具。<b>点参数</b>可插入到输入框，省得手打。
              </span>
              <input v-model.trim="toolFilter" class="tool-filter" placeholder="筛选工具名/说明…" />
              <button class="btn ghost sm" :disabled="toolsLoading" @click="loadTools">
                {{ toolsLoading ? '读取中…' : '刷新' }}
              </button>
            </div>
            <div v-for="t in filteredTools" :key="t.name" class="tool-row">
              <div class="tl-head">
                <code class="tl-name">{{ t.name }}</code>
                <span class="tl-desc">{{ t.description }}</span>
                <button class="btn ghost sm" title="把示例参数插入输入框" @click="useTool(t)">插入</button>
              </div>
              <div v-if="(t.params || []).length" class="tl-params">
                <span v-for="p in t.params" :key="p" class="tl-param" @click="insertParam(p)">{{ p }}</span>
              </div>
            </div>
            <div v-if="!filteredTools.length" class="dock-empty">
              {{ tools.length ? '没有匹配的工具。' : '工具列表为空：点「刷新」从后端读取（/api/agent/tools）。' }}
            </div>
          </template>
          <template v-else-if="dock === 'mcp'">
            <div v-for="s in mcp" :key="s.name" class="mcp-row">
              <span class="mc-name">{{ s.name }}</span>
              <span class="mc-status" :class="s.status">{{ s.status }}</span>
              <span v-if="s.tools !== undefined" class="mc-tools">{{ s.tools }} 个工具</span>
              <span v-if="s.error" class="mc-err">{{ s.error }}</span>
            </div>
            <div v-if="!mcp.length" class="dock-empty">
              没有 MCP 服务。在 <code>{{ home }}/settings.json</code> 的 <code>mcpServers</code> 里添加后重启会话。
            </div>
          </template>
          <template v-else-if="dock === 'cp'">
            <div v-for="(c, i) in checkpoints" :key="i" class="cp-row">
              <span class="cp-label">{{ c.label }}</span>
              <span class="cp-meta">{{ c.at }} · {{ c.keepItems || c.messageLen }} 条</span>
              <button class="btn ghost sm" @click="rewind(i)">回退到这里</button>
            </div>
            <div v-if="!checkpoints.length" class="dock-empty">还没有检查点。点上方「检查点」即可打一个。</div>
          </template>
        </div>

        <div class="composer">
          <div v-if="slashHint.length && input.startsWith('/')" class="slash-pop">
            <div v-for="c in slashHint" :key="c.name" class="sp-item" @click="applySlash(c)">
              <b>{{ c.name }}</b>
              <span class="sp-args">{{ c.args }}</span>
              <span class="sp-desc">{{ c.desc }}</span>
            </div>
          </div>
          <textarea ref="inputEl" v-model="input" class="input" rows="1"
                    :placeholder="busy ? '正在回复…（可点停止）' : '问点什么，或用 / 查看命令；@文件 引用；!命令 直跑'"
                    @keydown="onKey" @input="autoGrow"></textarea>
          <div class="composer-right">
            <button class="btn ghost sm" title="插入文件引用" @click="pickFile">@</button>
            <button class="btn sm" :disabled="busy || !input.trim()" @click="send">发送</button>
          </div>
        </div>
        <div v-if="error" class="err-bar" @click="error = ''">{{ error }}</div>
      </div>
    </section>
  </div>
</template>

<script setup>
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { agentApi, parseSSE } from '../api/agent'
import { api } from '../api'
import { state } from '../store'
import { toast, confirmBox, tryLock, unlock } from '../ui/feedback'
import { openSkillImport, skillImportDlg } from '../ui/skillImport'
import InspectorCard from '../components/InspectorCard.vue'
import MarkdownMessage from '../components/MarkdownMessage.js'
import Icon from '../components/Icon.vue'

const sessions = ref([])
const sessionId = ref('')
const title = ref('')
const messages = ref([])
const model = ref('')
const mode = ref('default')
const modes = ref([])
const models = ref([])
const home = ref('')
const tokens = reactive({ prompt: 0, completion: 0 })
const todos = ref([])
const tasks = ref([])
const skills = ref([])
const skillRoots = ref([])
/* 本轮执行步骤（update_steps，对标 agy 1.5.16 的实时清单）。
   与 todos 的分工：todos 是模型自己维护的待办，steps 是「本轮进度」，
   顶部进度条只读 steps —— 否则插一条待办就会让进度看起来倒退。 */
const steps = ref({ total: 0, done: 0, label: '', checklist: [], allDone: true, earlier: 0, more: 0 })
const stepsExpanded = ref(false)
// v4.0.0：思考流开关与压缩点。都从 /api/agent/state 里读，改完立即回写后端。
const showThinking = ref(false)
const compactAt = ref('')
function pct(done, total) {
  if (!total) return '0%'
  return Math.round((done / total) * 100) + '%'
}
// 工具面板：从 /api/agent/tools 读到的原始定义 + 本地筛选词
const tools = ref([])
const toolsLoading = ref(false)
const toolFilter = ref('')
const filteredTools = computed(() => {
  const kw = toolFilter.value.toLowerCase()
  const list = tools.value
  if (!kw) return list
  return list.filter(t =>
    (t.name || '').toLowerCase().includes(kw) || (t.description || '').toLowerCase().includes(kw))
})
const mcp = ref([])
const checkpoints = ref([])
const commands = ref([])
const busy = ref(false)
const error = ref('')
const sideCollapsed = ref(false)
// 批量选择：勾选框只在 selectMode 打开时出现，避免平时误触
const selectMode = ref(false)
const selected = reactive({})
const dock = ref('')
const input = ref('')
const inputEl = ref(null)
const scroller = ref(null)

const streaming = ref(false)
const streamText = ref('')
const streamThinking = ref('')
const liveTools = ref([])
const showStreamThink = ref(false)
const approval = ref(null)
// 「全部同意」状态（会话级）。来源：/api/agent/state 的 permission 字段，
// 以及 /api/agent/permissions 的读写。默认全部关闭（保守默认，D-279）。
const perm = reactive({ allowAll: false, allowAllDanger: false, fullySilent: false, warning: '' })
const abortCtl = ref(null)
const openTools = reactive({})
const openThink = reactive({})

const pickedIds = computed(() => sessions.value.filter(s => selected[s.id]).map(s => s.id))
const allPicked = computed(() => sessions.value.length > 0 && pickedIds.value.length === sessions.value.length)

const cwdLabel = computed(() => {
  const p = state.currentDir || ''
  const parts = p.split(/[\\/]/).filter(Boolean)
  return parts.length ? parts[parts.length - 1] : p || '（未选择目录）'
})
const doneCount = computed(() => todos.value.filter(t => t.status === 'done').length)
const slashHint = computed(() => {
  const q = input.value.trim()
  if (!q.startsWith('/')) return []
  const name = q.split(/\s/)[0]
  if (q.includes(' ')) return []
  const low = name.toLowerCase()
  // 别名也参与匹配：/cs 能补出 /search，否则「同义命令」在界面上等于不存在
  // （用户不会去猜 /search 是 /codesearch 的正式名）。
  return commands.value.filter(c =>
    c.name.toLowerCase().startsWith(low) ||
    (c.aliases || []).some(a => a.toLowerCase().startsWith(low))
  ).slice(0, 8)
})

const starters = [
  { t: '看一下这个项目', d: '让它先读目录与 README，给出结构概览', p: '先看一下这个项目的结构：读 README 和主要源码目录，说明它是做什么的、怎么跑起来。' },
  { t: '修一个 bug', d: '描述现象，它会先定位再改', p: '我遇到一个问题：\n\n现象：\n复现步骤：\n期望：\n\n请先定位原因再改，改完说明改了什么。' },
  { t: '加个功能', d: '按最小改动实现并自测', p: '帮我实现一个功能：\n\n需求：\n\n要求：改动最小、保留现有风格，完成后跑一下相关测试。' },
  { t: '解释这段代码', d: '用 @文件 引用给它看', p: '解释一下 @' }
]

function avatarOf(role) {
  // 角色符号保持单字符：它们要和其他行内文本对齐，SVG 反而更难对齐
  return { user: '›', assistant: '◆', tool: '·' }[role] || '·'
}

function shortTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const now = new Date()
  const sameDay = d.toDateString() === now.toDateString()
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  if (sameDay) return `${hh}:${mm}`
  return `${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`
}

function shortArgs(args) {
  const s = String(args || '')
  return s.length > 160 ? s.slice(0, 160) + '…' : s
}

function riskLabel(risk) {
  return { low: '低风险', medium: '需确认', high: '高风险' }[risk] || '需确认'
}

async function loadTools() {
  toolsLoading.value = true
  try {
    const r = await agentApi.tools({ sessionId: sessionId.value, dir: state.currentDir || '' })
    // 后端给的是 JSON Schema；这里提取「参数名 + 是否必填」用于展示与插入
    tools.value = (r.items || []).map(t => {
      const props = t.parameters?.properties || {}
      const required = new Set(t.parameters?.required || [])
      return {
        name: t.name,
        description: t.description || '',
        params: Object.keys(props).map(k => required.has(k) ? k + '*' : k)
      }
    })
  } catch (e) {
    error.value = '读取工具失败：' + e.message
  } finally {
    toolsLoading.value = false
  }
}

// toggleToolsDock 首次展开工具面板时自动拉取（避免每次进页面都请求）
function toggleToolsDock() {
  if (dock.value === 'tools') { dock.value = ''; return }
  dock.value = 'tools'
  if (!tools.value.length) loadTools()
}

// useTool 把「工具名 + 必填参数骨架」插入输入框。
//
// 不做真正的直接执行：绕开模型直接跑工具会绕过权限确认与上下文，
// 属于把安全边界挖个洞。这里只降低「手打参数名」的成本。
function useTool(t) {
  const required = (t.params || []).filter(p => p.endsWith('*')).map(p => p.replace(/\*$/, ''))
  const body = required.length
    ? required.map(k => `${k}=`).join(' ')
    : ''
  const prefix = `请调用工具 ${t.name}${body ? '，参数：' + body : ''}`
  input.value = (input.value ? input.value.trimEnd() + '\n' : '') + prefix
  autoGrow()
  nextTick(() => inputEl.value?.focus())
  toast(`已插入 ${t.name} 的调用模板`)
}

function insertParam(p) {
  const name = String(p).replace(/\*$/, '')
  input.value += (input.value && !/\s$/.test(input.value) ? ' ' : '') + name + '='
  autoGrow()
  nextTick(() => inputEl.value?.focus())
}

function toggleTool(i) { openTools[i] = !openTools[i] }
function toggleThink(i) { openThink[i] = !openThink[i] }

async function loadSessions() {
  try {
    const res = await agentApi.sessions()
    sessions.value = res.items || []
    // 清掉已不存在的勾选，避免「选了 5 个，实际只剩 2 个」的错觉
    const alive = new Set(sessions.value.map(s => s.id))
    for (const id of Object.keys(selected)) {
      if (!alive.has(id)) delete selected[id]
    }
  } catch (e) { /* 首次可能为空 */ }
}

// ---------- 删除会话 ----------

// onItemClick：普通模式点开会话；多选模式点一下是「勾/不勾」
function onItemClick(id) {
  if (selectMode.value) {
    togglePick(id)
    return
  }
  openSession(id)
}

function togglePick(id) {
  if (selected[id]) delete selected[id]
  else selected[id] = true
}

function pickAll() {
  if (allPicked.value) {
    for (const s of sessions.value) delete selected[s.id]
    return
  }
  for (const s of sessions.value) selected[s.id] = true
}

function toggleSelectMode() {
  selectMode.value = !selectMode.value
  if (!selectMode.value) {
    for (const id of Object.keys(selected)) delete selected[id]
  }
}

// 删除后当前会话若被删掉，就切到剩下最近的一个（或留空），
// 否则界面会停留在一个已经不存在的 sessionId 上，下一次发送 404。
async function afterDelete(removedIds) {
  await loadSessions()
  const gone = new Set(removedIds)
  if (!gone.has(sessionId.value)) {
    await refreshState()
    return
  }
  sessionId.value = ''
  title.value = ''
  messages.value = []
  checkpoints.value = []
  tokens.prompt = 0
  tokens.completion = 0
  if (sessions.value.length) {
    await openSession(sessions.value[0].id)
  } else {
    await refreshState()
  }
}

async function removeSession(s) {
  const ok = await confirmBox({
    title: '删除会话',
    message: `确定删除「${s.title || s.id}」？\n\n这会移除该会话的全部消息与检查点，且无法恢复。\n（建议先「导出」留一份 Markdown）`,
    confirmText: '删除',
    danger: true
  })
  if (!ok) return
  if (!tryLock('agentchat.remove:' + s.id)) return
  try {
    await agentApi.removeSession(s.id)
    toast('已删除会话')
    await afterDelete([s.id])
  } catch (e) {
    toast('删除失败：' + e.message, 'error')
  } finally {
    unlock('agentchat.remove:' + s.id)
  }
}

async function removeCurrent() {
  if (!sessionId.value) return
  await removeSession({
    id: sessionId.value,
    title: title.value,
    messages: messages.value.length
  })
}

async function removePicked() {
  const ids = pickedIds.value
  if (!ids.length) return
  const ok = await confirmBox({
    title: `删除 ${ids.length} 个会话`,
    message: `确定删除选中的 ${ids.length} 个会话？\n\n全部消息与检查点都会移除，且无法恢复。`,
    confirmText: `删除 ${ids.length} 个`,
    danger: true
  })
  if (!ok) return
  // 同步占位（确认框之后的 await 已经让出过微任务，这里必须同步判断）
  if (!tryLock('agentchat.removePicked')) return
  try {
    const res = await agentApi.removeSessions(ids)
    const done = res.count ?? (res.deleted || []).length
    const miss = (res.missing || []).length
    const bad = Object.keys(res.failed || {}).length
    let msg = `已删除 ${done} 个会话`
    if (miss) msg += `，${miss} 个已不存在`
    if (bad) msg += `，${bad} 个失败`
    toast(msg, bad ? 'error' : 'ok')
    if (res.wasRunning?.length) {
      toast(`${res.wasRunning.length} 个会话正在回复，已强制停止`, 'info')
    }
    toggleSelectMode()
    await afterDelete(ids)
  } catch (e) {
    toast('批量删除失败：' + e.message, 'error')
  } finally {
    unlock('agentchat.removePicked')
  }
}

async function refreshState() {
  try {
    const s = await agentApi.state({ sessionId: sessionId.value, dir: state.currentDir || '' })
    sessionId.value = s.sessionId || sessionId.value
    title.value = s.title || title.value
    model.value = s.model || model.value
    mode.value = s.mode || mode.value
    modes.value = (s.modes || []).map(m => ({ id: m.id, label: `${m.name}（${m.id}）` }))
    models.value = s.models || []
    home.value = s.home || ''
    todos.value = s.todos || []
    tasks.value = s.tasks || []
    skills.value = s.skills || []
    skillRoots.value = s.skillRoots || []
    if (s.steps) steps.value = s.steps
    if (typeof s.showThinking === 'boolean') showThinking.value = s.showThinking
    if (typeof s.compactAt === 'string') compactAt.value = s.compactAt
    mcp.value = s.mcp || []
    checkpoints.value = s.checkpoints || []
    commands.value = s.commands || []
    tokens.prompt = s.tokens?.prompt || 0
    tokens.completion = s.tokens?.completion || 0
    busy.value = !!s.busy
    // 顶栏「全部同意」按钮要能反映服务端真实状态（刷新页面 / 换标签后仍准确）
    applyPermState(s.permission)
  } catch (e) {
    error.value = '状态读取失败：' + e.message
  }
}

async function openSession(id) {
  if (busy.value) { toast('当前会话还在回复，先停止或等待完成'); return }
  try {
    const res = await agentApi.resume(id, { dir: state.currentDir || '' })
    sessionId.value = res.sessionId
    title.value = res.title
    messages.value = res.messages || []
    model.value = res.model
    mode.value = res.mode || 'default'
    tokens.prompt = res.promptTokens || 0
    tokens.completion = res.completionTokens || 0
    checkpoints.value = res.checkpoints || []
    await refreshState()
    scrollBottom()
  } catch (e) {
    error.value = '打开会话失败：' + e.message
  }
}

async function newSession() {
  if (busy.value) { toast('当前会话还在回复'); return }
  // 防重入必须【同步】判断 + 同步占位。
  //
  // 教训（E2E 实测）：原先写成 `await once(key, fn)`，但 once 内部
  // 第一行才 set 标记，而 `await` 本身会让出到微任务队列——
  // 连点 5 次时 5 个调用都在「还没 set 标记」的窗口里通过了检查，
  // 结果真的创建了 5 个会话。改成「先同步 tryLock，再 await 业务」。
  if (!tryLock('agentchat.newSession')) return
  try {
    const res = await agentApi.createSession({ dir: state.currentDir || '' })
    sessionId.value = res.sessionId
    title.value = res.title
    messages.value = []
    model.value = res.model
    mode.value = res.mode || 'default'
    tokens.prompt = 0
    tokens.completion = 0
    checkpoints.value = []
    await loadSessions()
    await refreshState()
    nextTick(() => inputEl.value?.focus())
  } catch (e) {
    error.value = '新建会话失败：' + e.message
  } finally {
    unlock('agentchat.newSession')
  }
}

function scrollBottom() {
  nextTick(() => {
    const el = scroller.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

function autoGrow() {
  const el = inputEl.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = Math.min(el.scrollHeight, 200) + 'px'
}

function onKey(e) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    send()
  }
  // Esc 中断当前回复（对齐 agy 的 escape interrupt）
  if (e.key === 'Escape' && busy.value) {
    e.preventDefault()
    stop()
  }
}

function useStarter(p) {
  input.value = p
  autoGrow()
  nextTick(() => inputEl.value?.focus())
}

async function pickFile() {
  const dir = state.currentDir
  if (!dir) { toast('先在左侧选择一个目录'); return }
  try {
    const res = await api.tree(dir)
    const files = (res.items || []).filter(i => !i.isDir).slice(0, 12)
    if (!files.length) { toast('该目录没有文件'); return }
    const names = files.map(f => f.name).join('、')
    input.value += (input.value && !input.value.endsWith(' ') ? ' ' : '') + '@'
    toast('可引用：' + names)
    nextTick(() => inputEl.value?.focus())
  } catch (e) {
    toast('读取目录失败：' + e.message)
  }
}

async function send() {
  const text = input.value.trim()
  if (!text || busy.value) return

  // 纯斜杠命令：走后端命令接口，不进模型
  if (text.startsWith('/') && !text.startsWith('/skill')) {
    input.value = ''
    autoGrow()
    try {
      const res = await agentApi.slash({ sessionId: sessionId.value, dir: state.currentDir || '', line: text })
      if (res.sessionId) sessionId.value = res.sessionId
      if (res.error) {
        messages.value.push({ role: 'tool', name: 'slash', content: res.error })
      } else if (res.output) {
        messages.value.push({ role: 'tool', name: 'slash ' + text.split(/\s/)[0], content: res.output })
      }
      if (res.model) model.value = res.model
      if (res.mode) mode.value = res.mode
      await refreshState()
      scrollBottom()
    } catch (e) {
      error.value = '命令失败：' + e.message
    }
    return
  }

  input.value = ''
  autoGrow()
  messages.value.push({ role: 'user', content: text })
  scrollBottom()

  streaming.value = true
  streamText.value = ''
  streamThinking.value = ''
  liveTools.value = []
  approval.value = null
  busy.value = true
  error.value = ''

  const ctl = new AbortController()
  abortCtl.value = ctl

  try {
    const res = await agentApi.chat({
      sessionId: sessionId.value,
      dir: state.currentDir || '',
      model: model.value,
      mode: mode.value,
      prompt: text
    }, ctl.signal)

    await parseSSE(res, (ev) => {
      switch (ev.type) {
        case 'session':
          try {
            const meta = JSON.parse(ev.text || '{}')
            if (meta.sessionId) sessionId.value = meta.sessionId
            if (meta.title) title.value = meta.title
          } catch (e) { /* ignore */ }
          break
        case 'text':
          streamText.value += ev.text || ''
          scrollBottom()
          break
        case 'thinking':
          streamThinking.value += ev.text || ''
          break
        case 'steps':
          // 步骤清单快照：直接覆盖（后端是唯一真相），不做增量合并。
          if (ev.steps) steps.value = ev.steps
          break
        case 'tool':
          if (ev.tool) liveTools.value.push({ name: ev.tool.name, args: ev.tool.args })
          break
        case 'tool_result':
          // Agent 写文件后通知左侧「Agent 生成」分组刷新。
          // 为什么不只在 end 时通知一次：长任务中途就会产出文件，
          // 用户想边跑边点开看，等到最后才出现等于这个分组没用。
          if (WRITE_TOOLS.has(ev.tool?.name || '')) notifyArtifactsChanged()
          break
        case 'approval': {
          let info = {}
          try { info = JSON.parse(ev.tool?.args || '{}') } catch (e) { /* ignore */ }
          approval.value = {
            id: ev.tool?.id,
            title: info.title || ev.text || '需要确认',
            detail: info.detail || '',
            diff: info.diff || '',
            risk: info.risk || 'medium'
          }
          scrollBottom()
          break
        }
        case 'retry':
          error.value = `上游重试（第 ${ev.attempt} 次）：${ev.message || ''}`
          break
        case 'error':
          error.value = ev.message || '出错了'
          break
        case 'end':
          finishStream(ev)
          break
        default:
          break
      }
    })
  } catch (e) {
    if (e.name !== 'AbortError') {
      error.value = '对话失败：' + e.message
    }
  } finally {
    if (streaming.value) finishStream(null)
    busy.value = false
    abortCtl.value = null
  }
}

// 会落盘的工具：与 agentcore.ArtifactPaths 的清单保持一致。
// 只做「通知刷新」用，不做权限/展示判断——判断以后端为准。
const WRITE_TOOLS = new Set(['write_file', 'edit_file', 'multi_edit', 'apply_patch'])

function notifyArtifactsChanged() {
  window.dispatchEvent(new Event('fusionagent:artifacts-changed'))
}

function finishStream(endEv) {
  const text = streamText.value
  const think = streamThinking.value
  if (text || think || liveTools.value.length) {
    messages.value.push({
      role: 'assistant',
      content: text,
      thinking: think,
      toolCalls: liveTools.value.map(t => ({ name: t.name, args: t.args }))
    })
  }
  streaming.value = false
  streamText.value = ''
  streamThinking.value = ''
  liveTools.value = []
  approval.value = null
  if (endEv && endEv.text) {
    try {
      const tail = JSON.parse(endEv.text)
      if (tail.promptTokens !== undefined) tokens.prompt = tail.promptTokens
      if (tail.completionTokens !== undefined) tokens.completion = tail.completionTokens
      if (tail.title) title.value = tail.title
    } catch (e) { /* ignore */ }
  }
  loadSessions()
  refreshState()
  // 一轮结束兜底再通知一次：写在 tool_result 之后的文件（如子代理产出）
  // 只有在这一刻才保证真的落盘了。
  notifyArtifactsChanged()
  scrollBottom()
}

function stop() {
  try { abortCtl.value?.abort() } catch (e) { /* ignore */ }
  streaming.value = false
  busy.value = false
}

// replyApproval 回传一次确认。
//
// extra.allowAll 是用户在这张卡片上直接选「全部同意」：
// 后端会把它变成**会话级**开关（不只是这一次），所以之后同类/不同类操作都不再问。
// 用对象参数而不是再加两个位置参数，避免调用点出现 replyApproval(true, false, true, false) 这种看不懂的调用。
async function replyApproval(allow, remember, extra = {}) {
  const cur = approval.value
  if (!cur) return
  approval.value = null
  try {
    const r = await agentApi.approve({
      sessionId: sessionId.value, id: cur.id, allow, remember,
      allowAll: !!extra.allowAll, allowAllDanger: !!extra.allowAllDanger
    })
    applyPermState(r?.permission)
    if (extra.allowAll) {
      toast(extra.allowAllDanger
        ? '已全部同意（含高危）：本会话不再询问'
        : '已全部同意：常规操作不再询问（高危仍会问）', 'ok', 3600)
    }
  } catch (e) {
    error.value = '确认失败：' + e.message
  }
}

// applyPermState 把后端返回的权限状态写进界面。
// 只接受可信字段，缺省值保持「关闭」——不能因为后端少给一个字段就把界面画成已放行。
function applyPermState(p) {
  if (!p) return
  perm.allowAll = !!p.allowAll
  perm.allowAllDanger = !!p.allowAllDanger
  perm.fullySilent = !!p.fullySilent
  perm.warning = p.warning || ''
}

// toggleAllowAll 顶栏开关：不经过确认卡片也能改。
// danger=true 表示「连高危也放行」（只有已开启全部同意时才有意义）。
async function toggleAllowAll(danger = false) {
  const next = danger ? true : !perm.allowAll
  try {
    const r = await agentApi.savePermission({
      sessionId: sessionId.value,
      dir: state.currentDir || '',
      allowAll: next,
      allowAllDanger: danger ? true : perm.allowAllDanger && next
    })
    applyPermState(r?.permission)
    if (!next) toast('已恢复逐个确认', 'info', 2600)
    else if (danger) toast('已放行高危命令：本会话不再询问', 'error', 4200)
    else toast('已全部同意：常规操作不再询问', 'ok', 3000)
    // 打开时若正好有一张卡片在等：用户的意图就是「都同意」，顺手把它放行，
    // 否则用户点了「全部同意」还得再点一次卡片上的「允许」，很别扭。
    if (next && approval.value) {
      const cur = approval.value
      approval.value = null
      try {
        await agentApi.approve({
          sessionId: sessionId.value, id: cur.id, allow: true, remember: false,
          allowAll: true, allowAllDanger: danger
        })
      } catch (e) { /* 卡片可能已超时，忽略 */ }
    }
  } catch (e) {
    error.value = '切换「全部同意」失败：' + e.message
  }
}

async function applyMode() {
  try {
    await agentApi.saveSettings({ sessionId: sessionId.value, mode: mode.value })
    toast('模式已切换：' + mode.value)
  } catch (e) {
    error.value = '切换模式失败：' + e.message
  }
}

async function applyModel() {
  try {
    await agentApi.saveSettings({ sessionId: sessionId.value, model: model.value })
    toast('模型已切换：' + model.value)
  } catch (e) {
    error.value = '切换模型失败：' + e.message
  }
}

// toggleThinking 开关终端式思考流（对齐 agy 的 /thinking on|off）。
// 失败时把按钮状态改回原值：只改本地会骗人（刷新后又变回去）。
async function toggleThinking() {
  const next = !showThinking.value
  try {
    await agentApi.saveSettings({ sessionId: sessionId.value, showThinking: next })
    showThinking.value = next
    toast(next ? '思考流已开启' : '思考流已关闭（思考仍会归档）')
  } catch (e) {
    error.value = '切换思考流失败：' + e.message
  }
}

// applyCompactAt 保存压缩点。空串＝按比例（清除显式阈值）。
// 后端会校验格式并回 400，这里把错误原样展示，不猜。
async function applyCompactAt() {
  try {
    await agentApi.saveSettings({ sessionId: sessionId.value, compactAt: compactAt.value || '' })
    toast(compactAt.value ? `压缩点已设为 ${compactAt.value}` : '压缩点已清除（按比例）')
  } catch (e) {
    error.value = '保存压缩点失败：' + e.message
    refreshState()
  }
}

async function compact() {
  try {
    const res = await agentApi.compact(sessionId.value, 0)
    toast(res.message || '已压缩')
    await openSession(sessionId.value)
  } catch (e) {
    error.value = '压缩失败：' + e.message
  }
}

async function checkpoint() {
  try {
    const res = await agentApi.checkpoint(sessionId.value, '')
    checkpoints.value = res.checkpoints || []
    toast('已打检查点')
  } catch (e) {
    error.value = '检查点失败：' + e.message
  }
}

async function rewind(idx) {
  if (!confirm(`回退到检查点「${checkpoints.value[idx]?.label || idx}」？之后的消息会被丢弃。`)) return
  try {
    const res = await agentApi.rewind(sessionId.value, idx)
    messages.value = res.messages || []
    checkpoints.value = res.checkpoints || checkpoints.value.slice(0, idx + 1)
    toast(res.message || '已回退')
    scrollBottom()
  } catch (e) {
    error.value = '回退失败：' + e.message
  }
}

async function exportSession() {
  try {
    const res = await agentApi.exportSession(sessionId.value, 'md')
    const blob = new Blob([res.content || ''], { type: 'text/markdown;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = (title.value || sessionId.value) + '.md'
    a.click()
    URL.revokeObjectURL(url)
    toast('已导出 Markdown')
  } catch (e) {
    error.value = '导出失败：' + e.message
  }
}

async function killTask(id) {
  try {
    const res = await agentApi.slash({ sessionId: sessionId.value, line: '/kill ' + id })
    toast(res.output || '已终止')
    await refreshState()
  } catch (e) {
    error.value = '终止失败：' + e.message
  }
}

function applySlash(c) {
  input.value = c.name + (c.args && !c.args.startsWith('[') ? ' ' : '')
  autoGrow()
  nextTick(() => inputEl.value?.focus())
}

// 导入技能后刷新技能列表：否则用户导完回到这里还是旧的
watch(() => skillImportDlg.version, () => { refreshState() })

watch(() => state.currentDir, async (dir) => {
  if (!dir) return
  // 切换目录时若当前会话属于别的目录，开一个新会话（避免在错误目录里读写）
  try {
    const res = await agentApi.state({ sessionId: sessionId.value, dir })
    if (res.sessionId !== sessionId.value) {
      sessionId.value = res.sessionId
      messages.value = []
    }
    await refreshState()
  } catch (e) { /* ignore */ }
})

onMounted(async () => {
  await loadSessions()
  await refreshState()
  if (!messages.value.length) {
    // 首次进入：若已有会话，自动打开最近的，方便「接着上次聊」
    if (sessions.value.length) await openSession(sessions.value[0].id)
  }
  nextTick(() => inputEl.value?.focus())
})
</script>

<style scoped>
.agentchat { display: flex; height: 100%; min-height: 0; background: var(--bg-panel); }

/* 侧栏 */
.side { width: 210px; border-right: 1px solid var(--border); display: flex; flex-direction: column; background: var(--bg-sidebar); flex-shrink: 0; }
.side.collapsed { width: 46px; }
.side-head { display: flex; align-items: center; gap: 4px; padding: 8px 8px 6px; border-bottom: 1px solid var(--border); }
.side-title { flex: 1; font-size: 11.5px; color: var(--text-dim); letter-spacing: .5px; display: flex; align-items: center; gap: 5px; }
.side-count { font-size: 10px; color: var(--text-mute); background: rgba(255,255,255,.06); border-radius: 8px; padding: 0 5px; line-height: 14px; }
.icon-btn { background: transparent; border: 1px solid var(--border); color: var(--text-dim); border-radius: 6px; width: 22px; height: 22px; line-height: 1; font-size: 12px; }
.icon-btn:hover { border-color: var(--accent); color: var(--accent); }
.icon-btn.on { border-color: var(--accent); color: var(--accent); background: rgba(79,140,255,.14); }
.side-list { flex: 1; overflow-y: auto; padding: 4px; }
.side-item { position: relative; padding: 7px 8px; border-radius: 6px; cursor: pointer; border: 1px solid transparent; margin-bottom: 2px; }
.side-item:hover { background: rgba(255,255,255,.03); }
.side-item.on { background: rgba(79,140,255,.12); border-color: rgba(79,140,255,.35); }
.side-item.picked { background: rgba(79,140,255,.18); border-color: rgba(79,140,255,.5); }
.side-item.selecting { padding-left: 26px; }
.si-check { position: absolute; left: 7px; top: 11px; width: 13px; height: 13px; accent-color: var(--accent); cursor: pointer; }
.si-del {
  position: absolute; right: 4px; top: 6px; width: 18px; height: 18px; line-height: 1;
  background: transparent; border: 1px solid transparent; border-radius: 5px;
  color: var(--text-mute); font-size: 11px; cursor: pointer; opacity: 0; transition: opacity .12s;
}
.side-item:hover .si-del { opacity: 1; }
.si-del:hover { color: var(--red); border-color: rgba(248,81,73,.55); background: rgba(248,81,73,.1); }
.side-bulk {
  display: flex; align-items: center; gap: 5px; flex-wrap: wrap;
  padding: 7px 6px; border-top: 1px solid var(--border); background: rgba(79,140,255,.06);
}
.bulk-count { font-size: 10.5px; color: var(--text-dim); margin-right: auto; }
.side-bulk .btn { padding: 3px 7px; font-size: 11px; }
.danger-text { color: var(--red); }
.danger-text:hover:not(:disabled) { border-color: rgba(248,81,73,.55); background: rgba(248,81,73,.1); }
.si-title { font-size: 12.5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.si-meta { font-size: 10.5px; color: var(--text-mute); margin-top: 2px; display: flex; gap: 4px; align-items: center; }
.si-meta .dot { opacity: .5; }
.forkmark { color: var(--accent); }
.side-empty { padding: 18px 8px; text-align: center; color: var(--text-mute); font-size: 11.5px; line-height: 1.7; }

/* 主区 */
.main { flex: 1; display: flex; flex-direction: column; min-width: 0; min-height: 0; }
.chat-inspector { padding: 8px 10px 0; }
.chat-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 8px 12px; border-bottom: 1px solid var(--border); flex-wrap: wrap; }
.ch-left { display: flex; align-items: center; gap: 8px; min-width: 0; }
.ch-ico { font-size: 16px; }
.ch-title { display: flex; flex-direction: column; min-width: 0; }
.ch-title b { font-size: 13px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 320px; }
.ch-sub { font-size: 10.5px; color: var(--text-mute); }
.busy { color: var(--amber); margin-left: 6px; }
.ch-right { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.mode-sel, .model-sel { font-size: 11.5px; padding: 4px 6px; max-width: 190px; }
.mode-sel { max-width: 150px; }

/* 消息 */
.msgs { flex: 1; overflow-y: auto; padding: 14px 16px 6px; }
.welcome { max-width: 760px; margin: 24px auto; }
.welcome h2 { font-size: 22px; margin-bottom: 8px; }
.w-sub { color: var(--text-dim); font-size: 12.5px; line-height: 1.8; }
.w-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 10px; margin: 18px 0 10px; }
.w-card { border: 1px solid var(--border); border-radius: 8px; padding: 10px 12px; cursor: pointer; background: rgba(255,255,255,.015); }
.w-card:hover { border-color: var(--accent); background: rgba(79,140,255,.06); }
.wc-t { font-size: 12.5px; font-weight: 600; }
.wc-d { font-size: 11.5px; color: var(--text-dim); margin-top: 3px; }
.w-tips { font-size: 11.5px; color: var(--text-mute); margin-top: 8px; }

.msg { display: flex; gap: 9px; margin-bottom: 14px; align-items: flex-start; }
.avatar { width: 24px; height: 24px; flex-shrink: 0; display: flex; align-items: center; justify-content: center; font-size: 14px; }
.bubble { flex: 1; min-width: 0; font-size: 13px; }
.role-user .bubble { background: rgba(79,140,255,.10); border: 1px solid rgba(79,140,255,.22); border-radius: 8px; padding: 8px 11px; }
.user-text { white-space: pre-wrap; word-break: break-word; }
.compressed-tag { font-size: 10.5px; color: var(--amber); margin-bottom: 4px; }

/* 思考过程 */
.thinking { margin-bottom: 6px; }
/* 步骤进度条（update_steps）：一条细线 + 当前步骤，不额外占一行高度 */
.stepbar {
  display: flex; align-items: center; gap: 8px;
  padding: 4px 12px; border-bottom: 1px solid var(--border);
  background: rgba(79,140,255,.04); font-size: 11.5px;
}
.compact-at {
  width: 132px; font-size: 11.5px; padding: 3px 7px;
  background: #0e1116; color: var(--text); border: 1px solid var(--border);
  border-radius: 6px;
}
.compact-at:focus { outline: none; border-color: var(--accent); }
.sb-toggle {
  background: transparent; border: 0; color: var(--text-dim);
  cursor: pointer; font-size: 11.5px; white-space: nowrap; padding: 0;
}
.sb-toggle:hover { color: var(--text); }
.sb-track {
  flex: 1 1 120px; max-width: 260px; height: 4px; border-radius: 2px;
  background: rgba(255,255,255,.08); overflow: hidden;
}
.sb-fill { height: 100%; background: var(--green); transition: width .25s ease; }
.sb-cur {
  flex: 1 1 auto; color: var(--text-mute);
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.steplist {
  border-bottom: 1px solid var(--border); background: #0b0d11;
  padding: 6px 12px; max-height: 180px; overflow: auto;
}
.sl-row { display: flex; gap: 6px; font-size: 11.5px; padding: 1px 0; align-items: baseline; }
.sl-mark { width: 12px; flex: 0 0 12px; color: var(--text-mute); }
.sl-title { flex: 1 1 auto; }
.sl-note {
  color: var(--text-mute); max-width: 46%;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.sl-row.done .sl-title { color: var(--text-mute); }
.sl-row.done .sl-mark { color: var(--green); }
.sl-row.in_progress .sl-title { color: var(--text); font-weight: 600; }
.sl-row.in_progress .sl-mark { color: var(--accent); }
.sl-row.failed .sl-title, .sl-row.failed .sl-mark { color: var(--red, #f85149); }
.sl-row.skipped .sl-title { color: var(--text-mute); text-decoration: line-through; }
.sl-more { font-size: 11px; color: var(--text-mute); padding: 1px 0 1px 18px; }
/* 技能来源明细：0 个也显示（灰一点），用来区分「扫了没有」与「没扫」 */
.skill-roots { display: flex; flex-wrap: wrap; gap: 4px; margin-bottom: 6px; }
.sr-chip {
  font-size: 11px; padding: 1px 6px; border-radius: 9px;
  border: 1px solid var(--border); color: var(--text-dim);
}
.sr-chip b { color: var(--text); }
.sr-chip.empty { opacity: .5; }
.th-toggle { background: transparent; border: 0; color: var(--text-mute); font-size: 11px; padding: 0; }
.th-toggle:hover { color: var(--accent); }
.th-body { margin-top: 4px; font-size: 11.5px; color: var(--text-mute); background: #0e1116; border: 1px solid var(--border); border-radius: 6px; padding: 7px 9px; white-space: pre-wrap; max-height: 240px; overflow: auto; }

/* 工具 */
.toolcall { display: flex; gap: 6px; align-items: baseline; font-size: 11.5px; color: var(--text-dim); margin: 4px 0; flex-wrap: wrap; }
.tc-name { color: var(--accent); }
.tc-args { font-size: 11px; max-width: 100%; overflow-wrap: anywhere; }
.tool-result { border: 1px solid var(--border); border-radius: 7px; background: #0e1116; padding: 6px 9px; margin-bottom: 8px; }
.tr-head { display: flex; justify-content: space-between; align-items: center; }
.tr-name { font-size: 11.5px; color: var(--text-dim); }
.tr-toggle { background: transparent; border: 0; color: var(--text-mute); font-size: 10.5px; }
.tr-toggle:hover { color: var(--accent); }
.tr-body { margin-top: 5px; font-size: 11px; white-space: pre-wrap; max-height: 320px; overflow: auto; color: var(--text-dim); }

/* 输入 */
.dock { border-top: 1px solid var(--border); background: var(--bg-sidebar); padding: 6px 10px 9px; }
.dock-tabs { display: flex; gap: 4px; align-items: center; flex-wrap: wrap; margin-bottom: 5px; }
.dock-tab { background: transparent; border: 1px solid transparent; color: var(--text-mute); font-size: 11px; padding: 2px 7px; border-radius: 5px; }
.dock-tab:hover { color: var(--text); background: rgba(255,255,255,.04); }
.dock-tab.on { color: var(--accent); background: rgba(79,140,255,.10); border-color: rgba(79,140,255,.3); }
.badge { margin-left: 4px; background: rgba(255,255,255,.08); border-radius: 8px; padding: 0 5px; font-size: 10px; }
.dock-stat { margin-left: auto; font-size: 10.5px; color: var(--text-mute); }
.dock-body { border: 1px solid var(--border); border-radius: 7px; padding: 7px 9px; margin-bottom: 6px; max-height: 190px; overflow-y: auto; background: #0e1116; }
.dock-empty { color: var(--text-mute); font-size: 11.5px; line-height: 1.7; }
/* 折叠条内的小标题行：左侧说明 + 右侧操作（如「导入技能」） */
.dock-head {
  display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
  padding-bottom: 6px; margin-bottom: 4px; border-bottom: 1px dashed var(--border);
}
.dock-hint { font-size: 10.5px; color: var(--text-mute); margin-right: auto; }
.dock-hint code { font-size: 10px; }
/* 折叠条开关：小三角，只在有面板展开时朝下 */
.dock-fold {
  background: transparent; border: 1px solid transparent; color: var(--text-mute);
  font-size: 10px; width: 18px; padding: 0; border-radius: 4px; cursor: pointer;
}
.dock-fold:hover { color: var(--accent); border-color: var(--border); }
/* 工具面板 */
.tool-filter {
  background: #0b0d11; border: 1px solid var(--border); border-radius: 6px;
  color: var(--text); font-size: 11px; padding: 3px 8px; width: 150px;
}
.tool-filter:focus { outline: none; border-color: var(--accent); }
.tool-row { padding: 5px 0; border-bottom: 1px dashed rgba(255,255,255,.05); }
.tool-row:last-child { border-bottom: none; }
.tl-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.tl-name { font-size: 11.5px; color: var(--accent); }
.tl-desc { font-size: 11px; color: var(--text-dim); flex: 1; min-width: 120px; }
.tl-params { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 3px; }
.tl-param {
  font-size: 10px; font-family: ui-monospace, Consolas, monospace;
  color: var(--text-mute); border: 1px solid var(--border); border-radius: 4px;
  padding: 0 5px; cursor: pointer;
}
.tl-param:hover { color: var(--accent); border-color: rgba(79,140,255,.5); }
.todo-row { display: flex; gap: 6px; font-size: 11.5px; padding: 1px 0; }
.todo-row.done .ts-text { color: var(--text-mute); text-decoration: line-through; }
.todo-row.in_progress .ts-text { color: var(--amber); }
.task-row, .mcp-row, .cp-row { display: flex; gap: 7px; align-items: center; font-size: 11.5px; padding: 2px 0; }
.tk-id { color: var(--accent); font-family: Consolas, monospace; }
.tk-status { font-size: 10.5px; padding: 0 5px; border-radius: 4px; background: rgba(255,255,255,.07); }
.tk-status.running { color: var(--green); }
.tk-status.failed { color: var(--red); }
.tk-cmd { flex: 1; color: var(--text-dim); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.mc-name { color: var(--accent); }
.mc-status.running { color: var(--green); }
.mc-status.failed { color: var(--red); }
.mc-err { color: var(--red); font-size: 10.5px; }
.cp-label { flex: 1; }
.cp-meta { color: var(--text-mute); font-size: 10.5px; }
.chip { display: inline-block; border: 1px solid var(--border); border-radius: 10px; padding: 1px 8px; font-size: 11px; margin: 2px 4px 2px 0; color: var(--text-dim); }

.composer { display: flex; gap: 6px; align-items: flex-end; position: relative; }
.input { flex: 1; min-height: 34px; max-height: 200px; line-height: 1.6; padding: 7px 10px; resize: none; }
.composer-right { display: flex; gap: 4px; padding-bottom: 1px; }
.slash-pop { position: absolute; bottom: 100%; left: 0; right: 90px; background: var(--bg-elev); border: 1px solid var(--border-strong); border-radius: 7px; box-shadow: var(--shadow); max-height: 230px; overflow-y: auto; margin-bottom: 4px; z-index: 20; }
.sp-item { display: flex; gap: 6px; align-items: baseline; padding: 5px 9px; cursor: pointer; font-size: 11.5px; }
.sp-item:hover { background: rgba(79,140,255,.10); }
.sp-args { color: var(--text-mute); }
.sp-desc { color: var(--text-dim); margin-left: auto; }
.err-bar { margin-top: 5px; color: var(--red); font-size: 11.5px; cursor: pointer; }

/* 权限确认 */
.approval { border: 1px solid rgba(210,153,34,.5); background: rgba(210,153,34,.07); border-radius: 8px; padding: 10px 12px; margin: 6px 0 14px; }
.ap-head { display: flex; gap: 8px; align-items: center; font-size: 12.5px; margin-bottom: 6px; }
.ap-risk { font-size: 10px; padding: 1px 6px; border-radius: 4px; background: rgba(255,255,255,.09); }
.ap-risk.high { background: rgba(248,81,73,.18); color: #ff8b84; }
.ap-risk.medium { background: rgba(210,153,34,.18); color: var(--amber); }
.ap-risk.low { background: rgba(63,185,80,.16); color: var(--green); }
.ap-detail { font-size: 11.5px; color: var(--text-dim); white-space: pre-wrap; background: #0e1116; border: 1px solid var(--border); border-radius: 6px; padding: 6px 8px; max-height: 180px; overflow: auto; }
.ap-diff { margin-top: 6px; font-size: 11px; white-space: pre-wrap; background: #0e1116; border: 1px solid var(--border); border-radius: 6px; padding: 6px 8px; max-height: 220px; overflow: auto; color: var(--text-dim); }
.ap-actions { display: flex; gap: 6px; margin-top: 8px; flex-wrap: wrap; }
/* 「全部同意」：平时是中性按钮，开启后高亮（用户必须一眼看出「现在不再问」） */
.allow-all { border-color: rgba(79,140,255,.45); }
.allow-all.on {
  color: var(--green); border-color: rgba(63,185,80,.6);
  background: rgba(63,185,80,.12);
}
.ap-note {
  margin: 8px 0 0; font-size: 11.5px; color: var(--amber); line-height: 1.7;
}

.typing { display: inline-flex; gap: 3px; padding: 3px 0; }
.typing span { width: 5px; height: 5px; border-radius: 50%; background: var(--text-mute); animation: blink 1.2s infinite; }
.typing span:nth-child(2) { animation-delay: .2s; }
.typing span:nth-child(3) { animation-delay: .4s; }
@keyframes blink { 0%, 60%, 100% { opacity: .25; } 30% { opacity: 1; } }

/* Markdown */
:deep(.md) { line-height: 1.72; word-break: break-word; }
:deep(.md p) { margin: 0 0 8px; }
:deep(.md h2), :deep(.md h3), :deep(.md h4) { margin: 14px 0 6px; }
:deep(.md ul), :deep(.md ol) { margin: 4px 0 8px 20px; }
:deep(.md li) { margin: 2px 0; }
:deep(.md code) { font-size: 11.5px; }
:deep(.md pre.md-code) { background: #0b0d11; border: 1px solid var(--border); border-radius: 7px; padding: 9px 11px; overflow-x: auto; margin: 6px 0 10px; position: relative; }
:deep(.md pre.md-code code) { background: transparent; border: 0; padding: 0; font-size: 11.5px; line-height: 1.6; }
:deep(.md blockquote) { border-left: 3px solid var(--border-strong); padding-left: 10px; color: var(--text-dim); margin: 6px 0; }
:deep(.md hr) { border: 0; border-top: 1px solid var(--border); margin: 12px 0; }
:deep(.md a) { color: var(--accent); }
:deep(.md table.md-table) { border-collapse: collapse; margin: 6px 0 10px; font-size: 11.5px; }
:deep(.md table.md-table th), :deep(.md table.md-table td) { border: 1px solid var(--border); padding: 4px 8px; }
:deep(.md table.md-table th) { background: rgba(255,255,255,.03); }
</style>