<script setup lang="ts">
import { ref, watch } from 'vue'
import type { DeviceActionName, WSClientMessage } from '../types/protocol'

const props = defineProps<{
  serial: string
  connected: boolean
}>()

const emit = defineEmits<{
  (e: 'control', msg: WSClientMessage): void
}>()

const screenOff = ref(false)

watch(
  () => [props.serial, props.connected] as const,
  ([, connected], prev) => {
    if (!connected || (prev && prev[0] !== props.serial)) {
      screenOff.value = false
    }
  }
)

function sendAction(name: DeviceActionName) {
  emit('control', { type: 'action', name })
}

function toggleScreenPower() {
  screenOff.value = !screenOff.value
  sendAction(screenOff.value ? 'screen_off' : 'screen_on')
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
  <div class="device-dock" aria-label="快捷物理按键">
    <button :disabled="!connected" title="返回 (或鼠标右键)" @click="sendAction('back')">
      <svg viewBox="0 0 24 24"><path d="M19 12H5m0 0l6 6m-6-6l6-6" /></svg>
    </button>
    <button :disabled="!connected" title="桌面 (Home)" @click="sendAction('home')">
      <svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="7" /></svg>
    </button>
    <button :disabled="!connected" title="多任务 (Recents)" @click="sendAction('recents')">
      <svg viewBox="0 0 24 24"><rect x="6" y="6" width="12" height="12" rx="2" /></svg>
    </button>

    <div class="divider"></div>

    <button :disabled="!connected" title="电源键" @click="sendAction('power')">
      <svg viewBox="0 0 24 24"><path d="M12 3v9m5.6-6.6a8 8 0 11-11.2 0" /></svg>
    </button>
    <button :disabled="!connected" title="音量 +" @click="sendAction('volume_up')">
      <svg viewBox="0 0 24 24"><path d="M11 5L6 9H2v6h4l5 4V5zm5 4v6m-3-3h6" /></svg>
    </button>
    <button :disabled="!connected" title="音量 -" @click="sendAction('volume_down')">
      <svg viewBox="0 0 24 24"><path d="M11 5L6 9H2v6h4l5 4V5zm4 7h6" /></svg>
    </button>

    <div class="divider"></div>

    <button :disabled="!connected" title="旋转屏幕" @click="sendAction('rotate')">
      <svg viewBox="0 0 24 24"><path d="M21 12a9 9 0 11-3-6.7M21 3v5h-5" /></svg>
    </button>
    <button
      :disabled="!connected"
      :class="{ active: screenOff }"
      :title="screenOff ? '点亮手机屏' : '熄屏省电'"
      @click="toggleScreenPower"
    >
      <svg viewBox="0 0 24 24"><path d="M21 12.8A9 9 0 1111.2 3a7 7 0 009.8 9.8z" /></svg>
    </button>
    <button :disabled="!connected" title="下拉通知栏" @click="sendAction('expand_notifications')">
      <svg viewBox="0 0 24 24"><path d="M6 9l6 6 6-6" /></svg>
    </button>
    <button :disabled="!connected" title="收起通知栏" @click="sendAction('collapse_panels')">
      <svg viewBox="0 0 24 24"><path d="M6 15l6-6 6 6" /></svg>
    </button>

    <div class="divider"></div>

    <button :disabled="!serial" title="ADB 截屏下载" @click="downloadScreenshot">
      <svg viewBox="0 0 24 24"><path d="M4 7h3l2-2h6l2 2h3v12H4V7zm8 3a3.5 3.5 0 100 7 3.5 3.5 0 000-7z" /></svg>
    </button>
    <button :disabled="!connected" title="刷新关键帧 (IDR)" @click="sendAction('reset_video')">
      <svg viewBox="0 0 24 24"><path d="M13 2L4 14h7l-1 8 9-12h-7l1-8z" /></svg>
    </button>
  </div>
</template>

<style scoped>
.device-dock {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  padding: 10px 8px;
  background: var(--bg-dock);
  border: 1px solid var(--border-subtle);
  border-radius: 16px;
  box-shadow: var(--shadow-card);
  flex-shrink: 0;
  max-height: 100%;
  overflow-y: auto;
}

button {
  width: 42px;
  height: 38px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  background: var(--bg-btn);
  color: var(--text-primary);
  border: 1px solid var(--border-strong);
  border-radius: 10px;
  cursor: pointer;
  transition: background 0.15s, border-color 0.15s, color 0.15s, transform 0.1s;
}

button:hover:not(:disabled) {
  background: var(--bg-btn-hover);
  border-color: #3b82f6;
  color: #2563eb;
}

button:active:not(:disabled) {
  transform: scale(0.95);
}

button.active {
  background: #2563eb;
  border-color: #3b82f6;
  color: #fff;
}

button:disabled {
  opacity: 0.52;
  color: var(--text-muted);
  cursor: not-allowed;
}

svg {
  width: 19px;
  height: 19px;
  fill: none;
  stroke: currentColor;
  stroke-width: 2.1;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.divider {
  width: 24px;
  height: 1px;
  background: var(--border-strong);
  margin: 2px 0;
}

@media (max-width: 900px) {
  .device-dock {
    flex-direction: row;
    width: 100%;
    max-width: 100%;
    max-height: none;
    justify-content: flex-start;
    overflow-x: auto;
    overflow-y: hidden;
    -webkit-overflow-scrolling: touch;
    scrollbar-width: none;
    padding: 6px 8px;
    gap: 6px;
    border-radius: 12px;
  }

  .device-dock::-webkit-scrollbar {
    display: none;
  }

  button {
    width: 40px;
    height: 40px;
    flex-shrink: 0;
  }

  .divider {
    width: 1px;
    height: 22px;
    margin: 0 2px;
    flex-shrink: 0;
  }
}
</style>

