<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import DeviceToolbar from './components/DeviceToolbar.vue'
import LogcatPanel from './components/LogcatPanel.vue'
import LoginGate from './components/LoginGate.vue'
import StreamStage from './components/StreamStage.vue'
import { canUseWebCodecs, type DecoderKind } from './decoders/types'
import { fetchJSON } from './utils/http'
import {
  VALID_BIT_RATES,
  VALID_DECODERS,
  VALID_MAX_FPS,
  VALID_MAX_SIZES,
  defaultStreamPrefsForHost,
  getNextLowerQualityTier,
  isPrivateOrLocalHost,
  type QualityTier,
  type StreamPrefs
} from './utils/streamQuality'
import {
  WS_FLAG_CONFIG,
  WS_FLAG_KEYFRAME,
  type AdbDevice,
  type AuthStatusResponse,
  type HealthResponse,
  type ServerTextEvent,
  type WSClientMessage
} from './types/protocol'

const authChecked = ref(false)
const authRequired = ref(false)
const authenticated = ref(false)

const devices = ref<AdbDevice[]>([])
const selectedSerial = ref('')
const wirelessAddr = ref('')
const health = ref<HealthResponse | null>(null)
const notice = ref('')
const errorMsg = ref('')

const isLanAccess = isPrivateOrLocalHost(window.location.hostname)

function readStreamPrefs(): StreamPrefs {
  const defaults = defaultStreamPrefsForHost(window.location.hostname)
  try {
    const raw = localStorage.getItem('awd-stream-prefs')
    if (!raw) return defaults
    const parsed = JSON.parse(raw) as Partial<StreamPrefs>
    return {
      maxSize: VALID_MAX_SIZES.has(Number(parsed.maxSize)) ? Number(parsed.maxSize) : defaults.maxSize,
      bitRate: VALID_BIT_RATES.has(Number(parsed.bitRate)) ? Number(parsed.bitRate) : defaults.bitRate,
      maxFps: VALID_MAX_FPS.has(Number(parsed.maxFps)) ? Number(parsed.maxFps) : defaults.maxFps,
      preferredDecoder:
        parsed.preferredDecoder && VALID_DECODERS.has(parsed.preferredDecoder)
          ? parsed.preferredDecoder
          : defaults.preferredDecoder,
      autoDowngrade:
        typeof parsed.autoDowngrade === 'boolean' ? parsed.autoDowngrade : defaults.autoDowngrade
    }
  } catch {
    return defaults
  }
}

function saveStreamPrefs(prefs: StreamPrefs) {
  try {
    localStorage.setItem('awd-stream-prefs', JSON.stringify(prefs))
  } catch {
    // Ignore storage errors in restricted browser modes
  }
}

const initialPrefs = readStreamPrefs()
let savedManualPrefs: StreamPrefs = { ...initialPrefs }
const maxSize = ref(initialPrefs.maxSize)
const bitRate = ref(initialPrefs.bitRate)
const maxFps = ref(initialPrefs.maxFps)
const preferredDecoder = ref<'auto' | DecoderKind>(initialPrefs.preferredDecoder)
const autoDowngrade = ref(initialPrefs.autoDowngrade)
const suggestedTier = ref<QualityTier | null>(null)

const AUTO_DOWNGRADE_COOLDOWN_MS = 60_000
let lastAutoDowngradeMs = 0
let congestionBannerDismissUntilMs = 0
let decoderBackpressureTimes: number[] = []

function persistManualPrefs() {
  savedManualPrefs = {
    maxSize: maxSize.value,
    bitRate: bitRate.value,
    maxFps: maxFps.value,
    preferredDecoder: preferredDecoder.value,
    autoDowngrade: autoDowngrade.value
  }
  saveStreamPrefs(savedManualPrefs)
}

watch([preferredDecoder, autoDowngrade], ([dec, autoDg]) => {
  savedManualPrefs = {
    ...savedManualPrefs,
    preferredDecoder: dec,
    autoDowngrade: autoDg
  }
  saveStreamPrefs(savedManualPrefs)
})
const activeDecoder = ref<DecoderKind>('webcodecs')
const webCodecsSupported = canUseWebCodecs()
const deviceClipboard = ref('')
const autoSyncClipboard = ref(window.isSecureContext)
const uploading = ref(false)
const showLogcat = ref(false)
const showSettings = ref(false)
const showTools = ref(false)
function readStoredTheme(): 'light' | 'dark' {
  try {
    return localStorage.getItem('awd-theme') === 'dark' ? 'dark' : 'light'
  } catch {
    return 'light'
  }
}

