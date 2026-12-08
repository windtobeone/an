<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import DeviceToolbar from './components/DeviceToolbar.vue'
import LogcatPanel from './components/LogcatPanel.vue'
import StreamStage from './components/StreamStage.vue'
import { canUseWebCodecs, type DecoderKind } from './decoders/types'
import {
  WS_FLAG_CONFIG,
  WS_FLAG_KEYFRAME,
  type AdbDevice,
  type HealthResponse,
  type ServerTextEvent,
  type WSClientMessage
} from './types/protocol'

const devices = ref<AdbDevice[]>([])
const selectedSerial = ref('')
const wirelessAddr = ref('')
const health = ref<HealthResponse | null>(null)
const notice = ref('')
const errorMsg = ref('')

const maxSize = ref(1080)
const bitRate = ref(4000000)
const maxFps = ref(60)
const preferredDecoder = ref<'auto' | DecoderKind>('auto')
const activeDecoder = ref<DecoderKind>('webcodecs')
const webCodecsSupported = canUseWebCodecs()
const deviceClipboard = ref('')
const autoSyncClipboard = ref(window.isSecureContext)
const uploading = ref(false)
const showLogcat = ref(false)

const streamState = ref<'idle' | 'connecting' | 'streaming' | 'stopped' | 'error'>('idle')
const statusMessage = ref('请选择设备并开始投屏')
const deviceName = ref('')
const width = ref(0)
const height = ref(0)
const fps = ref(0)
const autoReconnect = ref(true)
const isReconnecting = ref(false)

const stageRef = ref<InstanceType<typeof StreamStage> | null>(null)
let ws: WebSocket | null = null
let manualStop = false
let reconnectAttempts = 0
let reconnectTimer: number | null = null

const isStreaming = computed(() => streamState.value === 'streaming' || streamState.value === 'connecting')
const selectedDevice = computed(() => devices.value.find((d) => d.serial === selectedSerial.value) ?? null)

async function fetchHealth() {
  try {
    const res = await fetch('/api/health')
    if (res.ok) {
      health.value = (await res.json()) as HealthResponse
    }
  } catch {
    // ignore transient health error
  }
}

async function refreshDevices() {
  errorMsg.value = ''
  try {
    const res = await fetch('/api/devices')
    const data = (await res.json()) as { devices?: AdbDevice[]; error?: string }
    if (!res.ok) {
      throw new Error(data.error || '获取设备列表失败')
    }
    devices.value = data.devices ?? []
    if (devices.value.length > 0 && !devices.value.some((d) => d.serial === selectedSerial.value)) {
      const ready = devices.value.find((d) => d.state === 'device')
      selectedSerial.value = (ready ?? devices.value[0]).serial
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  }
}

async function connectWireless() {
  const addr = wirelessAddr.value.trim()
  if (!addr) return
  errorMsg.value = ''
  notice.value = ''
  try {
    const res = await fetch('/api/devices/connect', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ address: addr })
    })
    const data = (await res.json()) as { message?: string; error?: string }
    if (!res.ok) {
      throw new Error(data.error || '无线连接失败')
    }
    notice.value = data.message || `已连接 ${addr}`
    await refreshDevices()
    selectedSerial.value = addr
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  }
}

async function enableTCPIP() {
  if (!selectedSerial.value) return
  errorMsg.value = ''
  notice.value = ''
  try {
    const res = await fetch(`/api/devices/${encodeURIComponent(selectedSerial.value)}/tcpip`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ port: 5555 })
    })
    const data = (await res.json()) as { ip?: string; port?: number; error?: string }
    if (!res.ok) {
      throw new Error(data.error || '开启 TCP/IP 调试失败')
    }
    if (data.ip) {
      wirelessAddr.value = `${data.ip}:${data.port ?? 5555}`
      notice.value = `已开启 TCP/IP 5555，设备 Wi-Fi IP: ${wirelessAddr.value}`
    } else {
      notice.value = '已开启 TCP/IP 5555，请输入手机局域网 IP 进行连接'
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  }
}

function clearReconnectTimer() {
  if (reconnectTimer !== null) {
    clearTimeout(reconnectTimer)
    reconnectTimer = null
  }
  isReconnecting.value = false
}

