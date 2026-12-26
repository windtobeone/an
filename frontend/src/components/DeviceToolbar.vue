<script setup lang="ts">
import { ref } from 'vue'
import type { WSClientMessage } from '../types/protocol'

defineProps<{
  serial: string
  connected: boolean
  deviceClipboard: string
  autoSyncClipboard: boolean
  uploading: boolean
  mobileOpen?: boolean
}>()

const emit = defineEmits<{
  (e: 'control', msg: WSClientMessage): void
  (e: 'upload-file', file: File): void
  (e: 'update:autoSyncClipboard', val: boolean): void
  (e: 'copy-device-clipboard'): void
  (e: 'close'): void
}>()

const textInput = ref('')
const showHelp = ref(false)
const fileInputRef = ref<HTMLInputElement | null>(null)

function sendTextOrChinese() {
  const val = textInput.value
  if (!val) return
  emit('control', { type: 'text', text: val })
  textInput.value = ''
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
  <div v-if="mobileOpen" class="toolbar-backdrop" @click="emit('close')"></div>
  <aside class="toolbar" :class="{ 'mobile-open': mobileOpen }">
    <div class="mobile-sheet-header">
      <strong>调试工具（APK / 文本 / 剪贴板）</strong>
      <button class="sheet-close-btn" type="button" @click="emit('close')">关闭</button>
    </div>
    <div class="panel-group">
      <div class="group-title">APK 安装与文件推送</div>
      <input ref="fileInputRef" type="file" class="hidden-input" @change="onFileChange" />
      <button class="secondary-btn" :disabled="!serial || uploading" @click="triggerFilePicker">
        {{ uploading ? '传输中...' : '选择 APK 安装 / 推送文件' }}
      </button>
      <p class="hint">也可直接将 `.apk` 或普通文件拖入左侧投屏区域（推送至 `/sdcard/Download/`）。</p>
    </div>

    <div class="panel-group">
      <div class="group-title">中文 / 文本发送</div>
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
        rows="3"
        readonly
        placeholder="在手机上复制文本后将同步显示在这里..."
      ></textarea>
      <button :disabled="!deviceClipboard" @click="emit('copy-device-clipboard')">
        复制手机剪贴板到电脑
      </button>
    </div>

    <div class="toolbar-footer">
      <button class="help-btn" @click="showHelp = !showHelp">
        {{ showHelp ? '收起快捷键说明' : '? 操作与快捷键说明' }}
      </button>
      <ul v-if="showHelp" class="help-list">
        <li>左键点击 / 拖拽：触控点击与滑动</li>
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
  width: 280px;
  flex-shrink: 0;
  background: var(--bg-surface);
  border-left: 1px solid var(--border-subtle);
  padding: 14px;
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
  letter-spacing: 0.04em;
  color: var(--text-muted);
}

.hidden-input {
  display: none;
}

button {
  background: var(--bg-btn);
  color: var(--text-primary);
  border: 1px solid var(--border-strong);
  border-radius: 8px;
  padding: 8px 10px;
  font-size: 12.5px;
  cursor: pointer;
  transition: background 0.15s, border-color 0.15s;
}

button:hover:not(:disabled) {
  background: var(--bg-btn-hover);
  border-color: #3b82f6;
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
  background: var(--bg-input);
  color: var(--text-primary);
  border: 1px solid var(--border-strong);
  border-radius: 8px;
  padding: 8px 10px;
  font-size: 12.5px;
  resize: vertical;
  font-family: inherit;
}

.text-box.readonly {
  color: var(--text-secondary);
}

.checkbox-row {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-secondary);
  cursor: pointer;
}

.hint {
  margin: 0;
  font-size: 11.5px;
  color: var(--text-muted);
  line-height: 1.45;
}

.toolbar-footer {
  margin-top: auto;
  padding-top: 8px;
  border-top: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.help-btn {
  background: transparent;
  border-color: var(--border-subtle);
  color: var(--text-muted);
  font-size: 12px;
  padding: 6px 8px;
}

.help-list {
  margin: 0;
  padding-left: 16px;
  font-size: 11.5px;
  color: var(--text-muted);
  line-height: 1.6;
}

.toolbar-backdrop,
.mobile-sheet-header {
  display: none;
}

@media (max-width: 900px) {
  .toolbar-backdrop {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 50;
    background: rgba(15, 23, 42, 0.48);
  }

  .toolbar {
    display: none;
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    width: 100%;
    max-height: 78dvh;
    z-index: 55;
    border-left: none;
    border-top: 1px solid var(--border-strong);
    border-radius: 18px 18px 0 0;
    box-shadow: 0 -12px 36px rgba(0, 0, 0, 0.28);
    padding: 12px 14px calc(16px + env(safe-area-inset-bottom, 0px));
    gap: 14px;
  }

  .toolbar.mobile-open {
    display: flex;
  }

  .mobile-sheet-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding-bottom: 8px;
    border-bottom: 1px solid var(--border-subtle);
    font-size: 13.5px;
    color: var(--text-primary);
  }

  .sheet-close-btn {
    padding: 4px 10px;
    font-size: 12px;
  }

  .text-box {
    font-size: 16px;
  }
}
</style>
