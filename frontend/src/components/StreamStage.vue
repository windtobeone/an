<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { MSEDecoderAdapter } from '../decoders/mse'
import { canUseWebCodecs, type DecoderKind, type VideoDecoderAdapter } from '../decoders/types'
import { WebCodecsDecoderAdapter } from '../decoders/webcodecs'
import type { WSClientMessage } from '../types/protocol'
import { isPasteShortcut, mapKeyboardEvent, normalizePointerPosition } from '../utils/inputMapper'

const props = defineProps<{
  width: number
  height: number
  preferredDecoder: 'auto' | DecoderKind
  streamState: string
  statusMessage: string
}>()

const emit = defineEmits<{
  (e: 'control', msg: WSClientMessage): void
  (e: 'decoder-change', kind: DecoderKind): void
  (e: 'fps-update', fps: number): void
}>()

const stageWrapRef = ref<HTMLElement | null>(null)
const pasteCatcherRef = ref<HTMLTextAreaElement | null>(null)
const mediaHostRef = ref<HTMLElement | null>(null)
const decoderError = ref('')
const activePointerDown = ref(false)
const activeTouchId = ref<number | null>(null)

let adapter: VideoDecoderAdapter | null = null
let frameCounter = 0
let fpsTimer: number | null = null
let lastKeyframeReqMs = 0
let pasteFocusTimer: number | null = null
let lastConfigPayload: Uint8Array | null = null

function requestKeyframeThrottled() {
  const now = Date.now()
  if (now - lastKeyframeReqMs < 1500) return
  lastKeyframeReqMs = now
  emit('control', { type: 'action', name: 'reset_video' })
}

const effectiveDecoderKind = computed<DecoderKind>(() => {
  if (props.preferredDecoder === 'mse') return 'mse'
  if (props.preferredDecoder === 'webcodecs') {
    return canUseWebCodecs() ? 'webcodecs' : 'mse'
  }
  return canUseWebCodecs() ? 'webcodecs' : 'mse'
})

const aspectRatioStyle = computed(() => {
  if (props.width > 0 && props.height > 0) {
    return { aspectRatio: `${props.width} / ${props.height}` }
  }
  return { aspectRatio: '9 / 20' }
})

function setupDecoder() {
  const host = mediaHostRef.value
  if (!host) return

  if (adapter) {
    adapter.destroy()
    adapter = null
  }
  decoderError.value = ''

  const kind = effectiveDecoderKind.value
  const callbacks = {
    onFrameDecoded: () => {
      frameCounter++
    },
    onError: (msg: string) => {
      decoderError.value = msg
    },
    onRequestKeyframe: () => {
      requestKeyframeThrottled()
    }
  }

  adapter = kind === 'webcodecs' ? new WebCodecsDecoderAdapter(callbacks) : new MSEDecoderAdapter(callbacks)
  adapter.init(host, props.width || 1080, props.height || 2400)
  emit('decoder-change', kind)

  // Replay cached SPS/PPS and request a fresh IDR frame when switching decoders mid-stream.
  if (props.streamState === 'streaming' && lastConfigPayload) {
    adapter.feedPacket(true, false, 0, lastConfigPayload)
    lastKeyframeReqMs = Date.now()
    emit('control', { type: 'action', name: 'reset_video' })
  }
}

function feedVideoPacket(isConfig: boolean, isKeyFrame: boolean, ptsUs: number, payload: Uint8Array) {
  if (isConfig) {
    lastConfigPayload = new Uint8Array(payload)
  }
  adapter?.feedPacket(isConfig, isKeyFrame, ptsUs, payload)
}

function getMediaRect(): DOMRect | null {
  const host = mediaHostRef.value
  if (!host) return null
  const child = host.firstElementChild as HTMLElement | null
  return (child ?? host).getBoundingClientRect()
}

function onPointerDown(e: PointerEvent) {
  if (e.button !== 0 && e.pointerType === 'mouse') return
  const rect = getMediaRect()
  if (!rect) return

  stageWrapRef.value?.focus()
  ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
  activePointerDown.value = true
  activeTouchId.value = e.pointerId

  const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
  emit('control', { type: 'touch', action: 'down', x, y, buttons: 0 })
}

function onPointerMove(e: PointerEvent) {
  if (!activePointerDown.value || activeTouchId.value !== e.pointerId) return
  const rect = getMediaRect()
  if (!rect) return
  const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
  emit('control', { type: 'touch', action: 'move', x, y, buttons: 0 })
}

function onPointerUp(e: PointerEvent) {
  if (!activePointerDown.value || activeTouchId.value !== e.pointerId) return
  activePointerDown.value = false
  activeTouchId.value = null

  const rect = getMediaRect()
  if (!rect) return
  const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
  emit('control', { type: 'touch', action: 'up', x, y, buttons: 0 })
}

function onContextMenu(e: MouseEvent) {
  e.preventDefault()
  // Right click maps to Android Back
  emit('control', { type: 'action', name: 'back' })
}

function onWheel(e: WheelEvent) {
  e.preventDefault()
  const rect = getMediaRect()
  if (!rect) return
  const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
  const vscroll = e.deltaY === 0 ? 0 : e.deltaY > 0 ? -1.5 : 1.5
  const hscroll = e.deltaX === 0 ? 0 : e.deltaX > 0 ? -1.5 : 1.5
  emit('control', { type: 'scroll', x, y, hscroll, vscroll, buttons: 0 })
}

function restoreStageFocus() {
  if (pasteFocusTimer !== null) {
    clearTimeout(pasteFocusTimer)
    pasteFocusTimer = null
  }
  if (pasteCatcherRef.value) {
    pasteCatcherRef.value.value = ''
  }
  stageWrapRef.value?.focus({ preventScroll: true })
}

