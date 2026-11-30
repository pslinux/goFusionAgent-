<template>
  <div class="login-wrap">
    <div class="login-card">
      <div class="brand">
        <span class="logo"><Icon name="terminal" :size="26" /></span>
        <div>
          <h1>goFusionAgent</h1>
          <p class="sub">多 Agent 统一控制面板</p>
        </div>
      </div>

      <div v-if="loading" class="hint">正在检查登录状态…</div>

      <!-- 忘记密码：用恢复码重置 -->
      <form v-else-if="mode === 'forgot'" class="form" @submit.prevent="doForgot">
        <p class="lead">用恢复码重置密码</p>
        <label class="field">
          <span>用户名</span>
          <input v-model.trim="forgot.username" autocomplete="username" placeholder="admin" :disabled="busy" />
        </label>
        <label class="field">
          <span>恢复码</span>
          <input v-model.trim="forgot.code" placeholder="xxxxx-xxxxx" :disabled="busy" />
        </label>
        <label class="field">
          <span>新密码</span>
          <input v-model="forgot.password" type="password" autocomplete="new-password"
                 placeholder="至少 8 位" :disabled="busy" />
        </label>
        <p v-if="error" class="err">{{ error }}</p>
        <button class="submit" type="submit" :disabled="busy || !canForgot">
          {{ busy ? '处理中…' : '重置密码' }}
        </button>
        <button type="button" class="link back" @click="backToLogin">← 返回登录</button>
      </form>

      <form v-else class="form" @submit.prevent="submit">
        <!-- 首次使用提示：给出默认凭据，避免用户不知道从哪进 -->
        <div v-if="showDefaultHint" class="default-hint">
          首次使用请用默认账号 <code>admin</code> / <code>Admin123</code> 登录，登录后会要求修改密码。
        </div>

        <label class="field">
          <span>用户名</span>
          <input v-model.trim="form.username" autocomplete="username" placeholder="admin" :disabled="busy" />
        </label>

        <label class="field">
          <span>密码</span>
          <input v-model="form.password" type="password" autocomplete="current-password"
                 placeholder="请输入密码" :disabled="busy" />
        </label>

        <!-- 已绑定动态码时默认展开，不再等报错 -->
        <label v-if="needTotp" class="field">
          <span>{{ useRecovery ? '恢复码' : '动态码' }}</span>
          <div class="code-line">
            <input v-model.trim="code" :inputmode="useRecovery ? 'text' : 'numeric'"
                   :maxlength="useRecovery ? 11 : 6"
                   :placeholder="useRecovery ? 'xxxxx-xxxxx' : '6 位数字'"
                   :autocomplete="useRecovery ? 'off' : 'one-time-code'" :disabled="busy" />
            <span v-if="!useRecovery && countdown > 0" class="cd">{{ countdown }}s</span>
          </div>
          <button type="button" class="link" @click="toggleRecovery">
            {{ useRecovery ? '改用动态码' : '没有验证器？用恢复码' }}
          </button>
        </label>

        <p v-if="error" class="err">{{ error }}</p>
        <p v-if="info" class="info">{{ info }}</p>

        <button class="submit" type="submit" :disabled="busy || !canSubmit">
          {{ busy ? '登录中…' : '登录' }}
        </button>

        <div class="foot-links">
          <button type="button" class="link" @click="mode = 'forgot'">忘记密码？</button>
        </div>

        <p class="tip">
          动态码兼容 <b>Google Authenticator</b> / <b>阿里云验证器</b>（标准 TOTP：30 秒、6 位、SHA1）。
        </p>
      </form>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api'
import Icon from '../components/Icon.vue'

const emit = defineEmits(['success'])

const loading = ref(true)
const busy = ref(false)
const error = ref('')
const info = ref('')
const mode = ref('login')

const needTotp = ref(false)
const useRecovery = ref(false)
const code = ref('')
const countdown = ref(0)
let cdTimer = null

const form = ref({ username: 'admin', password: '' })
const forgot = ref({ username: 'admin', code: '', password: '' })

// 首次使用提示：只有当后端明确报告「还没有改过默认密码」时才显示。
// 由 /api/auth/me 返回的 mustChangePassword（首次初始化）或 defaultCredentialHint 决定。
const showDefaultHint = ref(false)

const canSubmit = computed(() => form.value.username && form.value.password &&
  (!needTotp.value || code.value.length >= 6))

const canForgot = computed(() => forgot.value.username && forgot.value.code &&
  (forgot.value.password || '').length >= 8)

function tickCountdown() {
  countdown.value = 30 - (Math.floor(Date.now() / 1000) % 30)
}

