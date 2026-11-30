// 目录选择器（FolderPicker）行为测试。
//
// 这一套刻意只测「用户能感知的行为」，不测内部实现：
//   · Esc 是否分层（输入框 → 子弹窗 → 主弹窗），因为旧版一次按键关掉两层
//   · 焦点是否留在弹窗内、关闭时是否归还，因为旧版会掉到 body
//   · 隐藏项开关是否「保留已选中的那一行」，因为这决定了右栏是否悬空
//
// 为什么不用 @vue/test-utils：本项目没装它，为一次测试新增一个依赖不值得。
// 用 Vue 自带的 createApp + 真实 DOM 事件反而更贴近用户操作：
// 测的是浏览器里真正发生的事，而不是 wrapper 的模拟层。
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, nextTick } from 'vue'

// 一棵固定的测试目录树，代替真实文件系统：
//   D:\ws
//     ├─ .git   （隐藏）
//     ├─ alpha
//     └─ beta   （里有 beta-1）
const TREE = {
  'D:\\ws': [
    { name: '.git', path: 'D:\\ws\\.git', hidden: true },
    { name: 'alpha', path: 'D:\\ws\\alpha', hidden: false },
    { name: 'beta', path: 'D:\\ws\\beta', hidden: false }
  ],
  'D:\\ws\\beta': [{ name: 'beta-1', path: 'D:\\ws\\beta\\beta-1', hidden: false }],
  'D:\\ws\\alpha': [],
  'D:\\ws\\.git': []
}

function listing(path) {
  const entries = TREE[path] || []
  // ancestors：根 → 本层，模拟后端 filepath.Dir 的产出
  const parts = path.split('\\').filter(Boolean)
  const ancestors = []
  let acc = ''
  for (const p of parts) {
    acc += p + '\\'
    ancestors.push({ name: p, path: acc.replace(/\\$/, '') })
  }
  return {
    path,
    home: 'C:\\Users\\tester',
    separator: '\\',
    ancestors,
    entries,
    truncated: false
  }
}

// mock 工厂会被提升到文件顶部，所以里面只能用内联的 vi.fn，
// 不能引用外部变量（否则拿到的是 undefined）。
vi.mock('../api', () => ({
  api: {
    roots: vi.fn(async () => ({ roots: [{ name: '主目录', path: 'C:\\Users\\tester' }] })),
    browse: vi.fn(async (p) => listing(p || 'D:\\ws')),
    mkdir: vi.fn(async (p) => ({ ok: true, path: p }))
  }
}))

const { api } = await import('../api')
const FolderPicker = (await import('./FolderPicker.vue')).default

beforeEach(() => {
  api.browse.mockImplementation(async (p) => listing(p || 'D:\\ws'))
  api.mkdir.mockClear()
})

// ---------- 最小挂载器 ----------
// 返回真实 DOM 元素、emits 记录与卸载函数；事件用元素上原生派发，不经过模拟层。
async function mountPicker(props = {}) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const picked = []
  const closed = []
  const app = createApp(FolderPicker, {
    start: 'D:\\ws',
    withName: true,
    ...props,
    // 组件的 emit 走 vnode props 上的 onXxx 监听器，这里直接收集
    onPick: (v) => picked.push(v),
    onClose: () => closed.push(true)
  })
  app.mount(host)
  await settle()
  return {
    host,
    picked,
    closed,
    el: () => host,
    unmount: () => { app.unmount(); host.remove() }
  }
}

const settle = async () => {
  for (let i = 0; i < 6; i++) { await nextTick(); await Promise.resolve() }
}

const q = (root, sel) => root.querySelector(sel)
const qa = (root, sel) => Array.from(root.querySelectorAll(sel))
const click = (el) => { el.dispatchEvent(new MouseEvent('click', { bubbles: true })) }
const dblclick = (el) => { el.dispatchEvent(new MouseEvent('dblclick', { bubbles: true })) }
const key = (el, k) => { el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true })) }
async function type(el, value) {
  el.value = value
  el.dispatchEvent(new Event('input', { bubbles: true }))
  await settle()
}

