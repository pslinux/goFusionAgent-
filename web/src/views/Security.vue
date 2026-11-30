<template>
  <div class="sec">
    <div class="head">
      <div>
        <h2>安全设置</h2>
        <p class="desc">
          管理登录方式、动态码（兼容 Google Authenticator / 阿里云验证器）、密码与登录设备。
        </p>
      </div>
      <div class="actions">
        <button class="btn ghost sm" :disabled="loading" @click="reload">{{ loading ? '加载中…' : '刷新' }}</button>
      </div>
    </div>

    <div class="tabs">
      <button :class="['tab', sub === 'auth' && 'on']" @click="go('auth')">登录与验证</button>
      <button :class="['tab', sub === 'perm' && 'on']" @click="go('perm')">Agent 权限</button>
      <button :class="['tab', sub === 'totp' && 'on']" @click="go('totp')">
        动态码 <span v-if="me.totpBound" class="dot-ok">已绑定</span>
      </button>
      <button :class="['tab', sub === 'password' && 'on']" @click="go('password')">修改密码</button>
      <button :class="['tab', sub === 'devices' && 'on']" @click="go('devices')">登录设备</button>
      <button :class="['tab', sub === 'users' && 'on']" @click="go('users')">账号管理</button>
    </div>

    <!-- ========== Agent 权限 ========== -->
    <PermissionCard v-if="sub === 'perm'" />

    <!-- ========== 登录与验证 ========== -->
    <div v-if="sub === 'auth'" class="pane">
      <div class="card">
        <div class="card-title">认证开关</div>
        <div class="switch-row">
          <div class="sw-info">
            <b>启用登录校验</b>
            <span class="dim">关闭时任何人都能直接打开面板（仅建议本机单用户）</span>
          </div>
          <label class="switch">
            <input type="checkbox" v-model="cfg.enabled" @change="saveSettings" />
            <span class="slider"></span>
          </label>
        </div>
        <div class="switch-row" :class="{ disabled: !cfg.enabled }">
          <div class="sw-info">
            <b>本机回环免登录</b>
            <span class="dim">来自 127.0.0.1 的请求无需登录（推荐开启，避免本机操作被打断）</span>
          </div>
          <label class="switch">
            <input type="checkbox" v-model="cfg.localBypass" :disabled="!cfg.enabled" @change="saveSettings" />
            <span class="slider"></span>
          </label>
        </div>
        <div class="switch-row" :class="{ disabled: !cfg.enabled }">
          <div class="sw-info">
            <b>强制绑定动态码</b>
            <span class="dim">开启后，未绑定动态码的账号无法登录（更安全，但需先完成绑定）</span>
          </div>
          <label class="switch">
            <input type="checkbox" v-model="cfg.totpRequired" :disabled="!cfg.enabled" @change="saveSettings" />
            <span class="slider"></span>
          </label>
        </div>
        <div class="field-row">
          <span class="label">会话有效期</span>
          <input v-model.number="cfg.sessionHours" type="number" min="1" max="720" class="num" @change="saveSettings" />
          <span class="dim">小时</span>
        </div>
        <div class="field-row">
          <span class="label">验证器显示名</span>
          <input v-model.trim="cfg.issuer" class="txt" placeholder="goFusionAgent" @change="saveSettings" />
          <span class="dim">手机验证器里显示的名称</span>
        </div>
        <p v-if="cfgMsg" class="msg" :class="cfgOk ? 'ok' : 'bad'">{{ cfgMsg }}</p>
      </div>

      <div class="card tip-card">
        <div class="card-title"><Icon name="warning" :size="13" /> 开启登录前请确认</div>
        <ol>
          <li>你已经知道管理员密码（首次启动时打印在控制台，也可在「账号管理」重置）。</li>
          <li>若开「强制绑定动态码」，请先在本页「动态码」完成绑定，否则会把自己锁在门外。</li>
          <li>远程访问时建议关闭「本机回环免登录」，否则同机浏览器仍可无密码进入。</li>
        </ol>
      </div>
    </div>

    <!-- ========== 动态码 ========== -->
    <div v-else-if="sub === 'totp'" class="pane">
      <!-- 已绑定 -->
      <div v-if="me.totpBound && !wizard.step" class="card">
        <div class="card-title"><Icon name="check" :size="13" /> 动态码已绑定</div>
        <p class="ok-line">当前账号受两步验证保护。登录时需要输入验证器上的 6 位动态码。</p>
        <div class="kv">
          <span>绑定时间</span><b>{{ me.totpBoundAt || '—' }}</b>
        </div>
        <div class="kv">
          <span>剩余恢复码</span>
          <b :class="{ warn: (me.recoveryLeft || 0) <= 3 }">{{ me.recoveryLeft ?? '—' }} 个</b>
        </div>
        <div class="btn-row">
          <button class="btn ghost" @click="regenRecovery">重新生成恢复码</button>
          <button class="btn danger" @click="disableOpen = true">解绑动态码</button>
        </div>
      </div>

      <!-- 未绑定：绑定向导 -->
      <div v-else class="card">
        <div class="card-title">绑定动态码</div>

        <div class="steps">
          <span :class="['step-pill', wizard.step >= 1 && 'done']">1 扫描二维码</span>
          <span class="step-line"></span>
          <span :class="['step-pill', wizard.step >= 2 && 'done']">2 输入验证码</span>
          <span class="step-line"></span>
          <span :class="['step-pill', wizard.step >= 3 && 'done']">3 保存恢复码</span>
        </div>

        <!-- 兜底：step 为 0 或异常值时必须给出可操作内容，不能留空白。
             真实问题：初次进入「动态码」页签时，go() 会调 startWizard()，
             但如果该请求失败（网络/接口异常），wizard.step 会停在 0，
             而下面只有 step===1/2/3 三个分支 → 整个卡片只剩标题与步骤条，正文全空。 -->
        <div v-if="wizard.step === 0 || wizard.step > 3" class="wiz">
          <div class="dim" style="margin-bottom:10px">
            {{ wizard.loading ? '正在生成密钥…' : '尚未开始绑定。点击下方按钮生成二维码。' }}
          </div>
          <p v-if="wizard.err" class="msg bad">{{ wizard.err }}</p>
          <div class="btn-row">
            <button class="btn" :disabled="wizard.loading" @click="startWizard">
              {{ wizard.loading ? '生成中…' : (wizard.err ? '重新生成密钥' : '开始绑定') }}
            </button>
          </div>
        </div>

        <!-- 步骤 1 -->
        <div v-else-if="wizard.step === 1" class="wiz">
          <div v-if="wizard.loading" class="dim">正在生成密钥…</div>
          <template v-else>
            <div class="qr-wrap">
              <canvas ref="qrCanvas" class="qr"></canvas>
              <div class="qr-side">
                <p class="dim">用手机打开 <b>Google Authenticator</b> / <b>阿里云验证器</b>，扫描左侧二维码。</p>
                <p class="dim">扫不了？手动输入密钥：</p>
                <div class="secret-box">
                  <code>{{ fmtSecret(wizard.secret) }}</code>
                  <button class="btn ghost sm" @click="copySecret">复制</button>
                </div>
                <p class="dim small">
                  标准 TOTP：{{ wizard.digits }} 位 / {{ wizard.period }} 秒 / {{ wizard.algorithm }}
                </p>
                <a v-if="wizard.otpauthUrl" :href="wizard.otpauthUrl" class="link-sm">在验证器中打开 otpauth 链接</a>
              </div>
            </div>
            <div class="btn-row right">
              <button class="btn" @click="wizard.step = 2">下一步：输入验证码</button>
            </div>
          </template>
        </div>

        <!-- 步骤 2 -->
        <div v-else-if="wizard.step === 2" class="wiz">
          <p class="dim">输入验证器上显示的 6 位数字：</p>
          <div class="code-row">
            <input v-model.trim="wizard.code" class="code-input" inputmode="numeric" maxlength="6"
                   placeholder="000000" @keyup.enter="verifyTotp" />
            <span v-if="countdown > 0" class="countdown">剩 {{ countdown }}s</span>
          </div>
          <p v-if="wizard.err" class="msg bad">{{ wizard.err }}</p>
          <div class="btn-row">
            <button class="btn ghost" @click="wizard.step = 1">上一步</button>
            <button class="btn" :disabled="wizard.code.length !== 6 || wizard.busy" @click="verifyTotp">
              {{ wizard.busy ? '校验中…' : '完成绑定' }}
            </button>
          </div>
        </div>

        <!-- 步骤 3：恢复码 -->
        <div v-else-if="wizard.step === 3" class="wiz">
          <p class="ok-line">绑定成功。以下 10 个恢复码是验证器丢失时唯一的登录方式，请立即保存。</p>
          <div class="codes">
            <code v-for="c in wizard.recoveryCodes" :key="c">{{ c }}</code>
          </div>
          <div class="btn-row">
            <button class="btn ghost" @click="copyCodes">复制全部</button>
            <button class="btn ghost" @click="downloadCodes">下载为 txt</button>
            <button class="btn" @click="finishWizard">我已保存</button>
          </div>
        </div>
      </div>

      <!-- 解绑确认 -->
      <div v-if="disableOpen" class="mask" @click.self="disableOpen = false">
        <div class="dlg">
          <div class="dlg-head">
            <span>解绑动态码</span>
            <button class="dlg-x" @click="disableOpen = false">×</button>
          </div>
          <div class="dlg-body">
            <p class="warn-line">解绑后账号只受密码保护。请输入当前密码确认。</p>
            <input v-model="disablePwd" type="password" class="txt full" placeholder="当前密码" />
            <p v-if="disableMsg" class="msg bad">{{ disableMsg }}</p>
          </div>
          <div class="dlg-foot">
            <button class="btn ghost" @click="disableOpen = false">取消</button>
            <button class="btn danger" :disabled="!disablePwd" @click="doDisable">确认解绑</button>
          </div>
        </div>
      </div>
    </div>

    <!-- ========== 修改密码 ========== -->
    <div v-else-if="sub === 'password'" class="pane">
      <div class="card">
        <div class="card-title">修改登录密码</div>
        <div class="field-row">
          <span class="label">原密码</span>
          <input v-model="pwd.old" type="password" class="txt" placeholder="当前密码" />
        </div>
        <div class="field-row">
          <span class="label">新密码</span>
          <input v-model="pwd.next" type="password" class="txt" placeholder="至少 8 位" />
        </div>
        <div class="field-row">
          <span class="label">确认新密码</span>
          <input v-model="pwd.confirm" type="password" class="txt" placeholder="再次输入" />
        </div>
        <div class="strength">
          <div class="bars">
            <span v-for="i in 4" :key="i" :class="['bar', strength >= i && 'on']"></span>
          </div>
          <span class="dim">{{ strengthText }}</span>
          <button class="btn ghost sm" @click="genPassword">随机生成</button>
        </div>
        <p v-if="pwdMsg" class="msg" :class="pwdOk ? 'ok' : 'bad'">{{ pwdMsg }}</p>
        <div class="btn-row">
          <button class="btn" :disabled="pwdBusy" @click="savePassword">{{ pwdBusy ? '保存中…' : '保存新密码' }}</button>
        </div>
      </div>
    </div>

    <!-- ========== 登录设备 ========== -->
    <div v-else-if="sub === 'devices'" class="pane">
      <div class="card">
        <div class="card-title">我的登录会话</div>
        <div class="table-wrap">
          <table>
            <thead>
              <tr><th>登录时间</th><th>到期</th><th>来源 IP</th><th>设备</th><th>状态</th><th></th></tr>
            </thead>
            <tbody>
              <tr v-for="s in sessions" :key="s.id">
                <td class="mono dim">{{ s.createdAt?.replace('T', ' ').slice(0, 19) }}</td>
                <td class="mono dim">{{ s.expiresAt?.replace('T', ' ').slice(0, 19) }}</td>
                <td class="mono">{{ s.ip || '-' }}</td>
                <td class="ua" :title="s.userAgent">{{ shortUA(s.userAgent) }}</td>
                <td>
                  <span v-if="s.current" class="tag cur">当前</span>
                  <span v-else-if="s.active" class="tag on">有效</span>
                  <span v-else class="tag off">已失效</span>
                </td>
                <td>
                  <button v-if="s.active && !s.current" class="btn ghost sm" @click="revokeOne(s.id)">下线</button>
                </td>
              </tr>
              <tr v-if="!sessions.length">
                <td colspan="6" class="empty">暂无会话记录</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="btn-row">
          <button class="btn danger" @click="revokeAll">下线其它所有设备</button>
        </div>
      </div>
    </div>

    <!-- ========== 账号管理 ========== -->
    <div v-else class="pane">
      <div class="card">
        <div class="card-title">
          账号列表
          <button class="btn sm" style="margin-left:auto" @click="openCreate">＋ 新建账号</button>
        </div>
        <div class="table-wrap">
          <table>
            <thead>
              <tr><th>用户名</th><th>动态码</th><th>恢复码</th><th>最近登录</th><th>状态</th><th>操作</th></tr>
            </thead>
            <tbody>
              <tr v-for="u in users" :key="u.id">
                <td>
                  <b>{{ u.username }}</b>
                  <span v-if="u.displayName" class="dim"> · {{ u.displayName }}</span>
                  <span v-if="u.mustChangePassword" class="tag warn">待改密</span>
                </td>
                <td>
                  <span v-if="u.totpBound" class="tag on">已绑定</span>
                  <span v-else class="tag off">未绑定</span>
                </td>
                <td class="dim">{{ u.recoveryLeft }} 个</td>
                <td class="mono dim">{{ u.lastLoginAt?.replace('T', ' ').slice(0, 19) || '-' }}</td>
                <td>
                  <span v-if="u.disabled" class="tag off">已停用</span>
                  <span v-else class="tag on">正常</span>
                </td>
                <td class="ops">
                  <button class="btn ghost sm" @click="resetPwd(u)">重置密码</button>
                  <button class="btn ghost sm" @click="toggleDisabled(u)">{{ u.disabled ? '启用' : '停用' }}</button>
                  <button class="btn danger sm" @click="removeUser(u)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- 新建账号 -->
      <div v-if="createOpen" class="mask" @click.self="createOpen = false">
        <div class="dlg">
          <div class="dlg-head">
            <span>新建账号</span>
            <button class="dlg-x" @click="createOpen = false">×</button>
          </div>
          <div class="dlg-body">
            <div class="field-row"><span class="label">用户名</span>
              <input v-model.trim="create.username" class="txt" placeholder="字母数字，3-32 位" /></div>
            <div class="field-row"><span class="label">显示名</span>
              <input v-model.trim="create.displayName" class="txt" placeholder="可选" /></div>
            <div class="field-row"><span class="label">初始密码</span>
              <input v-model="create.password" class="txt" placeholder="留空自动生成" /></div>
            <label class="chk">
              <input type="checkbox" v-model="create.mustChangePassword" />
              首次登录强制修改密码（推荐）
            </label>
            <p v-if="create.msg" class="msg" :class="create.ok ? 'ok' : 'bad'">{{ create.msg }}</p>
          </div>
          <div class="dlg-foot">
            <button class="btn ghost" @click="createOpen = false">取消</button>
            <button class="btn" :disabled="!create.username || create.busy" @click="doCreate">
              {{ create.busy ? '创建中…' : '创建' }}
            </button>
          </div>
        </div>
      </div>

      <!-- 密码展示（只显示一次） -->
      <div v-if="pwdReveal.open" class="mask" @click.self="pwdReveal.open = false">
        <div class="dlg">
          <div class="dlg-head">
            <span>密码（只显示这一次）</span>
            <button class="dlg-x" @click="pwdReveal.open = false">×</button>
          </div>
          <div class="dlg-body">
            <p class="warn-line">请立即复制并交给用户。关闭后无法再次查看。</p>
            <div class="secret-box">
              <code>{{ pwdReveal.password }}</code>
              <button class="btn ghost sm" @click="copyText(pwdReveal.password)">复制</button>
            </div>
            <p class="dim small">账号：{{ pwdReveal.username }}</p>
          </div>
          <div class="dlg-foot">
            <button class="btn" @click="pwdReveal.open = false">我已保存</button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import QRCode from 'qrcode'