watch(needTotp, (on) => {
  clearInterval(cdTimer)
  if (on && !useRecovery.value) {
    tickCountdown()
    cdTimer = setInterval(tickCountdown, 1000)
  }
})
watch(useRecovery, (on) => {
  clearInterval(cdTimer)
  if (needTotp.value && !on) {
    tickCountdown()
    cdTimer = setInterval(tickCountdown, 1000)
  }
})
onBeforeUnmount(() => clearInterval(cdTimer))

function toggleRecovery() {
  useRecovery.value = !useRecovery.value
  code.value = ''
  error.value = ''
}

function backToLogin() {
  mode.value = 'login'
  error.value = ''
}

onMounted(async () => {
  try {
    const me = await api.me()
    if (me.loggedIn) {
      emit('success', me)
      return
    }
    // 关键：已绑定动态码就默认展开输入框，而不是先报错再展开
    needTotp.value = !!me.totpBound
    // 首次使用（默认密码未改）时给出提示
    showDefaultHint.value = !!me.defaultCredentialHint
    info.value = me.authEnabled ? '' : '当前未启用登录校验'
  } catch (e) {
    // 忽略：显示登录表单即可
  } finally {
    loading.value = false
  }
})

async function submit() {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try {
    const body = { username: form.value.username, password: form.value.password }
    if (needTotp.value && code.value) {
      if (useRecovery.value) body.recovery = code.value
      else body.totp = code.value
    }
    const res = await api.login(body)
    emit('success', res)
  } catch (e) {
    const msg = String(e.message || e)
    error.value = msg
    if (/动态码/.test(msg)) {
      needTotp.value = true
      code.value = ''
    }
  } finally {
    busy.value = false
  }
}

async function doForgot() {
  if (busy.value || !canForgot.value) return
  error.value = ''
  busy.value = true
  try {
    const r = await api.forgotPassword({
      username: forgot.value.username,
      recoveryCode: forgot.value.code,
      newPassword: forgot.value.password
    })
    // 展示新恢复码
    info.value = r.message || '密码已重置'
    mode.value = 'login'
    form.value.username = forgot.value.username
    forgot.value = { username: forgot.value.username, code: '', password: '' }
    emit('recoveryCodes', r.recoveryCodes || [])
  } catch (e) {
    error.value = String(e.message || e)
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.login-wrap {
  position: fixed; inset: 0; display: flex; align-items: center; justify-content: center;
  background: radial-gradient(1200px 600px at 50% -10%, #17233a 0%, #0a0d13 60%);
}
.login-card {
  width: 390px; background: var(--bg-panel); border: 1px solid var(--border);
  border-radius: 14px; padding: 26px 26px 20px; box-shadow: 0 20px 60px rgba(0,0,0,.55);
}
.brand { display: flex; align-items: center; gap: 12px; margin-bottom: 20px; }
.brand .logo { font-size: 30px; }
.brand h1 { font-size: 19px; margin: 0; }
.brand .sub { font-size: 12px; color: var(--text-dim); margin: 3px 0 0; }
.form { display: flex; flex-direction: column; gap: 14px; }
.lead { font-size: 13px; color: var(--text); margin: 0 0 2px; }
.default-hint {
  font-size: 11.5px; line-height: 1.8; color: var(--amber);
  background: rgba(210,153,34,.1); border: 1px solid rgba(210,153,34,.3);
  border-radius: 8px; padding: 8px 11px;
}
.default-hint code { background: rgba(0,0,0,.35); padding: 1px 5px; border-radius: 4px; color: #ffd28a; }
.field { display: flex; flex-direction: column; gap: 6px; font-size: 12px; color: var(--text-dim); }
.field input {
  background: #0b0f16; border: 1px solid var(--border); border-radius: 8px;
  padding: 9px 11px; color: var(--text); font-size: 13px; outline: none;
}
.field input:focus { border-color: var(--accent); }
.code-line { position: relative; display: flex; align-items: center; }
.code-line input { flex: 1; letter-spacing: 3px; }
.cd { position: absolute; right: 10px; font-size: 11px; color: #6b7280; }
.field .link { align-self: flex-start; background: none; border: none; color: var(--accent); font-size: 11.5px; padding: 2px 0; }
.submit {
  background: var(--accent); color: #fff; border: none; border-radius: 8px;
  padding: 10px; font-size: 13.5px; font-weight: 600;
}
.submit:disabled { opacity: .55; }
.err { color: var(--red); font-size: 12.5px; margin: 0; }
.info { color: #56d364; font-size: 12px; margin: 0; line-height: 1.7; }
.hint { color: var(--text-dim); font-size: 12.5px; }
.foot-links { display: flex; justify-content: flex-end; }
.foot-links .link, .link.back {
  background: none; border: none; color: var(--text-dim); font-size: 11.5px; padding: 0;
}
.foot-links .link:hover, .link.back:hover { color: var(--accent); }
.tip { color: #6b7280; font-size: 11px; line-height: 1.7; margin: 4px 0 0; }
.tip b { color: var(--text-dim); }
</style>