const rows = (root) => qa(root, '.fd-col:first-child .fd-item')
const rowNamed = (root, name) => rows(root).find(r => r.textContent.includes(name))
const rowNames = (root) => rows(root).map(r => q(root, '.fd-col:first-child') && r.querySelector('.fd-name').textContent)
const actionBtn = (root, label) => qa(root, '.fd-actions .btn').find(b => b.textContent.trim() === label)

describe('FolderPicker 焦点与 Esc 分层', () => {
  it('打开后焦点落在弹窗内，而不是 body', async () => {
    const w = await mountPicker()
    const dialog = q(w.el(), '[role="dialog"]')
    expect(dialog).toBeTruthy()
    // 落在 body 是旧版最典型的问题：键盘用户下一次 Tab 从页面顶端重来
    expect(document.activeElement).not.toBe(document.body)
    expect(dialog.contains(document.activeElement)).toBe(true)
    w.unmount()
  })

  it('关闭时把焦点还给打开它的按钮', async () => {
    const opener = document.createElement('button')
    opener.textContent = '＋'
    document.body.appendChild(opener)
    opener.focus()

    const w = await mountPicker()
    w.unmount()

    expect(document.activeElement).toBe(opener)
    opener.remove()
  })

  it('路径框里按 Esc 只撤销这次编辑，不关闭弹窗', async () => {
    const w = await mountPicker()
    const input = q(w.el(), '.fd-path')
    await type(input, 'D:\\not-here')
    key(input, 'Escape')
    await settle()

    expect(input.value).toBe('D:\\ws')
    expect(q(w.el(), '.fd')).toBeTruthy()
    // 关键断言：不能把 close 发给上层。
    // 旧版没加 .stop，Esc 冒到弹窗根节点直接触发关闭 —— 浏览器里弹窗就没了，
    // 而单元测试里组件不会自己卸载，所以只看 DOM 会「假通过」。e2e 抓到的就是这个。
    expect(w.closed).toEqual([])
    w.unmount()
  })

  it('新建文件夹弹窗的 Esc 只关子弹窗，主弹窗与选中路径都保留', async () => {
    const w = await mountPicker()
    click(q(w.el(), '.fd-tbtn[title="新建文件夹"]'))
    await settle()
    expect(q(w.el(), '.fd-sub')).toBeTruthy()

    key(q(w.el(), '.fd-sub'), 'Escape')
    await settle()

    expect(q(w.el(), '.fd-sub')).toBeFalsy()
    expect(q(w.el(), '.fd')).toBeTruthy()
    expect(q(w.el(), '.fd-sel-path').textContent.trim()).toBe('D:\\ws')
    // 同样必须证明「没有一路关到底」
    expect(w.closed).toEqual([])
    w.unmount()
  })
})

describe('FolderPicker 列表与选中语义', () => {
  it('单击行 = 选中并展开右栏，双击 = 进入该目录', async () => {
    const w = await mountPicker()
    click(rowNamed(w.el(), 'beta'))
    await settle()

    expect(q(w.el(), '.fd-sel-path').textContent.trim()).toBe('D:\\ws\\beta')
    // 右栏出现 beta 的子目录
    expect(qa(w.el(), '.fd-col-sub .fd-item').map(n => n.textContent)).toContain('beta-1')

    dblclick(rowNamed(w.el(), 'beta'))
    await settle()
    expect(q(w.el(), '.fd-crumbs').getAttribute('title')).toBe('D:\\ws\\beta')
    w.unmount()
  })

  it('隐藏项默认不显示，开关打开后出现', async () => {
    const w = await mountPicker()
    expect(rowNames(w.el())).not.toContain('.git')

    click(q(w.el(), '.fd-toggle'))
    await settle()
    expect(rowNames(w.el())).toContain('.git')
    w.unmount()
  })

  it('关掉隐藏项后，已选中的隐藏目录仍留在列表里（右栏不能悬空）', async () => {
    const w = await mountPicker()
    click(q(w.el(), '.fd-toggle'))
    await settle()

    click(rowNamed(w.el(), '.git'))
    await settle()
    expect(q(w.el(), '.fd-sel-path').textContent.trim()).toBe('D:\\ws\\.git')

    click(q(w.el(), '.fd-toggle'))
    await settle()

    // 选中行必须保留：否则右栏显示 .git 的内容，左栏却找不到锚定的那一行
    expect(rowNames(w.el())).toContain('.git')
    w.unmount()
  })

  it('每行可聚焦，但只有一行 tabindex=0（roving tabindex），方向键搬真实焦点', async () => {
    const w = await mountPicker()
    const before = rows(w.el())
    // 全部可 Tab 的话，键盘用户在长列表里要按几十次才能出去
    expect(before.filter(r => r.getAttribute('tabindex') === '0').length).toBe(1)

    key(before[0], 'ArrowDown')
    await settle()

    const after = rows(w.el())
    expect(after[1].getAttribute('tabindex')).toBe('0')
    expect(document.activeElement).toBe(after[1])
    w.unmount()
  })
})

