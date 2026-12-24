<script setup lang="ts">
import { ref } from 'vue'

const emit = defineEmits<{
  (e: 'authenticated'): void
}>()

const token = ref('')
const submitting = ref(false)
const errorText = ref('')

async function submitLogin() {
  const val = token.value.trim()
  if (!val || submitting.value) return
  submitting.value = true
  errorText.value = ''

  try {
    const res = await fetch('/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token: val })
    })
    let msg = ''
    try {
      const data = (await res.json()) as { error?: string }
      msg = data.error || ''
    } catch {
      msg = `HTTP ${res.status}`
    }
    if (!res.ok) {
      if (res.status === 429) {
        errorText.value = '登录失败次数过多，请 5 分钟后再试'
      } else if (res.status === 401) {
        errorText.value = '访问令牌错误，请检查 AUTH_TOKEN'
      } else {
        errorText.value = msg || '认证失败'
      }
      return
    }
    token.value = ''
    emit('authenticated')
  } catch (err) {
    errorText.value = err instanceof Error ? err.message : '网络请求失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="login-backdrop">
    <form class="login-card" @submit.prevent="submitLogin">
      <div class="login-header">
        <span class="dot"></span>
        <h2>Android Web Debugger</h2>
      </div>
      <p class="desc">请输入服务端配置的 <code>AUTH_TOKEN</code> 以解锁设备调试工作台。</p>

      <input
        v-model="token"
        type="password"
        class="token-input"
        autocomplete="current-password"
        placeholder="输入访问令牌 (AUTH_TOKEN)"
        :disabled="submitting"
        autofocus
      />

      <p v-if="errorText" class="err-msg">{{ errorText }}</p>

      <button type="submit" class="submit-btn" :disabled="submitting || !token.trim()">
        {{ submitting ? '验证中...' : '解锁工作台' }}
      </button>
    </form>
  </div>
</template>

<style scoped>
.login-backdrop {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  align-items: center;
  justify-content: center;
  background-color: var(--bg-app);
  background-image: radial-gradient(var(--stage-dot) 1px, transparent 1px);
  background-size: 20px 20px;
  padding: 20px;
}

.login-card {
  width: 100%;
  max-width: 380px;
  background: var(--bg-surface);
  border: 1px solid var(--border-strong);
  border-radius: 16px;
  padding: 24px;
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.login-header {
  display: flex;
  align-items: center;
  gap: 8px;
}

.dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: #2563eb;
}

h2 {
  margin: 0;
  font-size: 16px;
  color: var(--text-primary);
}

.desc {
  margin: 0;
  font-size: 12.5px;
  color: var(--text-secondary);
  line-height: 1.5;
}

.token-input {
  width: 100%;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--border-strong);
  background: var(--bg-input);
  color: var(--text-primary);
  font-size: 13px;
}

.err-msg {
  margin: 0;
  font-size: 12px;
  color: var(--log-err);
}

.submit-btn {
  padding: 10px 14px;
  border-radius: 8px;
  border: 1px solid #3b82f6;
  background: #2563eb;
  color: #fff;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.submit-btn:hover:not(:disabled) {
  background: #1d4ed8;
}

.submit-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
</style>
