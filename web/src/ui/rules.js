import { reactive } from 'vue'

// 顶部「提示词规则」弹窗的共享状态。
//
// 为什么放在这里而不是 App.vue：面板顶部按钮、网关页的快捷入口、
// 技能/规则预览都需要读写同一份临时内容；用一个 minimal store 比
// 层层 props 更清楚，也便于测试。
export const rulesDlg = reactive({
  open: false,
  loading: false,
  saving: false,
  enabled: true,
  scope: 'all',
  text: '',
  msg: '',
  msgType: 'ok',
  // 注入状态（打开弹窗时拉一次）
  info: null,
  // 预置模板：用户不想从零写的时候点一下就有
  preset: ''
})

export const RULE_PRESETS = [
  {
    id: 'team',
    label: '团队协作规范',
    text: `- 回答与代码注释使用中文；变量名/函数名用英文。
- 改动前先读相关文件，不要凭记忆猜内容；改动要最小化。
- 提交前必须能通过现有测试；改了行为要补测试。
- 不要引入新依赖，除非我明确同意。`
  },
  {
    id: 'review',
    label: '严格代码审查',
    text: `- 先给风险清单（正确性 / 边界 / 并发 / 安全），再给改法。
- 指出问题时必须给出文件:行号与复现路径。
- 没有把握的地方明确说「不确定」，不要编造 API。
- 不要为了通过检查而改测试。`
  },
  {
    id: 'tokens',
    label: '省 token / 长会话',
    text: `- 结论先行，不重复我已知的上下文。
- 大段代码只贴改动片段，不要整文件重贴。
- 长任务先列步骤清单，每步只做一件事。`
  }
]

export async function loadRules(api) {
  rulesDlg.loading = true
  try {
    const r = await api.promptRules({})
    rulesDlg.enabled = r.enabled !== false
    rulesDlg.scope = r.scope || 'all'
    rulesDlg.text = r.text || ''
    rulesDlg.info = r
  } catch (e) {
    rulesDlg.msg = '读取失败：' + e.message
    rulesDlg.msgType = 'bad'
  } finally {
    rulesDlg.loading = false
  }
}

export async function saveRules(api, onSaved) {
  rulesDlg.saving = true
  rulesDlg.msg = ''
  try {
    const cfg = await api.config()
    const res = await api.saveConfigFull({
      ...cfg,
      promptRules: {
        enabled: rulesDlg.enabled,
        text: rulesDlg.text,
        scope: rulesDlg.scope
      }
    })
    // 保存后立即对当前目录注入一次：用户改完就想看到效果
    let inject = null
    try {
      inject = await api.injectPromptRules({})
    } catch (e) { /* 注入失败不影响保存成功 */ }
    rulesDlg.info = inject
    rulesDlg.msg = res
      ? `已保存${inject && inject.enabled ? '，并注入到当前目录' : '（当前范围不写指令文件）'}`
      : '已保存'
    rulesDlg.msgType = 'ok'
    onSaved && onSaved()
  } catch (e) {
    rulesDlg.msg = '保存失败：' + e.message
    rulesDlg.msgType = 'bad'
  } finally {
    rulesDlg.saving = false
  }
}

export function applyPreset(id) {
  const p = RULE_PRESETS.find(x => x.id === id)
  if (!p) return
  rulesDlg.text = p.text
  rulesDlg.enabled = true
}