function closeActiveSocket() {
  if (ws) {
    ws.onopen = null
    ws.onmessage = null
    ws.onerror = null
    ws.onclose = null
    ws.close()
    ws = null
  }
}

function scheduleReconnect(reason: string) {
  if (manualStop || !autoReconnect.value || !selectedSerial.value || reconnectTimer !== null) {
    return
  }
  const delays = [1500, 3000, 5000]
  const delayMs = delays[Math.min(reconnectAttempts, delays.length - 1)]
  reconnectAttempts++
  isReconnecting.value = true
  statusMessage.value = `${reason}，${(delayMs / 1000).toFixed(1)} 秒后检测设备重连 (第 ${reconnectAttempts} 次)...`

  reconnectTimer = window.setTimeout(async () => {
    reconnectTimer = null
    if (manualStop || !autoReconnect.value || !selectedSerial.value) {
      isReconnecting.value = false
      return
    }
    await refreshDevices()
    const online = devices.value.some(
      (d) => d.serial === selectedSerial.value && d.state === 'device'
    )
    if (online) {
      startStream()
    } else {
      scheduleReconnect('等待设备重新接入')
    }
  }, delayMs)
}

function startStream() {
  if (!selectedSerial.value) return
  manualStop = false
  clearReconnectTimer()
  closeActiveSocket()

  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const params = new URLSearchParams({
    maxSize: String(maxSize.value),
    bitRate: String(bitRate.value),
    maxFps: String(maxFps.value)
  })
  const url = `${proto}//${window.location.host}/ws/stream/${encodeURIComponent(selectedSerial.value)}?${params}`

  streamState.value = 'connecting'
  statusMessage.value = '正在建立 WebSocket 与 scrcpy 通道...'
  errorMsg.value = ''

  ws = new WebSocket(url)
  ws.binaryType = 'arraybuffer'

  ws.onmessage = (ev) => {
    if (typeof ev.data === 'string') {
      const msg = JSON.parse(ev.data) as ServerTextEvent
      if (msg.type === 'session') {
        deviceName.value = msg.deviceName
        width.value = msg.width
        height.value = msg.height
      } else if (msg.type === 'status') {
        streamState.value = msg.state
        if (msg.message) statusMessage.value = msg.message
        if (msg.state === 'streaming') {
          reconnectAttempts = 0
          clearReconnectTimer()
        } else if ((msg.state === 'stopped' || msg.state === 'error') && !manualStop) {
          closeActiveSocket()
          scheduleReconnect(msg.message || '投屏流已中断')
        }
      } else if (msg.type === 'clipboard') {
        deviceClipboard.value = msg.text
        if (autoSyncClipboard.value && window.isSecureContext && navigator.clipboard?.writeText) {
          void navigator.clipboard.writeText(msg.text).catch(() => {
            // Browser may deny background writeText when tab isn't focused; text remains in toolbar.
          })
        }
      }
      return
    }

    if (ev.data instanceof ArrayBuffer && ev.data.byteLength > 9) {
      const view = new DataView(ev.data)
      const flags = view.getUint8(0)
      const isConfig = (flags & WS_FLAG_CONFIG) !== 0
      const isKeyFrame = (flags & WS_FLAG_KEYFRAME) !== 0
      const ptsUs = Number(view.getBigUint64(1, false))
      const payload = new Uint8Array(ev.data, 9)
      stageRef.value?.feedVideoPacket(isConfig, isKeyFrame, ptsUs, payload)
    }
  }

  ws.onerror = () => {
    streamState.value = 'error'
    statusMessage.value = 'WebSocket 连接异常'
  }

  ws.onclose = () => {
    ws = null
    if (!manualStop) {
      if (streamState.value !== 'error') {
        streamState.value = 'stopped'
      }
      scheduleReconnect('投屏连接已断开')
    }
  }
}

function stopStream() {
  manualStop = true
  reconnectAttempts = 0
  clearReconnectTimer()
  closeActiveSocket()
  streamState.value = 'idle'
  statusMessage.value = '已停止投屏'
  width.value = 0
  height.value = 0
  fps.value = 0
}

function sendControl(msg: WSClientMessage) {
  if (!ws || ws.readyState !== WebSocket.OPEN) return
  ws.send(JSON.stringify(msg))
}