describe('FolderPicker 提交与错误', () => {
  it('确定时回传选中路径与名称；未改名时名称默认取目录名', async () => {
    const w = await mountPicker()
    click(rowNamed(w.el(), 'alpha'))
    await settle()

    click(actionBtn(w.el(), '确定'))
    await settle()

    // 断言 emit 的实际载荷：界面文字对不代表回传的参数对
    expect(w.picked).toEqual([{ path: 'D:\\ws\\alpha', name: 'alpha' }])
    expect(q(w.el(), '.fd-ws-name').value).toBe('alpha')
    w.unmount()
  })

  it('手动改过名称后，切换目录不再覆盖用户输入', async () => {
    const w = await mountPicker()
    await type(q(w.el(), '.fd-ws-name'), '我的项目')
    click(rowNamed(w.el(), 'alpha'))
    await settle()

    expect(q(w.el(), '.fd-ws-name').value).toBe('我的项目')
    w.unmount()
  })

  it('读取失败时给出错误文案', async () => {
    api.browse.mockRejectedValueOnce(new Error('目录不存在：D:\\gone'))
    const w = await mountPicker()
    expect(q(w.el(), '.fd-err').textContent).toContain('目录不存在')
    w.unmount()
  })

  it('新建文件夹先挡掉带分隔符的名字（接口只接受单层名）', async () => {
    const w = await mountPicker()
    click(q(w.el(), '.fd-tbtn[title="新建文件夹"]'))
    await settle()
    await type(q(w.el(), '.fd-mkdir-input'), 'a\\b')
    click(qa(w.el(), '.fd-sub-actions .btn').find(b => b.textContent.trim() === '创建'))
    await settle()

    expect(q(w.el(), '.fd-sub .fd-err').textContent).toContain('分隔符')
    expect(api.mkdir).not.toHaveBeenCalled()
    w.unmount()
  })

  it('新建成功后会落到新目录并把它选中', async () => {
    const w = await mountPicker()
    click(q(w.el(), '.fd-tbtn[title="新建文件夹"]'))
    await settle()
    await type(q(w.el(), '.fd-mkdir-input'), 'newdir')
    // 建完后后端会把这个目录列进来
    TREE['D:\\ws\\newdir'] = []
    TREE['D:\\ws'] = [...TREE['D:\\ws'], { name: 'newdir', path: 'D:\\ws\\newdir', hidden: false }]

    click(qa(w.el(), '.fd-sub-actions .btn').find(b => b.textContent.trim() === '创建'))
    await settle()

    expect(api.mkdir).toHaveBeenCalledWith('D:\\ws\\newdir')
    expect(q(w.el(), '.fd-sel-path').textContent.trim()).toBe('D:\\ws\\newdir')
    w.unmount()

    // 还原，避免污染后面的用例
    delete TREE['D:\\ws\\newdir']
    TREE['D:\\ws'] = TREE['D:\\ws'].filter(e => e.name !== 'newdir')
  })
})