function onKeyDown(e: KeyboardEvent) {
  if (isPasteShortcut(e)) {
    // Move focus synchronously to hidden textarea without preventDefault so native `paste`
    // fires reliably on both HTTP and HTTPS without clipboard permission popups.
    if (pasteCatcherRef.value) {
      pasteCatcherRef.value.value = ''
      pasteCatcherRef.value.focus({ preventScroll: true })
      if (pasteFocusTimer !== null) clearTimeout(pasteFocusTimer)
      pasteFocusTimer = window.setTimeout(restoreStageFocus, 100)
    }
    return
  }

  const msg = mapKeyboardEvent(e, 'down')
  if (msg) {
    e.preventDefault()
    emit('control', msg)
  }
}

function onKeyUp(e: KeyboardEvent) {
  if (isPasteShortcut(e)) {
    restoreStageFocus()
    return
  }
  const msg = mapKeyboardEvent(e, 'up')
  if (msg) {
    e.preventDefault()
    emit('control', msg)
  }
}

function onPaste(e: ClipboardEvent) {
  const text = e.clipboardData?.getData('text/plain')
  e.preventDefault()
  e.stopPropagation()
  restoreStageFocus()
  if (text) {
    emit('control', { type: 'clipboard', text, paste: true })
    return
  }
  if (window.isSecureContext && navigator.clipboard?.readText) {
    void navigator.clipboard
      .readText()
      .then((clip) => {
        if (clip) {
          emit('control', { type: 'clipboard', text: clip, paste: true })
        }
      })
      .catch(() => {
        // ignore denied clipboard fallback
      })
  }
}

function onPasteCatcherInput() {
  const val = pasteCatcherRef.value?.value
  if (val) {
    emit('control', { type: 'clipboard', text: val, paste: true })
  }
  restoreStageFocus()
}

watch(
  () => props.streamState,
  (state, prev) => {
    if (state === 'connecting' && prev !== 'connecting') {
      lastConfigPayload = null
      setupDecoder()
    } else if (state === 'idle' || state === 'stopped' || state === 'error') {
      lastConfigPayload = null
    }
  }
)

watch(effectiveDecoderKind, () => {
  setupDecoder()
})

watch(
  () => [props.width, props.height] as const,
  ([w, h]) => {
    if (w > 0 && h > 0) {
      adapter?.resize(w, h)
    }
  }
)

onMounted(() => {
  setupDecoder()
  fpsTimer = window.setInterval(() => {
    emit('fps-update', frameCounter)
    frameCounter = 0
  }, 1000)
})

onBeforeUnmount(() => {
  if (fpsTimer !== null) {
    clearInterval(fpsTimer)
  }
  if (pasteFocusTimer !== null) {
    clearTimeout(pasteFocusTimer)
  }
  adapter?.destroy()
  adapter = null
})

defineExpose({ feedVideoPacket })
</script>

<template>
  <div
    ref="stageWrapRef"
    class="stage-wrapper"
    tabindex="0"
    @keydown="onKeyDown"
    @keyup="onKeyUp"
    @paste="onPaste"
  >
    <textarea
      ref="pasteCatcherRef"
      class="paste-catcher"
      tabindex="-1"
      aria-hidden="true"
      @paste="onPaste"
      @input="onPasteCatcherInput"
    ></textarea>
    <div
      class="phone-frame"
      :style="aspectRatioStyle"
      @pointerdown="onPointerDown"
      @pointermove="onPointerMove"
      @pointerup="onPointerUp"
      @pointercancel="onPointerUp"
      @contextmenu="onContextMenu"
      @wheel="onWheel"
    >
      <div ref="mediaHostRef" class="media-host"></div>

      <div v-if="streamState !== 'streaming'" class="stage-overlay">
        <div class="overlay-badge">
          <span class="pulse-dot" :class="streamState"></span>
          <span>{{ statusMessage || '选择设备并点击连接开始投屏' }}</span>
        </div>
        <p v-if="decoderError" class="overlay-error">解码器提示: {{ decoderError }}</p>
      </div>
    </div>
  </div>
</template>

<style scoped>
.stage-wrapper {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  outline: none;
  padding: 12px;
}

.paste-catcher {
  position: fixed;
  left: 0;
  top: 0;
  width: 2px;
  height: 2px;
  padding: 0;
  border: 0;
  opacity: 0;
  pointer-events: none;
  z-index: -1;
}

.phone-frame {
  position: relative;
  height: 100%;
  max-height: calc(100vh - 110px);
  max-width: 100%;
  background: #070a10;
  border-radius: 20px;
  border: 2px solid #263042;
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.55);
  overflow: hidden;
  touch-action: none;
  user-select: none;
  cursor: crosshair;
}

.media-host {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
}

.media-host :deep(.stream-surface) {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
}

.stage-overlay {
  position: absolute;
  inset: 0;
  background: rgba(10, 14, 22, 0.78);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 20px;
  text-align: center;
  pointer-events: none;
}

.overlay-badge {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 10px 16px;
  border-radius: 999px;
  background: rgba(30, 41, 59, 0.9);
  border: 1px solid #334155;
  color: #e2e8f0;
  font-size: 13px;
}

.pulse-dot {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  background: #64748b;
}

.pulse-dot.connecting {
  background: #f59e0b;
  animation: pulse 1s infinite;
}

.pulse-dot.error {
  background: #ef4444;
}

.overlay-error {
  color: #fca5a5;
  font-size: 12px;
  max-width: 320px;
}

@keyframes pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
}
</style>