function applyStreamConfig() {
  if (ws && ws.readyState === WebSocket.OPEN) {
    sendControl({
      type: 'config',
      maxSize: maxSize.value,
      bitRate: bitRate.value,
      maxFps: maxFps.value
    })
  }
}

async function copyDeviceClipboard() {
  if (!deviceClipboard.value) return
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(deviceClipboard.value)
      notice.value = '已复制手机剪贴板内容到电脑'
      return
    }
  } catch {
    // Fallback below for non-secure HTTP contexts
  }
  const ta = document.createElement('textarea')
  ta.value = deviceClipboard.value
  ta.style.position = 'fixed'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  ta.select()
  document.execCommand('copy')
  ta.remove()
  notice.value = '已复制手机剪贴板内容到电脑'
}

async function handleFileUpload(file: File) {
  if (!selectedSerial.value) {
    errorMsg.value = '请先选择一个在线设备'
    return
  }
  uploading.value = true
  errorMsg.value = ''
  const isApk = file.name.toLowerCase().endsWith('.apk')
  notice.value = isApk ? `正在安装 ${file.name}...` : `正在推送 ${file.name} 到 /sdcard/Download/...`
  try {
    const form = new FormData()
    form.append('file', file)
    const endpoint = isApk ? 'install' : 'push'
    const res = await fetch(`/api/devices/${encodeURIComponent(selectedSerial.value)}/${endpoint}`, {
      method: 'POST',
      body: form
    })
    const data = (await res.json()) as { output?: string; remotePath?: string; error?: string }
    if (!res.ok) {
      throw new Error(data.error || '文件操作失败')
    }
    notice.value = isApk
      ? `APK 安装完成 (${file.name}): ${data.output || 'Success'}`
      : `文件已推送到 ${data.remotePath}`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  } finally {
    uploading.value = false
  }
}

onMounted(async () => {
  await Promise.all([fetchHealth(), refreshDevices()])
})

onBeforeUnmount(() => {
  stopStream()
})
</script>

<template>
  <div class="app-shell">
    <header class="topbar">
      <div class="brand">
        <span class="brand-dot"></span>
        <h1>Android Web Debugger</h1>
        <span v-if="health" class="badge">scrcpy {{ health.scrcpyVersion }}</span>
        <span class="badge" :class="activeDecoder">{{ activeDecoder.toUpperCase() }}</span>
        <span v-if="width > 0" class="badge">{{ width }}×{{ height }} · {{ fps }} FPS</span>
      </div>

      <div class="controls-row">
        <select v-model="selectedSerial" class="select-input">
          <option value="" disabled>选择 Android 设备</option>
          <option v-for="d in devices" :key="d.serial" :value="d.serial">
            {{ d.model || d.serial }} ({{ d.serial }}) [{{ d.state }}]
          </option>
        </select>
        <button @click="refreshDevices">刷新</button>

        <button
          v-if="selectedDevice && selectedDevice.transport === 'usb' && selectedDevice.state === 'device'"
          @click="enableTCPIP"
          title="将 USB 设备切换为无线 5555 调试"
        >
          开启无线5555
        </button>

        <div class="inline-group">
          <input
            v-model="wirelessAddr"
            class="text-input"
            placeholder="无线ADB IP:5555"
            @keydown.enter="connectWireless"
          />
          <button @click="connectWireless">连接</button>
        </div>

        <select v-model.number="maxSize" class="select-sm" @change="applyStreamConfig" title="长边分辨率上限">
          <option :value="720">720p</option>
          <option :value="1080">1080p</option>
          <option :value="1440">1440p</option>
        </select>
        <select v-model.number="bitRate" class="select-sm" @change="applyStreamConfig" title="视频码率">
          <option :value="2000000">2 Mbps</option>
          <option :value="4000000">4 Mbps</option>
          <option :value="8000000">8 Mbps</option>
        </select>
        <select v-model.number="maxFps" class="select-sm" @change="applyStreamConfig" title="最大帧率">
          <option :value="30">30 FPS</option>
          <option :value="60">60 FPS</option>
        </select>
        <select v-model="preferredDecoder" class="select-sm" title="视频解码器">
          <option value="auto">自动解码</option>
          <option value="webcodecs" :disabled="!webCodecsSupported">
            {{ webCodecsSupported ? 'WebCodecs' : 'WebCodecs (需HTTPS)' }}
          </option>
          <option value="mse">MSE (HTTP)</option>
        </select>

        <button
          :disabled="!selectedSerial"
          @click="showLogcat = !showLogcat"
          title="展开/收起实时 Logcat 面板"
        >
          {{ showLogcat ? '收起 Logcat' : '实时 Logcat' }}
        </button>

        <label class="reconnect-toggle" title="USB 插拔或断线后自动轮询重连">
          <input v-model="autoReconnect" type="checkbox" />
          <span>断线重连</span>
        </label>

        <button
          v-if="!isStreaming && !isReconnecting"
          class="btn-start"
          :disabled="!selectedSerial"
          @click="startStream"
        >
          开始投屏
        </button>
        <button v-else class="btn-stop" @click="stopStream">
          {{ isReconnecting ? '取消重连' : '停止投屏' }}
        </button>
      </div>
    </header>

    <div v-if="errorMsg || notice" class="banner" :class="{ err: !!errorMsg }">
      <span>{{ errorMsg || notice }}</span>
      <button class="banner-close" @click="errorMsg = ''; notice = ''">×</button>
    </div>

    <div class="main-column">
      <main class="workspace">
        <StreamStage
          ref="stageRef"
          :width="width"
          :height="height"
          :preferred-decoder="preferredDecoder"
          :stream-state="streamState"
          :status-message="statusMessage"
          @control="sendControl"
          @decoder-change="activeDecoder = $event"
          @fps-update="fps = $event"
          @file-drop="handleFileUpload"
        />
        <DeviceToolbar
          :serial="selectedSerial"
          :connected="streamState === 'streaming'"
          :device-clipboard="deviceClipboard"
          :auto-sync-clipboard="autoSyncClipboard"
          :uploading="uploading"
          @control="sendControl"
          @upload-file="handleFileUpload"
          @update:auto-sync-clipboard="autoSyncClipboard = $event"
          @copy-device-clipboard="copyDeviceClipboard"
        />
      </main>
      <LogcatPanel :serial="selectedSerial" :visible="showLogcat" @close="showLogcat = false" />
    </div>
  </div>
