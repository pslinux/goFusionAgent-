import { describe, expect, it } from 'vitest'
import { renderMarkdown, plain } from './markdown'

describe('renderMarkdown', () => {
  it('转义 HTML，禁止脚本注入', () => {
    const html = renderMarkdown('<script>alert(1)</script>')
    expect(html).not.toContain('<script>')
    expect(html).toContain('&lt;script&gt;')
  })

  it('围栏代码块原样保留并转义', () => {
    const html = renderMarkdown('```go\nif a < b { x() }\n```')
    expect(html).toContain('<pre class="md-code" data-lang="go">')
    expect(html).toContain('if a &lt; b { x() }')
  })

  it('行内代码里的标记不被二次渲染', () => {
    const html = renderMarkdown('用 `**不是粗体**` 表示')
    expect(html).toContain('<code>**不是粗体**</code>')
    expect(html).not.toContain('<strong>')
  })

  it('标题、列表、引用、分隔线', () => {
    const html = renderMarkdown('# 标题\n\n- a\n- b\n\n> 引用\n\n---')
    expect(html).toContain('<h2>标题</h2>')
    expect(html).toContain('<ul>')
    expect(html).toContain('<li>a</li>')
    expect(html).toContain('<blockquote>引用</blockquote>')
    expect(html).toContain('<hr>')
  })

  it('只放行 http(s) 链接', () => {
    const good = renderMarkdown('[x](https://a.com)')
    expect(good).toContain('href="https://a.com"')
    expect(good).toContain('rel="noreferrer noopener"')
    const bad = renderMarkdown('[x](javascript:alert(1))')
    expect(bad).not.toContain('href="javascript')
  })

  it('表格渲染', () => {
    const html = renderMarkdown('| a | b |\n| --- | --- |\n| 1 | 2 |')
    expect(html).toContain('<table class="md-table">')
    expect(html).toContain('<th>a</th>')
    expect(html).toContain('<td>1</td>')
  })

  it('空输入返回空串；未闭合围栏不崩溃', () => {
    expect(renderMarkdown('')).toBe('')
    expect(() => renderMarkdown('```js\nx')).not.toThrow()
  })
})

describe('plain', () => {
  it('压成一行并去掉标记', () => {
    const s = plain('## 标题\n\n- **要点**\n\n```js\ncode\n```')
    expect(s).not.toContain('\n')
    expect(s).not.toContain('**')
    expect(s).toContain('标题')
    expect(s).toContain('（代码）')
  })
})