import { api } from '../api'
import { toast, confirmBox } from '../ui/feedback'
import PermissionCard from '../components/PermissionCard.vue'
import Icon from '../components/Icon.vue'

const loading = ref(false)
const sub = ref('auth')

const me = ref({})
const cfg = reactive({ enabled: false, localBypass: true, totpRequired: false, sessionHours: 72, issuer: 'goFusionAgent' })
const cfgMsg = ref('')
const cfgOk = ref(false)

// 绑定向导
const wizard = reactive({
  step: 0, loading: false, secret: '', otpauthUrl: '', digits: 6, period: 30, algorithm: 'SHA1',
  code: '', busy: false, err: '', recoveryCodes: []
})
const qrCanvas = ref(null)
const countdown = ref(0)
let cdTimer = null

// 解绑
const disableOpen = ref(false)
const disablePwd = ref('')
const disableMsg = ref('')

// 改密
const pwd = reactive({ old: '', next: '', confirm: '' })
const pwdMsg = ref('')
const pwdOk = ref(false)
const pwdBusy = ref(false)

// 会话
const sessions = ref([])

// 用户
const users = ref([])
const createOpen = ref(false)
const create = reactive({ username: '', displayName: '', password: '', mustChangePassword: true, busy: false, msg: '', ok: false })
const pwdReveal = reactive({ open: false, username: '', password: '' })