</template>

<style scoped>
.app-shell {
  height: 100vh;
  display: flex;
  flex-direction: column;
  background: #0b1120;
  color: #e2e8f0;
}

.topbar {
  background: #111827;
  border-bottom: 1px solid #1f2937;
  padding: 10px 16px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.brand {
  display: flex;
  align-items: center;
  gap: 8px;
}

.brand-dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: #22c55e;
  box-shadow: 0 0 8px #22c55e;
}

.brand h1 {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
}

.badge {
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 999px;
  background: #1e293b;
  border: 1px solid #334155;
  color: #94a3b8;
}

.badge.webcodecs {
  color: #4ade80;
  border-color: #166534;
}

.badge.mse {
  color: #fbbf24;
  border-color: #92400e;
}

.controls-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.inline-group {
  display: flex;
  align-items: center;
  gap: 4px;
}

.select-input,
.select-sm,
.text-input,
button {
  background: #1e293b;
  color: #e2e8f0;
  border: 1px solid #334155;
  border-radius: 7px;
  padding: 6px 10px;
  font-size: 12px;
}

.text-input {
  width: 138px;
}

button {
  cursor: pointer;
}

button:hover:not(:disabled) {
  background: #273549;
}

button:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.btn-start {
  background: #16a34a;
  border-color: #22c55e;
  color: #fff;
  font-weight: 600;
}

.btn-start:hover:not(:disabled) {
  background: #15803d;
}

.btn-stop {
  background: #dc2626;
  border-color: #ef4444;
  color: #fff;
  font-weight: 600;
}

.reconnect-toggle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  color: #cbd5e1;
  cursor: pointer;
}

.banner {
  background: #172554;
  color: #bfdbfe;
  padding: 6px 16px;
  font-size: 12px;
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.banner.err {
  background: #450a0a;
  color: #fecaca;
}

.banner-close {
  background: transparent;
  border: none;
  color: inherit;
  font-size: 16px;
  padding: 0 4px;
}

.main-column {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.workspace {
  flex: 1;
  min-height: 0;
  display: flex;
}
</style>

