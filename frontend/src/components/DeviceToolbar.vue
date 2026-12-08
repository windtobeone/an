<script setup lang="ts">
import { ref } from 'vue'
import type { DeviceActionName, WSClientMessage } from '../types/protocol'

const props = defineProps<{
  serial: string
  connected: boolean
}>()

const emit = defineEmits<{
  (e: 'control', msg: WSClientMessage): void
}>()

const textInput = ref('')
const screenOff = ref(false)

function sendAction(name: DeviceActionName) {
  emit('control', { type: 'action', name })
}

function toggleScreenPower() {
  screenOff.value = !screenOff.value
  sendAction(screenOff.value ? 'screen_off' : 'screen_on')
}

function sendTextOrChinese() {
  const val = textInput.value
  if (!val) return
  emit('control', { type: 'text', text: val })
  textInput.value = ''
}

function downloadScreenshot() {
  if (!props.serial) return
  const link = document.createElement('a')
  link.href = `/api/devices/${encodeURIComponent(props.serial)}/screenshot?t=${Date.now()}`
  link.download = `screenshot-${props.serial}.png`
  link.click()
}
</script>

<template>
  <aside class="toolbar">
    <div class="panel-group">
      <div class="group-title">系统导航</div>
      <div class="btn-grid">
        <button :disabled="!connected" @click="sendAction('back')" title="返回 (也可鼠标右键)">返回</button>
        <button :disabled="!connected" @click="sendAction('home')">桌面</button>
        <button :disabled="!connected" @click="sendAction('recents')">多任务</button>
        <button :disabled="!connected" @click="sendAction('power')">电源键</button>
        <button :disabled="!connected" @click="sendAction('volume_up')">音量 +</button>
        <button :disabled="!connected" @click="sendAction('volume_down')">音量 -</button>
        <button :disabled="!connected" @click="sendAction('rotate')">旋转屏幕</button>
        <button :disabled="!connected" @click="toggleScreenPower">
          {{ screenOff ? '点亮手机屏' : '熄屏省电' }}
        </button>
        <button :disabled="!connected" @click="sendAction('expand_notifications')">下拉通知</button>
        <button :disabled="!connected" @click="sendAction('collapse_panels')">收起通知</button>
        <button :disabled="!serial" @click="downloadScreenshot">ADB 截屏</button>
        <button :disabled="!connected" @click="sendAction('reset_video')">刷新关键帧</button>
      </div>
    </div>

    <div class="panel-group">
      <div class="group-title">中文 / 文本发送</div>
      <p class="hint">支持直接发送中文或长文本（通过剪贴板粘贴上屏），也可在投屏画面聚焦后按 Ctrl+V。</p>
      <textarea
        v-model="textInput"
        class="text-box"
        rows="3"
        placeholder="输入要发送到手机的中文或英文文本..."
        @keydown.ctrl.enter.prevent="sendTextOrChinese"
      ></textarea>
      <button class="primary-btn" :disabled="!connected || !textInput" @click="sendTextOrChinese">
        发送到手机 (Ctrl+Enter)
      </button>
    </div>

    <div class="panel-group tips">
      <div class="group-title">操作提示</div>
      <ul>
        <li>左键点击 / 按住拖拽：触控点击与滑动</li>
        <li>鼠标滚轮：页面上下 / 左右滚动</li>
        <li>鼠标右键：快捷返回（Back）</li>
        <li>点击画面聚焦后：键盘直接输入英文与方向/退格/回车键</li>
      </ul>
    </div>
  </aside>
</template>

<style scoped>
.toolbar {
  width: 280px;
  flex-shrink: 0;
  background: #111827;
  border-left: 1px solid #1f2937;
  padding: 16px;
  display: flex;
  flex-direction: column;
  gap: 18px;
  overflow-y: auto;
}

.panel-group {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.group-title {
  font-size: 12px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: #94a3b8;
}

.btn-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 8px;
}

button {
  background: #1e293b;
  color: #e2e8f0;
  border: 1px solid #334155;
  border-radius: 8px;
  padding: 8px 10px;
  font-size: 13px;
  cursor: pointer;
  transition: background 0.15s, border-color 0.15s;
}

button:hover:not(:disabled) {
  background: #273549;
  border-color: #475569;
}

button:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.primary-btn {
  background: #2563eb;
  border-color: #3b82f6;
  color: #fff;
  font-weight: 500;
}

.primary-btn:hover:not(:disabled) {
  background: #1d4ed8;
}

.text-box {
  width: 100%;
  box-sizing: border-box;
  background: #0b1120;
  color: #f1f5f9;
  border: 1px solid #334155;
  border-radius: 8px;
  padding: 8px 10px;
  font-size: 13px;
  resize: vertical;
  font-family: inherit;
}

.hint {
  margin: 0;
  font-size: 12px;
  color: #94a3b8;
  line-height: 1.45;
}

.tips ul {
  margin: 0;
  padding-left: 16px;
  font-size: 12px;
  color: #94a3b8;
  line-height: 1.6;
}
</style>