const strength = computed(() => {
  const p = pwd.next || ''
  let s = 0
  if (p.length >= 8) s++
  if (p.length >= 12) s++
  if (/[A-Z]/.test(p) && /[a-z]/.test(p)) s++
  if (/[0-9]/.test(p) && /[^A-Za-z0-9]/.test(p)) s++
  return s
})
const strengthText = computed(() => ['太弱', '较弱', '一般', '较强', '很强'][strength.value] || '太弱')

function go(name) {
  sub.value = name
  reload()
}

async function reload() {
  loading.value = true
  try {
    const m = await api.me()
    me.value = m
    if (sub.value === 'auth') {
      const s = await api.authSettings()
      cfg.enabled = !!s.enabled
      cfg.localBypass = !!s.localBypass
      cfg.totpRequired = !!s.totpRequired
      cfg.sessionHours = s.sessionHours || 72
      cfg.issuer = s.issuer || 'goFusionAgent'
    } else if (sub.value === 'devices') {
      const r = await api.mySessions()
      sessions.value = r.items || []
    } else if (sub.value === 'users') {
      const r = await api.users()
      users.value = r.items || []
    } else if (sub.value === 'totp') {
      // 已绑定才显示状态卡片
      if (!me.value.totpBound && wizard.step === 0) await startWizard()
    }
  } catch (e) {
    toast('加载失败：' + e.message, 'error')
  } finally {
    loading.value = false
  }
}