function saveStoredTheme(t: 'light' | 'dark') {
  try {
    localStorage.setItem('awd-theme', t)
  } catch {
    // Ignore storage errors in restricted browser modes
  }
}

const theme = ref<'light' | 'dark'>(readStoredTheme())

function applyTheme(t: 'light' | 'dark') {
  document.documentElement.setAttribute('data-theme', t)
  saveStoredTheme(t)
}

function toggleTheme() {
  theme.value = theme.value === 'light' ? 'dark' : 'light'
}

watch(theme, (t) => applyTheme(t), { immediate: true })

const streamState = ref<'idle' | 'connecting' | 'streaming' | 'stopped' | 'error'>('idle')
const statusMessage = ref('请选择设备并开始投屏')
const deviceName = ref('')
const width = ref(0)
const height = ref(0)
const fps = ref(0)
const autoReconnect = ref(true)
const isReconnecting = ref(false)

const stageRef = ref<InstanceType<typeof StreamStage> | null>(null)
const settingsWrapRef = ref<HTMLElement | null>(null)
let ws: WebSocket | null = null
let manualStop = false
let reconnectAttempts = 0
let reconnectTimer: number | null = null
let noticeTimer: number | null = null
let refreshSeq = 0

const isStreaming = computed(() => streamState.value === 'streaming' || streamState.value === 'connecting')
const selectedDevice = computed(() => devices.value.find((d) => d.serial === selectedSerial.value) ?? null)

watch(selectedSerial, (next, prev) => {
  if (!prev || next === prev) return
  const wasActive = isStreaming.value || isReconnecting.value
  deviceClipboard.value = ''
  if (wasActive) {
    stopStream()
    const targetReady = devices.value.some((d) => d.serial === next && d.state === 'device')
    if (next && targetReady) {
      startStream()
    }
  }
})

watch(notice, (val) => {
  if (noticeTimer !== null) {
    clearTimeout(noticeTimer)
    noticeTimer = null
  }
  if (val) {
    noticeTimer = window.setTimeout(() => {
      notice.value = ''
      noticeTimer = null
    }, 3500)
  }
})

function clearSessionState() {
  stopStream()
  showLogcat.value = false
  showSettings.value = false
  showTools.value = false
  devices.value = []
  selectedSerial.value = ''
  deviceName.value = ''
  deviceClipboard.value = ''
  wirelessAddr.value = ''
  notice.value = ''
  errorMsg.value = ''
}

function handleUnauthorized() {
  clearSessionState()
  authRequired.value = true
  authenticated.value = false
}

async function checkAuthStatus() {
  try {
    const { ok, data } = await fetchJSON<AuthStatusResponse>('/api/auth/status')
    if (ok && data) {
      authRequired.value = data.authRequired
      authenticated.value = data.authenticated
    }
  } catch {
    // Keep conservative default on network error
  } finally {
    authChecked.value = true
  }
}

async function onAuthenticated() {
  authenticated.value = true
  await Promise.all([fetchHealth(), refreshDevices()])
}

async function logout() {
  try {
    await fetch('/api/auth/logout', { method: 'POST' })
  } catch {
    // clear client state regardless of network failure
  }
  handleUnauthorized()
}

async function fetchHealth() {
  try {
    const { data } = await fetchJSON<HealthResponse>('/api/health')
    if (data) {
      health.value = data
    }
  } catch {
    // ignore transient health error
  }
}

