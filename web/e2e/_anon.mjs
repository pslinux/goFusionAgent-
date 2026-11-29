// 用 node:http 发真正匿名的请求（绕开 installAuthFetch 对全局 fetch 的补丁）
import http from 'node:http'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'

/** 完全不带 Cookie 的请求。 */
export function anonRequest(path, { method = 'GET', body = null, timeout = 10000 } = {}) {
  return new Promise((resolve) => {
    const u = new URL(BASE + path)
    const payload = body ? JSON.stringify(body) : null
    const req = http.request(
      {
        hostname: u.hostname,
        port: u.port,
        path: u.pathname + u.search,
        method,
        headers: payload
          ? { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(payload) }
          : {},
        timeout,
      },
      (res) => {
        let data = ''
        res.setEncoding('utf8')
        res.on('data', (c) => { data += c })
        res.on('end', () => {
          let json = null
          try { json = JSON.parse(data) } catch {}
          resolve({ status: res.statusCode, body: json, text: data, headers: res.headers })
        })
      }
    )
    req.on('timeout', () => { req.destroy(); resolve({ status: 0, body: null, text: 'timeout' }) })
    req.on('error', (e) => resolve({ status: 0, body: null, text: e.message }))
    if (payload) req.write(payload)
    req.end()
  })
}