// ---------- 认证开关 ----------

async function saveSettings() {
  cfgMsg.value = ''
  try {
    await api.authSettings({
      enabled: cfg.enabled,
      localBypass: cfg.localBypass,
      totpRequired: cfg.totpRequired,
      sessionHours: cfg.sessionHours,
      issuer: cfg.issuer
    })
    cfgOk.value = true
    cfgMsg.value = '已保存。若刚开启登录，请确认你记得密码；远程访问建议关闭「本机回环免登录」。'
    toast('认证设置已保存')
  } catch (e) {
    cfgOk.value = false
    cfgMsg.value = '保存失败：' + e.message
  }
}

// ---------- 动态码 ----------

async function startWizard() {
  wizard.loading = true
  wizard.err = ''
  wizard.code = ''
  wizard.recoveryCodes = []
  try {
    const r = await api.totpSetup()
    wizard.secret = r.secret
    wizard.otpauthUrl = r.otpauthUrl
    wizard.digits = r.digits || 6
    wizard.period = r.period || 30
    wizard.algorithm = r.algorithm || 'SHA1'
    wizard.recoveryCodes = r.recoveryCodes || []
    wizard.step = 1
    // 死锁修复（真实缺陷）：
    //   模板里 canvas 在 `<template v-else>`（v-if="wizard.loading" 的 else 分支），
    //   而 loading 只在 finally 里置 false —— 于是「等 canvas 出现」和「等 loading 结束」
    //   互相等待：canvas 永远不渲染，循环必然超时，用户看到一块白板。
    //   正确顺序：先结束 loading，让 step=1 的完整内容（含 canvas）真正挂载，再绘制。
    wizard.loading = false
    await nextTick()
    for (let i = 0; i < 40 && !qrCanvas.value; i++) {
      await nextTick()
      if (!qrCanvas.value) await new Promise(r => setTimeout(r, 25))
    }
    if (qrCanvas.value && r.otpauthUrl) {
      // 为什么不用 QRCode.toCanvas：
      //   实测 `import QRCode from 'qrcode'` 在 Vite 生产包里 toCanvas 会**静默不画**
      //   （canvas 保持默认 300x150、像素全透明，且不抛错），
      //   而同一个 canvas 手动 fillRect 是能画的 —— 说明问题在库的 canvas 重载路径。
      //   改用「先算 modules，再自己按模块画方块」：不依赖库对 canvas 的处理，
      //   逻辑可测、失败会明确报错，而不是留一块白板。
      try {
        const qr = QRCode.create(r.otpauthUrl, { errorCorrectionLevel: 'M' })
        const modules = qr.modules
        const count = modules.size
        const data = modules.data
        const margin = 4                       // 静区（扫描器需要）
        const total = count + margin * 2
        const canvas = qrCanvas.value
        // 目标显示 190px，按整数缩放避免模糊
        const scale = Math.max(1, Math.floor(190 / total))
        canvas.width = total * scale
        canvas.height = total * scale
        canvas.style.width = '190px'
        canvas.style.height = '190px'
        const g = canvas.getContext('2d')
        // 白底
        g.fillStyle = '#ffffff'
        g.fillRect(0, 0, canvas.width, canvas.height)
        // 黑块
        g.fillStyle = '#000000'
        for (let y = 0; y < count; y++) {
          for (let x = 0; x < count; x++) {
            if (data[y * count + x]) {
              g.fillRect((x + margin) * scale, (y + margin) * scale, scale, scale)
            }
          }
        }
        // 自检：必须真的画上像素，否则给出可见提示
        const d = g.getImageData(0, 0, canvas.width, canvas.height).data
        let dark = 0
        for (let k = 0; k < d.length; k += 4) {
          if (d[k] < 128 && d[k + 3] > 0) dark++
        }
        if (dark < 100) {
          wizard.err = '二维码绘制异常（黑块过少），请改用下方手动密钥'
          console.warn('二维码自检失败：dark=' + dark + ' size=' + canvas.width)
        }
      } catch (e) {
        wizard.err = '二维码绘制失败：' + e.message + '。请使用下方手动密钥。'
        console.warn('二维码绘制异常：', e)
      }
    } else if (!qrCanvas.value) {
      wizard.err = '二维码未渲染（canvas 未挂载），请改用下方手动密钥'
    }
  } catch (e) {
    wizard.err = '生成密钥失败：' + e.message
    toast('生成动态码密钥失败：' + e.message, 'error')
  } finally {
    wizard.loading = false
  }
}

