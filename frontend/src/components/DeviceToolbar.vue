<script setup lang="ts">
import { ref } from 'vue'
import type { DeviceActionName, WSClientMessage } from '../types/protocol'

const props = defineProps<{
  serial: string
  connected: boolean
  deviceClipboard: string
  autoSyncClipboard: boolean
  uploading: boolean
}>()

const emit = defineEmits<{
  (e: 'control', msg: WSClientMessage): void
  (e: 'upload-file', file: File): void
  (e: 'update:autoSyncClipboard', val: boolean): void
  (e: 'copy-device-clipboard'): void
}>()

const textInput = ref('')
const screenOff = ref(false)
const fileInputRef = ref<HTMLInputElement | null>(null)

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

function triggerFilePicker() {
  fileInputRef.value?.click()
}

function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) {
    emit('upload-file', file)
    input.value = ''
  }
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
      <div class="group-title">APK 安装与文件推送</div>
      <input ref="fileInputRef" type="file" class="hidden-input" @change="onFileChange" />
      <button class="secondary-btn" :disabled="!serial || uploading" @click="triggerFilePicker">
        {{ uploading ? '传输中...' : '选择 APK 安装 / 推送文件' }}
      </button>
      <p class="hint">也可直接将 `.apk` 或普通文件拖入左侧投屏区域，自动安装或推送至 `/sdcard/Download/`。</p>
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

    <div class="panel-group">
      <div class="group-title">手机剪贴板同步</div>
      <label class="checkbox-row">
        <input
          type="checkbox"
          :checked="autoSyncClipboard"
          @change="emit('update:autoSyncClipboard', ($event.target as HTMLInputElement).checked)"
        />
        <span>自动写入电脑剪贴板 (HTTPS)</span>
      </label>
      <textarea
        :value="deviceClipboard"
        class="text-box readonly"
        rows="2"
        readonly
        placeholder="在手机上复制文本后将同步显示在这里..."
      ></textarea>
      <button :disabled="!deviceClipboard" @click="emit('copy-device-clipboard')">
        复制手机剪贴板到电脑
      </button>
    </div>

    <div class="panel-group tips">
      <div class="group-title">操作提示</div>
      <ul>
        <li>左键点击 / 按住拖拽：触控点击与滑动</li>
        <li>Ctrl/Alt + 拖拽 或 Ctrl + 滚轮：双指捏合缩放</li>
        <li>鼠标滚轮：页面上下 / 左右滚动</li>
        <li>鼠标右键：快捷返回（Back）</li>
        <li>点击画面聚焦后：支持键盘直输与 Ctrl+V 粘贴</li>
      </ul>
    </div>
  </aside>
</template>

<style scoped>
.toolbar {
  width: 290px;
  flex-shrink: 0;
  background: #111827;
  border-left: 1px solid #1f2937;
  padding: 16px;
  display: flex;
  flex-direction: column;
  gap: 16px;
  overflow-y: auto;
}

.panel-group {
  display: flex;
  flex-direction: column;
  gap: 8px;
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

.hidden-input {
  display: none;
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

.secondary-btn {
  background: #0f766e;
  border-color: #14b8a6;
  color: #f0fdfa;
  font-weight: 500;
}

.secondary-btn:hover:not(:disabled) {
  background: #0d9488;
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

.text-box.readonly {
  color: #cbd5e1;
}

.checkbox-row {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: #cbd5e1;
  cursor: pointer;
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