async function refreshDevices(opts?: { silent?: boolean; preserveSelection?: boolean }) {
  const seq = ++refreshSeq
  if (!opts?.silent) {
    errorMsg.value = ''
  }
  try {
    const { status, ok, data, errorText } = await fetchJSON<{ devices?: AdbDevice[]; error?: string }>('/api/devices')
    if (seq !== refreshSeq) return
    if (status === 401) {
      handleUnauthorized()
      return
    }
    if (!ok) {
      throw new Error(errorText || '获取设备列表失败')
    }
    devices.value = data?.devices ?? []
    if (
      !opts?.preserveSelection &&
      devices.value.length > 0 &&
      !devices.value.some((d) => d.serial === selectedSerial.value)
    ) {
      const ready = devices.value.find((d) => d.state === 'device')
      selectedSerial.value = (ready ?? devices.value[0]).serial
    }
  } catch (err) {
    if (seq !== refreshSeq) return
    if (!opts?.silent) {
      errorMsg.value = err instanceof Error ? err.message : String(err)
    }
  }
}

async function connectWireless() {
  const addr = wirelessAddr.value.trim()
  if (!addr) return
  errorMsg.value = ''
  notice.value = ''
  try {
    const { status, ok, data, errorText } = await fetchJSON<{ message?: string; error?: string }>(
      '/api/devices/connect',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ address: addr })
      }
    )
    if (status === 401) {
      handleUnauthorized()
      return
    }
    if (!ok) {
      throw new Error(errorText || '无线连接失败')
    }
    notice.value = data?.message || `已连接 ${addr}`
    await refreshDevices()
    selectedSerial.value = addr
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  }
}

async function disconnectWireless(target?: string) {
  const addr = (target ?? selectedDevice.value?.serial ?? wirelessAddr.value).trim()
  if (!addr) return
  errorMsg.value = ''
  notice.value = ''
  try {
    const { status, ok, data, errorText } = await fetchJSON<{ message?: string; error?: string }>(
      '/api/devices/disconnect',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ address: addr })
      }
    )
    if (status === 401) {
      handleUnauthorized()
      return
    }
    if (!ok) {
      throw new Error(errorText || '断开无线设备失败')
    }
    if (selectedSerial.value === addr) {
      stopStream()
      selectedSerial.value = ''
    }
    notice.value = data?.message || `已断开 ${addr}`
    await refreshDevices()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  }
}