function fmtSecret(s) {
  if (!s) return ''
  return s.replace(/(.{4})/g, '$1 ').trim()
}

async function copySecret() {
  await copyText(wizard.secret)
}

async function copyText(t) {
  try {
    await navigator.clipboard.writeText(t)
    toast('已复制')
  } catch (e) {
    toast('复制失败：浏览器拒绝剪贴板访问', 'error')
  }
}

function tickCountdown() {
  countdown.value = 30 - (Math.floor(Date.now() / 1000) % 30)
}

watch(() => wizard.step, (v) => {
  clearInterval(cdTimer)
  if (v === 2) {
    tickCountdown()
    cdTimer = setInterval(tickCountdown, 1000)
  }
})
onBeforeUnmount(() => clearInterval(cdTimer))

async function verifyTotp() {
  if (wizard.code.length !== 6) return
  wizard.busy = true
  wizard.err = ''
  try {
    await api.totpVerify(wizard.code)
    wizard.step = 3
    await reload()
    toast('动态码绑定成功')
  } catch (e) {
    wizard.err = e.message
    wizard.code = ''
  } finally {
    wizard.busy = false
  }
}

function copyCodes() {
  copyText(wizard.recoveryCodes.join('\n'))
}

function downloadCodes() {
  const text = [
    'goFusionAgent 动态码恢复码',
    '生成时间: ' + new Date().toLocaleString(),
    '账号: ' + (me.value.username || ''),
    '',
    '每个恢复码只能使用一次，请离线保存。',
    '-'.repeat(40),
    ...wizard.recoveryCodes
  ].join('\n')
  const blob = new Blob([text], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = 'fusionagent-recovery-codes.txt'
  a.click()
  URL.revokeObjectURL(url)
  toast('已下载恢复码')
}

function finishWizard() {
  wizard.step = 0
  reload()
}

async function regenRecovery() {
  disableOpen.value = true
  disablePwd.value = ''
  disableMsg.value = ''
  // 复用解绑弹窗的密码输入，但动作不同
  regenMode.value = true
}
const regenMode = ref(false)

async function doDisable() {
  if (regenMode.value) {
    try {
      const r = await api.regenerateRecovery(disablePwd.value)
      wizard.recoveryCodes = r.recoveryCodes || []
      wizard.step = 3
      disableOpen.value = false
      regenMode.value = false
      toast('已生成新的恢复码，请保存')
    } catch (e) {
      disableMsg.value = e.message
    }
    return
  }
  try {
    await api.totpDisable(disablePwd.value)
    disableOpen.value = false
    disablePwd.value = ''
    wizard.step = 0
    await reload()
    toast('已解绑动态码')
  } catch (e) {
    disableMsg.value = e.message
  }
}

// ---------- 改密 ----------

async function savePassword() {
  pwdMsg.value = ''
  if (!pwd.old) { pwdMsg.value = '请输入原密码'; pwdOk.value = false; return }
  if ((pwd.next || '').length < 8) { pwdMsg.value = '新密码至少 8 位'; pwdOk.value = false; return }
  if (pwd.next !== pwd.confirm) { pwdMsg.value = '两次输入的新密码不一致'; pwdOk.value = false; return }
  pwdBusy.value = true
  try {
    await api.changePassword(pwd.old, pwd.next)
    pwdOk.value = true
    pwdMsg.value = '密码已更新'
    pwd.old = pwd.next = pwd.confirm = ''
    toast('密码已修改')
    reload()
  } catch (e) {
    pwdOk.value = false
    pwdMsg.value = e.message
  } finally {
    pwdBusy.value = false
  }
}

function genPassword() {
  const chars = 'abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789!@#$%^&*'
  let out = ''
  const buf = new Uint32Array(18)
  crypto.getRandomValues(buf)
  for (let i = 0; i < 18; i++) out += chars[buf[i] % chars.length]
  pwd.next = out
  pwd.confirm = out
  toast('已生成随机密码，记得保存')
}

// ---------- 会话 ----------

function shortUA(ua) {
  if (!ua) return '-'
  if (/Edg\//.test(ua)) return 'Edge'
  if (/Chrome\//.test(ua)) return 'Chrome'
  if (/Firefox\//.test(ua)) return 'Firefox'
  if (/Safari\//.test(ua)) return 'Safari'
  return ua.slice(0, 24) + (ua.length > 24 ? '…' : '')
}

async function revokeOne(id) {
  try {
    await api.revokeSessions({ id })
    toast('已下线该设备')
    reload()
  } catch (e) {
    toast('下线失败：' + e.message, 'error')
  }
}

async function revokeAll() {
  const ok = await confirmBox({
    title: '下线其它设备',
    message: '将立即让除当前浏览器外的所有登录态失效。确定继续？',
    confirmText: '全部下线',
    danger: true
  })
  if (!ok) return
  try {
    const r = await api.revokeSessions({ all: true })
    toast(`已下线 ${r.revoked} 个会话`)
    reload()
  } catch (e) {
    toast('操作失败：' + e.message, 'error')
  }
}

// ---------- 用户管理 ----------

function openCreate() {
  Object.assign(create, { username: '', displayName: '', password: '', mustChangePassword: true, busy: false, msg: '', ok: false })
  createOpen.value = true
}

async function doCreate() {
  create.busy = true
  create.msg = ''
  try {
    const r = await api.createUser({
      username: create.username,
      displayName: create.displayName,
      password: create.password,
      mustChangePassword: create.mustChangePassword
    })
    createOpen.value = false
    pwdReveal.open = true
    pwdReveal.username = r.username
    pwdReveal.password = r.password
    toast('账号已创建')
    reload()
  } catch (e) {
    create.ok = false
    create.msg = e.message
  } finally {
    create.busy = false
  }
}

async function resetPwd(u) {
  const ok = await confirmBox({
    title: '重置密码：' + u.username,
    message: '将生成新的随机密码，该账号所有已登录设备会被强制下线，并要求下次登录后修改密码。',
    confirmText: '重置',
    danger: true
  })
  if (!ok) return
  try {
    const r = await api.resetUserPassword(u.id)
    pwdReveal.open = true
    pwdReveal.username = r.username
    pwdReveal.password = r.password
    reload()
  } catch (e) {
    toast('重置失败：' + e.message, 'error')
  }
}

async function toggleDisabled(u) {
  try {
    await api.toggleUserDisabled(u.id, !u.disabled)
    toast(u.disabled ? '已启用' : '已停用')
    reload()
  } catch (e) {
    toast('操作失败：' + e.message, 'error')
  }
}

async function removeUser(u) {
  const ok = await confirmBox({
    title: '删除账号：' + u.username,
    message: '该账号的登录态与恢复码会一并删除，操作不可撤销。',
    confirmText: '删除',
    danger: true
  })
  if (!ok) return
  try {
    await api.deleteUser(u.id)
    toast('已删除')
    reload()
  } catch (e) {
    toast('删除失败：' + e.message, 'error')
  }
}

onMounted(reload)
</script>

<style scoped>
.sec { flex: 1; padding: 18px 22px 40px; overflow: auto; }
.head { display: flex; align-items: flex-start; gap: 16px; margin-bottom: 14px; }
.head h2 { font-size: 17px; margin-bottom: 4px; }
.desc { color: var(--text-dim); font-size: 12.5px; line-height: 1.7; margin: 0; }
.head .actions { margin-left: auto; }

.tabs { display: flex; gap: 4px; margin-bottom: 14px; flex-wrap: wrap; }
.tab {
  background: transparent; border: 1px solid transparent; color: var(--text-dim);
  padding: 6px 13px; border-radius: 7px; font-size: 12.5px; display: flex; align-items: center; gap: 6px;
}
.tab:hover { color: var(--text); background: rgba(255,255,255,.05); }
.tab.on { color: var(--accent); background: rgba(79,140,255,.12); border-color: rgba(79,140,255,.3); }
.dot-ok { font-size: 9.5px; color: #56d364; border: 1px solid rgba(63,185,80,.45); border-radius: 8px; padding: 0 5px; }

.pane { display: flex; flex-direction: column; gap: 14px; max-width: 860px; }
.card { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 10px; padding: 16px 18px; }
.card-title { font-weight: 600; font-size: 13.5px; margin-bottom: 12px; display: flex; align-items: center; gap: 8px; }
.tip-card { border-color: rgba(210,153,34,.35); background: rgba(210,153,34,.06); }
.tip-card ol { margin: 0 0 0 18px; font-size: 12px; color: var(--text-dim); line-height: 1.9; }

.switch-row { display: flex; align-items: center; gap: 14px; padding: 10px 0; border-bottom: 1px solid rgba(255,255,255,.05); }
.switch-row:last-of-type { border-bottom: none; }
.switch-row.disabled { opacity: .5; }
.sw-info { display: flex; flex-direction: column; gap: 3px; flex: 1; }
.sw-info b { font-size: 12.5px; }
.sw-info .dim { font-size: 11.5px; }
.switch { position: relative; width: 40px; height: 22px; flex-shrink: 0; }
.switch input { opacity: 0; width: 0; height: 0; }
.slider { position: absolute; inset: 0; background: #2a3140; border-radius: 22px; cursor: pointer; transition: .2s; }
.slider::before {
  content: ''; position: absolute; width: 16px; height: 16px; left: 3px; top: 3px;
  background: #8b949e; border-radius: 50%; transition: .2s;
}
.switch input:checked + .slider { background: rgba(79,140,255,.35); }
.switch input:checked + .slider::before { transform: translateX(18px); background: var(--accent); }
.switch input:disabled + .slider { cursor: not-allowed; }

.field-row { display: flex; align-items: center; gap: 10px; margin-top: 10px; font-size: 12.5px; }
.field-row .label { width: 96px; color: var(--text-dim); flex-shrink: 0; }
.field-row .dim { font-size: 11.5px; }
.num { width: 80px; background: #0b0f16; border: 1px solid var(--border); border-radius: 7px; padding: 6px 9px; color: var(--text); }
.txt { flex: 1; min-width: 0; background: #0b0f16; border: 1px solid var(--border); border-radius: 7px; padding: 7px 10px; color: var(--text); font-size: 12.5px; }
.txt.full { width: 100%; }
.txt:focus, .num:focus { border-color: var(--accent); outline: none; }

.msg { font-size: 11.5px; line-height: 1.7; margin: 10px 0 0; }
.msg.ok { color: #56d364; }
.msg.bad { color: var(--red); }
.ok-line { font-size: 12.5px; color: #56d364; margin: 0 0 10px; }
.warn-line { font-size: 12px; color: var(--amber); margin: 0 0 10px; line-height: 1.7; }
.dim { color: var(--text-dim); }
.small { font-size: 11px; }

.kv { display: flex; gap: 10px; font-size: 12px; padding: 5px 0; }
.kv span { color: var(--text-dim); width: 96px; }
.kv b.warn { color: var(--amber); }

.steps { display: flex; align-items: center; gap: 8px; margin-bottom: 16px; }
.step-pill {
  font-size: 11px; padding: 3px 10px; border-radius: 12px;
  border: 1px solid var(--border); color: var(--text-dim);
}
.step-pill.done { color: var(--accent); border-color: rgba(79,140,255,.45); background: rgba(79,140,255,.1); }
.step-line { width: 22px; height: 1px; background: var(--border); }

.wiz { display: flex; flex-direction: column; gap: 12px; }
.qr-wrap { display: flex; gap: 18px; align-items: flex-start; }
.qr { background: #fff; border-radius: 8px; padding: 6px; width: 190px; height: 190px; }
.qr-side { flex: 1; display: flex; flex-direction: column; gap: 7px; font-size: 12px; }
.secret-box {
  display: flex; align-items: center; gap: 8px; background: #0b0f16;
  border: 1px solid var(--border); border-radius: 7px; padding: 8px 10px;
}
.secret-box code { flex: 1; font-size: 11.5px; word-break: break-all; color: #9ece6a; }
.link-sm { font-size: 11px; color: var(--accent); word-break: break-all; }

.code-row { display: flex; align-items: center; gap: 12px; }
.code-input {
  width: 180px; text-align: center; letter-spacing: 6px; font-size: 20px;
  background: #0b0f16; border: 1px solid var(--border); border-radius: 8px; padding: 9px; color: var(--text);
}
.code-input:focus { border-color: var(--accent); outline: none; }
.countdown { font-size: 11.5px; color: var(--text-dim); }

.codes { display: grid; grid-template-columns: repeat(auto-fill, minmax(130px, 1fr)); gap: 8px; }
.codes code {
  background: #0b0f16; border: 1px solid var(--border); border-radius: 6px;
  padding: 6px 8px; font-size: 12px; text-align: center; color: #9ece6a;
}

.strength { display: flex; align-items: center; gap: 10px; margin-top: 10px; }
.bars { display: flex; gap: 4px; }
.bar { width: 34px; height: 4px; border-radius: 2px; background: #2a3140; }
.bar.on { background: var(--accent); }
.strength .dim { font-size: 11.5px; }

.btn-row { display: flex; gap: 9px; margin-top: 14px; flex-wrap: wrap; }
.btn-row.right { justify-content: flex-end; }

.table-wrap { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; font-size: 12px; }
th { text-align: left; color: var(--text-dim); font-weight: 500; padding: 7px 8px; border-bottom: 1px solid var(--border); white-space: nowrap; }
td { padding: 8px; border-bottom: 1px solid rgba(255,255,255,.05); }
tbody tr:hover { background: rgba(255,255,255,.025); }
.mono { font-family: Consolas, "Cascadia Mono", monospace; font-size: 11.5px; }
.ua { max-width: 180px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
td.ops { white-space: nowrap; }
td.ops .btn { margin-right: 4px; }
.empty { text-align: center; color: var(--text-dim); padding: 24px; }

.tag { font-size: 10px; padding: 1px 7px; border-radius: 9px; border: 1px solid var(--border); color: var(--text-dim); }
.tag.on { color: #56d364; border-color: rgba(63,185,80,.45); background: rgba(63,185,80,.1); }
.tag.off { color: #8b949e; }
.tag.cur { color: var(--accent); border-color: rgba(79,140,255,.45); background: rgba(79,140,255,.1); }
.tag.warn { color: var(--amber); border-color: rgba(210,153,34,.45); background: rgba(210,153,34,.1); margin-left: 6px; }

.chk { display: flex; align-items: center; gap: 8px; font-size: 12px; color: var(--text-dim); margin-top: 10px; }

.mask { position: fixed; inset: 0; background: rgba(4,6,10,.68); display: flex; align-items: center; justify-content: center; z-index: 9300; }
.dlg { width: min(460px, 92vw); background: var(--bg-panel); border: 1px solid var(--border); border-radius: 11px; box-shadow: 0 22px 60px rgba(0,0,0,.6); }
.dlg-head { display: flex; align-items: center; padding: 12px 14px; border-bottom: 1px solid var(--border); font-size: 13.5px; font-weight: 600; }
.dlg-x { margin-left: auto; background: none; border: none; color: var(--text-dim); font-size: 17px; }
.dlg-x:hover { color: var(--red); }
.dlg-body { padding: 14px; display: flex; flex-direction: column; gap: 10px; }
.dlg-foot { display: flex; justify-content: flex-end; gap: 8px; padding: 10px 14px; border-top: 1px solid var(--border); }

@media (max-width: 900px) {
  .qr-wrap { flex-direction: column; }
  .field-row .label { width: 76px; }
}
</style>