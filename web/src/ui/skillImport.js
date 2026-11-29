import { reactive } from 'vue'

// 「导入技能」弹窗的共享状态。
//
// 为什么放共享 store：入口有两处（Agent 对话页底部「技能」折叠条、
// Agent 管理页），两处都要能打开同一个弹窗，且导入完成后
// 对话页的技能列表要刷新——共享状态比事件总线更好追踪。
export const skillImportDlg = reactive({
  open: false,
  loading: false,
  busy: false,
  sources: [],
  customDir: '',
  result: null,
  msg: '',
  msgType: 'ok',
  // 导入成功后由对话页订阅这个自增号来刷新技能列表
  version: 0
})

export function openSkillImport() {
  skillImportDlg.open = true
}

export function bumpSkillVersion() {
  skillImportDlg.version++
}