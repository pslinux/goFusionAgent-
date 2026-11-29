import { h } from 'vue'
import { renderMarkdown } from '../ui/markdown'

// MarkdownMessage 渲染模型输出的 Markdown（已转义，安全 v-html）。
//
// 注意：Vue 3 的 options API 里 render() 不接收 createElement 参数
// （那是 Vue 2 的写法）。这里显式 import { h }，否则运行时报
// 「TypeError: e is not a function」，整段回答渲染不出来。
export default {
  name: 'MarkdownMessage',
  props: {
    text: { type: String, default: '' }
  },
  computed: {
    html() {
      return renderMarkdown(this.text)
    }
  },
  render() {
    return h('div', { class: 'md', innerHTML: this.html })
  }
}