async function enableTCPIP() {
  if (!selectedSerial.value) return
  errorMsg.value = ''
  notice.value = ''
  try {
    const { status, ok, data, errorText } = await fetchJSON<{ ip?: string; port?: number; error?: string }>(
      `/api/devices/${encodeURIComponent(selectedSerial.value)}/tcpip`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ port: 5555 })
      }
    )
    if (status === 401) {
      handleUnauthorized()
      return
    }
    if (!ok) {
      throw new Error(errorText || '开启 TCP/IP 调试失败')
    }
    if (data?.ip) {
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
    await refreshDevices({ silent: true, preserveSelection: true })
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
      let msg: ServerTextEvent
      try {
        msg = JSON.parse(ev.data) as ServerTextEvent
      } catch {
        return
      }
      if (msg.type === 'session') {
        deviceName.value = msg.deviceName
        width.value = msg.width
        height.value = msg.height
        stageRef.value?.onSessionResize(msg.width, msg.height)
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
      } else if (msg.type === 'congestion') {
        handleNetworkCongestion()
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
  suggestedTier.value = null
  decoderBackpressureTimes = []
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

function onManualStreamConfigChange() {
  suggestedTier.value = null
  decoderBackpressureTimes = []
  persistManualPrefs()
  applyStreamConfig()
}

function applyQualityTier(tier: QualityTier, persist: boolean) {
  maxSize.value = tier.maxSize
  bitRate.value = tier.bitRate
  maxFps.value = tier.maxFps
  suggestedTier.value = null
  decoderBackpressureTimes = []
  if (persist) {
    persistManualPrefs()
  }
  applyStreamConfig()
}

function dismissCongestionBanner() {
  suggestedTier.value = null
  congestionBannerDismissUntilMs = Date.now() + AUTO_DOWNGRADE_COOLDOWN_MS
}

function handleNetworkCongestion() {
  if (streamState.value !== 'streaming') return
  const nextTier = getNextLowerQualityTier({
    maxSize: maxSize.value,
    bitRate: bitRate.value,
    maxFps: maxFps.value
  })
  if (!nextTier) {
    suggestedTier.value = null
    return
  }

  const now = Date.now()
  if (autoDowngrade.value && now - lastAutoDowngradeMs >= AUTO_DOWNGRADE_COOLDOWN_MS) {
    lastAutoDowngradeMs = now
    applyQualityTier(nextTier, false)
    notice.value = `检测到网络持续拥塞，已自动切换至 ${nextTier.label}（60 秒冷却）`
    return
  }

  if (now >= congestionBannerDismissUntilMs) {
    suggestedTier.value = nextTier
  }
}

function onDecoderBackpressure() {
  if (streamState.value !== 'streaming') return
  const now = Date.now()
  decoderBackpressureTimes.push(now)
  decoderBackpressureTimes = decoderBackpressureTimes.filter((t) => now - t <= 10_000)
  if (decoderBackpressureTimes.length >= 3) {
    decoderBackpressureTimes = []
    handleNetworkCongestion()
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
    const { status, ok, data, errorText } = await fetchJSON<{ output?: string; remotePath?: string; error?: string }>(
      `/api/devices/${encodeURIComponent(selectedSerial.value)}/${endpoint}`,
      {
        method: 'POST',
        body: form
      }
    )
    if (status === 401) {
      handleUnauthorized()
      return
    }
    if (!ok) {
      throw new Error(errorText || '文件操作失败')
    }
    notice.value = isApk
      ? `APK 安装完成 (${file.name}): ${data?.output || 'Success'}`
      : `文件已推送到 ${data?.remotePath}`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  } finally {
    uploading.value = false
  }
}

function onDocumentClick(e: MouseEvent) {
  if (!showSettings.value) return
  const target = e.target as Node | null
  if (settingsWrapRef.value && target && !settingsWrapRef.value.contains(target)) {
    showSettings.value = false
  }
}

onMounted(async () => {
  document.addEventListener('click', onDocumentClick)
  await checkAuthStatus()
  if (!authRequired.value || authenticated.value) {
    await Promise.all([fetchHealth(), refreshDevices()])
  } else {
    await fetchHealth()
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  if (noticeTimer !== null) {
    clearTimeout(noticeTimer)
  }
  stopStream()
})
</script>

<template>
  <LoginGate v-if="authChecked && authRequired && !authenticated" @authenticated="onAuthenticated" />
  <div v-else class="app-shell">
    <header class="topbar">
      <div class="brand">
        <span class="brand-dot" :class="{ active: streamState === 'streaming' }"></span>
        <h1>Android Web Debugger</h1>
        <span v-if="health" class="badge">scrcpy {{ health.scrcpyVersion }}</span>
        <span class="badge" :class="activeDecoder">{{ activeDecoder.toUpperCase() }}</span>
        <span v-if="width > 0" class="badge">{{ width }}×{{ height }} · {{ fps }} FPS</span>
      </div>

      <div class="controls-row">
        <div class="primary-controls">
          <span class="brand-dot mobile-dot" :class="{ active: streamState === 'streaming' }"></span>
          <select v-model="selectedSerial" class="select-input" title="选择 Android 设备">
            <option value="" disabled>选择 Android 设备</option>
            <option v-for="d in devices" :key="d.serial" :value="d.serial">
              {{ d.model || d.serial }} ({{ d.serial }}) [{{ d.state }}]
            </option>
          </select>
          <button class="btn-refresh" @click="refreshDevices()" title="刷新设备列表">刷新</button>
          <button
            v-if="!isStreaming && !isReconnecting"
            class="btn-start mobile-only"
            :disabled="!selectedSerial"
            @click="startStream"
          >
            开始
          </button>
          <button v-else class="btn-stop mobile-only" @click="stopStream">
            {{ isReconnecting ? '取消' : '停止' }}
          </button>
        </div>

        <div class="secondary-controls">
          <div ref="settingsWrapRef" class="settings-wrap">
            <button
              :class="{ 'btn-active': showSettings }"
              @click.stop="showSettings = !showSettings; showTools = false"
              title="无线 ADB 与画面参数设置"
            >
              <span class="desktop-label">⚙ 连接与画质 ({{ maxSize }}p)</span>
              <span class="mobile-label">⚙ 设置</span>
            </button>

            <div v-if="showSettings" class="settings-popover" @click.stop>
              <div class="popover-section">
                <div class="popover-title">无线 ADB 连接</div>
                <div class="inline-group">
                  <input
                    v-model="wirelessAddr"
                    class="text-input"
                    placeholder="192.168.x.x:5555"
                    @keydown.enter="connectWireless"
                  />
                  <button @click="connectWireless">连接</button>
                </div>
                <button
                  v-if="selectedDevice && selectedDevice.transport === 'usb' && selectedDevice.state === 'device'"
                  class="full-btn"
                  @click="enableTCPIP"
                >
                  将当前 USB 设备切为无线 5555
                </button>
                <button
                  v-if="selectedDevice && selectedDevice.transport === 'tcp'"
                  class="full-btn btn-danger-outline"
                  @click="disconnectWireless(selectedDevice.serial)"
                >
                  断开当前无线设备 ({{ selectedDevice.serial }})
                </button>
              </div>

              <div class="popover-section">
                <div class="popover-title">
                  视频流与解码设置（{{ isLanAccess ? '内网直连' : '公网入口' }}独立记忆）
                </div>
                <div class="grid-2">
                  <label class="field">
                    <span>分辨率上限</span>
                    <select v-model.number="maxSize" @change="onManualStreamConfigChange">
                      <option :value="540">540p (极速)</option>
                      <option :value="720">720p</option>
                      <option :value="1080">1080p</option>
                      <option :value="1440">1440p</option>
                    </select>
                  </label>
                  <label class="field">
                    <span>视频码率</span>
                    <select v-model.number="bitRate" @change="onManualStreamConfigChange">
                      <option :value="500000">500 Kbps (极速)</option>
                      <option :value="1000000">1 Mbps (公网省流)</option>
                      <option :value="2000000">2 Mbps</option>
                      <option :value="4000000">4 Mbps</option>
                      <option :value="8000000">8 Mbps</option>
                    </select>
                  </label>
                  <label class="field">
                    <span>最大帧率</span>
                    <select v-model.number="maxFps" @change="onManualStreamConfigChange">
                      <option :value="20">20 FPS</option>
                      <option :value="30">30 FPS</option>
                      <option :value="60">60 FPS</option>
                    </select>
                  </label>
                  <label class="field">
                    <span>视频解码器</span>
                    <select v-model="preferredDecoder">
                      <option value="auto">自动解码</option>
                      <option value="webcodecs" :disabled="!webCodecsSupported">
                        {{ webCodecsSupported ? 'WebCodecs' : 'WebCodecs (需HTTPS)' }}
                      </option>
                      <option value="mse">MSE (HTTP)</option>
                    </select>
                  </label>
                </div>
                <label class="reconnect-toggle">
                  <input v-model="autoDowngrade" type="checkbox" />
                  <span>持续卡顿自动降档（60 秒冷却，只降不升）</span>
                </label>
                <label class="reconnect-toggle">
                  <input v-model="autoReconnect" type="checkbox" />
                  <span>USB 插拔或断线后自动重连</span>
                </label>
              </div>
            </div>
          </div>

          <button
            class="mobile-only"
            :class="{ 'btn-active': showTools }"
            @click="showTools = !showTools; showSettings = false"
            title="文本发送、剪贴板与 APK 推送工具"
          >
            🧰 工具
          </button>

          <button
            :disabled="!selectedSerial"
            :class="{ 'btn-active': showLogcat }"
            @click="showLogcat = !showLogcat; showTools = false"
            title="展开/收起实时 Logcat 面板"
          >
            <span class="desktop-label">{{ showLogcat ? '收起 Logcat' : '实时 Logcat' }}</span>
            <span class="mobile-label">日志</span>
          </button>

          <button
            @click="toggleTheme"
            :title="theme === 'light' ? '切换为柔和深色主题' : '切换为明亮浅色主题'"
          >
            <span class="desktop-label">{{ theme === 'light' ? '🌙 深色' : '☀ 浅色' }}</span>
            <span class="mobile-label">{{ theme === 'light' ? '🌙' : '☀' }}</span>
          </button>

          <button
            v-if="authRequired && authenticated"
            @click="logout"
            title="退出登录并清除会话 Cookie"
          >
            退出
          </button>

          <span v-if="width > 0" class="badge mobile-meta-badge">{{ fps }} FPS</span>
          <span v-else class="badge mobile-meta-badge" :class="activeDecoder">{{ activeDecoder.toUpperCase() }}</span>

          <button
            v-if="!isStreaming && !isReconnecting"
            class="btn-start desktop-only"
            :disabled="!selectedSerial"
            @click="startStream"
          >
            开始投屏
          </button>
          <button v-else class="btn-stop desktop-only" @click="stopStream">
            {{ isReconnecting ? '取消重连' : '停止投屏' }}
          </button>
        </div>
      </div>
    </header>

    <div v-if="errorMsg || notice" class="toast" :class="{ err: !!errorMsg }">
      <span>{{ errorMsg || notice }}</span>
      <button class="toast-close" @click="errorMsg = ''; notice = ''">×</button>
    </div>

    <div class="main-column">
      <div v-if="suggestedTier && streamState === 'streaming'" class="congestion-bar">
        <span>⚠ 当前网络持续较慢，建议降画质减少卡顿：</span>
        <div class="congestion-actions">
          <button class="btn-downgrade" @click="applyQualityTier(suggestedTier, true)">
            切换至 {{ suggestedTier.label }}
          </button>
          <button class="btn-dismiss" @click="dismissCongestionBanner">忽略</button>
        </div>
      </div>
      <main class="workspace">
        <StreamStage
          ref="stageRef"
          :serial="selectedSerial"
          :width="width"
          :height="height"
          :preferred-decoder="preferredDecoder"
          :stream-state="streamState"
          :status-message="statusMessage"
          :is-reconnecting="isReconnecting"
          @control="sendControl"
          @decoder-change="activeDecoder = $event"
          @fps-update="fps = $event"
          @file-drop="handleFileUpload"
          @start-stream="startStream"
          @decoder-backpressure="onDecoderBackpressure"
        />
        <DeviceToolbar
          :serial="selectedSerial"
          :connected="streamState === 'streaming'"
          :device-clipboard="deviceClipboard"
          :auto-sync-clipboard="autoSyncClipboard"
          :uploading="uploading"
          :mobile-open="showTools"
          @control="sendControl"
          @upload-file="handleFileUpload"
          @update:auto-sync-clipboard="autoSyncClipboard = $event"
          @copy-device-clipboard="copyDeviceClipboard"
          @close="showTools = false"
        />
      </main>
      <LogcatPanel :serial="selectedSerial" :visible="showLogcat" @close="showLogcat = false" />
    </div>
  </div>
</template>

<style scoped>
.app-shell {
  height: 100vh;
  height: 100dvh;
  width: 100%;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background: var(--bg-app);
  color: var(--text-primary);
}

.topbar {
  background: var(--bg-surface);
  border-bottom: 1px solid var(--border-subtle);
  padding: 8px 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-shrink: 0;
  z-index: 30;
}

.brand {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.brand-dot {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  background: var(--text-muted);
  flex-shrink: 0;
}

.brand-dot.active {
  background: #22c55e;
  box-shadow: 0 0 8px #22c55e;
}

.brand h1 {
  margin: 0;
  font-size: 14.5px;
  font-weight: 600;
  white-space: nowrap;
}

.badge {
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--badge-bg);
  border: 1px solid var(--border-subtle);
  color: var(--badge-text);
  white-space: nowrap;
}

.badge.webcodecs {
  background: var(--badge-wc-bg);
  color: var(--badge-wc-text);
  border-color: var(--badge-wc-border);
}

.badge.mse {
  background: var(--badge-mse-bg);
  color: var(--badge-mse-text);
  border-color: var(--badge-mse-border);
}

.controls-row,
.primary-controls,
.secondary-controls {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.mobile-only,
.mobile-dot,
.mobile-label,
.mobile-meta-badge {
  display: none;
}

.select-input {
  max-width: 240px;
  text-overflow: ellipsis;
}

.select-input,
.text-input,
button,
select {
  background: var(--bg-btn);
  color: var(--text-primary);
  border: 1px solid var(--border-strong);
  border-radius: 7px;
  padding: 6px 10px;
  font-size: 12px;
}

.text-input {
  background: var(--bg-input);
  flex: 1;
  min-width: 0;
}

button {
  cursor: pointer;
  white-space: nowrap;
}

button:hover:not(:disabled) {
  background: var(--bg-btn-hover);
}

button:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.btn-active {
  background: #2563eb;
  border-color: #3b82f6;
  color: #fff;
}

.btn-active:hover:not(:disabled) {
  background: #1d4ed8;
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

.btn-stop:hover:not(:disabled) {
  background: #b91c1c;
}

.btn-danger-outline {
  border-color: rgba(239, 68, 68, 0.55);
  color: var(--log-err);
}

.btn-danger-outline:hover:not(:disabled) {
  background: rgba(239, 68, 68, 0.12);
}

.settings-wrap {
  position: relative;
}

.settings-popover {
  position: absolute;
  top: calc(100% + 8px);
  right: 0;
  width: 310px;
  background: var(--bg-popover);
  border: 1px solid var(--border-strong);
  border-radius: 12px;
  padding: 14px;
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  gap: 14px;
  z-index: 60;
}

.popover-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.popover-title {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-muted);
}

.inline-group {
  display: flex;
  gap: 6px;
}

.full-btn {
  width: 100%;
}

.grid-2 {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 8px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 11px;
  color: var(--text-muted);
}

.reconnect-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-secondary);
  cursor: pointer;
}

.toast {
  position: fixed;
  top: 56px;
  right: 20px;
  z-index: 70;
  max-width: 440px;
  background: var(--toast-bg);
  border: 1px solid var(--toast-border);
  color: var(--toast-text);
  padding: 8px 12px;
  border-radius: 9px;
  font-size: 12px;
  display: flex;
  align-items: center;
  gap: 10px;
  box-shadow: var(--shadow-card);
}

.toast.err {
  background: var(--toast-err-bg);
  border-color: var(--toast-err-border);
  color: var(--toast-err-text);
}

.toast-close {
  background: transparent;
  border: none;
  color: inherit;
  font-size: 16px;
  padding: 0 2px;
  line-height: 1;
}

.main-column {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.workspace {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  position: relative;
}

.congestion-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 6px 14px;
  background: var(--badge-mse-bg);
  border-bottom: 1px solid var(--badge-mse-border);
  color: var(--badge-mse-text);
  font-size: 12px;
  flex-shrink: 0;
}

.congestion-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.btn-downgrade {
  background: #d97706;
  border-color: #f59e0b;
  color: #fff;
  font-weight: 600;
  padding: 4px 10px;
}

.btn-downgrade:hover:not(:disabled) {
  background: #b45309;
}

.btn-dismiss {
  background: transparent;
  border-color: var(--badge-mse-border);
  color: inherit;
  padding: 4px 8px;
}

@media (max-width: 900px) {
  .topbar {
    flex-direction: column;
    align-items: stretch;
    gap: 6px;
    padding: 8px 10px;
  }

  .brand,
  .desktop-only,
  .desktop-label {
    display: none;
  }

  .mobile-only,
  .mobile-dot,
  .mobile-label,
  .mobile-meta-badge {
    display: inline-flex;
    align-items: center;
  }

  .controls-row {
    flex-direction: column;
    align-items: stretch;
    gap: 6px;
    width: 100%;
  }

  .primary-controls {
    width: 100%;
    gap: 6px;
  }

  .primary-controls .select-input {
    flex: 1;
    min-width: 0;
    max-width: none;
    height: 34px;
    font-size: 13px;
  }

  .primary-controls button {
    height: 34px;
    padding: 0 11px;
    font-size: 13px;
  }

  .secondary-controls {
    width: 100%;
    gap: 6px;
    overflow-x: auto;
    scrollbar-width: none;
  }

  .secondary-controls::-webkit-scrollbar {
    display: none;
  }

  .secondary-controls button {
    height: 30px;
    padding: 0 9px;
    font-size: 12px;
    flex-shrink: 0;
  }

  .mobile-meta-badge {
    margin-left: auto;
    flex-shrink: 0;
  }

  .settings-popover {
    position: fixed;
    top: 86px;
    left: 10px;
    right: 10px;
    width: auto;
    max-height: calc(100dvh - 102px);
    overflow-y: auto;
  }

  .settings-popover input,
  .settings-popover select {
    font-size: 16px;
  }

  .toast {
    top: auto;
    bottom: calc(68px + env(safe-area-inset-bottom, 0px));
    left: 12px;
    right: 12px;
    max-width: none;
  }
}
</style>
