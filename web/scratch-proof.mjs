import { JSDOM } from 'jsdom'
const d = new JSDOM('', {})
console.log('url=', d.window.location.href)
try { console.log('ls=', typeof d.window.localStorage) } catch (e) { console.log('ls err', e.message) }
console.log('node global localStorage', typeof globalThis.localStorage)
