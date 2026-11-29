// 带登录态的 fetch（与后端 cookie 会话配合）。
//
// 为什么要单独一个文件而不是在 api/index.js 里：内置 Agent 的流式请求
// 需要传递 AbortSignal 与保持原始 Response（不能 json() 掉），
// 复用 api/index.js 的 request() 会把流读干。

export async function authFetch(path, init = {}) {
  const res = await fetch(path, {
    credentials: 'same-origin',
    ...init
  })
  return res
}

export default authFetch