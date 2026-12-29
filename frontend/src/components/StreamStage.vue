<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import DeviceDock from './DeviceDock.vue'
import { MSEDecoderAdapter } from '../decoders/mse'
import { canUseWebCodecs, type DecoderKind, type VideoDecoderAdapter } from '../decoders/types'
import { WebCodecsDecoderAdapter } from '../decoders/webcodecs'
import type { WSClientMessage } from '../types/protocol'
import { isPasteShortcut, mapKeyboardEvent, normalizePointerPosition } from '../utils/inputMapper'

const props = defineProps<{
  serial: string
  width: number
  height: number
  preferredDecoder: 'auto' | DecoderKind
  streamState: string
  statusMessage: string
  isReconnecting: boolean
}>()

const emit = defineEmits<{
  (e: 'control', msg: WSClientMessage): void
  (e: 'decoder-change', kind: DecoderKind): void
  (e: 'fps-update', fps: number): void
  (e: 'file-drop', file: File): void
  (e: 'start-stream'): void
  (e: 'decoder-backpressure'): void
}>()

const stageWrapRef = ref<HTMLElement | null>(null)
const dockWrapRef = ref<HTMLElement | null>(null)
const pasteCatcherRef = ref<HTMLTextAreaElement | null>(null)
const mediaHostRef = ref<HTMLElement | null>(null)
const decoderError = ref('')
const activePointerDown = ref(false)
const activeTouchId = ref<number | null>(null)
const isPinching = ref(false)
const pinchPoint = ref<{ x: number; y: number } | null>(null)
const isDraggingFile = ref(false)
const stageAvailSize = ref<{ w: number; h: number }>({ w: 0, h: 0 })

let dragDepth = 0
let wheelPinching = false
const wheelPinchTimers: number[] = []
let lastPointerPos = { x: 0.5, y: 0.5 }
let lastPointerType = 'mouse'

interface ActiveTouchState {
  slot: number
  scrcpyId: number
  x: number
  y: number
}

const activeTouches = new Map<number, ActiveTouchState>()

const POINTER_PRIMARY = -2
const POINTER_VIRTUAL = -3
const MAX_MULTI_TOUCH_SLOTS = 10

let adapter: VideoDecoderAdapter | null = null
let resizeObserver: ResizeObserver | null = null
let frameCounter = 0
let fpsTimer: number | null = null
let lastKeyframeReqMs = 0
let pasteFocusTimer: number | null = null
let lastConfigPayload: Uint8Array | null = null

function requestKeyframeThrottled() {
  emit('decoder-backpressure')
  const now = Date.now()
  if (now - lastKeyframeReqMs < 3000) return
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

function updateStageAvailSize() {
  const wrap = stageWrapRef.value
  if (!wrap) return
  const style = window.getComputedStyle(wrap)
  const padX = (parseFloat(style.paddingLeft) || 0) + (parseFloat(style.paddingRight) || 0)
  const padY = (parseFloat(style.paddingTop) || 0) + (parseFloat(style.paddingBottom) || 0)
  const gap = parseFloat(style.gap) || 12
  const isColumn = style.flexDirection === 'column'

  let availW = wrap.clientWidth - padX
  let availH = wrap.clientHeight - padY

  const dock = dockWrapRef.value
  if (dock) {
    if (isColumn) {
      availH -= dock.offsetHeight + gap
    } else {
      availW -= dock.offsetWidth + gap
    }
  }

  stageAvailSize.value = {
    w: Math.max(0, Math.floor(availW)),
    h: Math.max(0, Math.floor(availH))
  }
}

const phoneFrameStyle = computed(() => {
  const ratio = props.width > 0 && props.height > 0 ? props.width / props.height : 9 / 20
  const { w: availW, h: availH } = stageAvailSize.value
  if (availW > 40 && availH > 40) {
    const availRatio = availW / availH
    if (availRatio > ratio) {
      const h = Math.floor(availH)
      const w = Math.max(1, Math.floor(h * ratio))
      return { width: `${w}px`, height: `${h}px` }
    }
    const w = Math.floor(availW)
    const h = Math.max(1, Math.floor(w / ratio))
    return { width: `${w}px`, height: `${h}px` }
  }
  return { aspectRatio: `${props.width || 9} / ${props.height || 20}` }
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

function onSessionResize(w: number, h: number) {
  if (w > 0 && h > 0) {
    adapter?.resize(w, h)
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

function emitPinchTouch(action: 'down' | 'move' | 'up', x: number, y: number) {
  emit('control', { type: 'touch', action, x, y, pointerId: POINTER_PRIMARY, buttons: 0 })
  emit('control', {
    type: 'touch',
    action,
    x: 1 - x,
    y: 1 - y,
    pointerId: POINTER_VIRTUAL,
    buttons: 0
  })
}

function allocateTouchSlot(): number {
  const used = new Set<number>()
  for (const t of activeTouches.values()) {
    used.add(t.slot)
  }
  for (let i = 0; i < MAX_MULTI_TOUCH_SLOTS; i++) {
    if (!used.has(i)) return i
  }
  return -1
}

function onPointerDown(e: PointerEvent) {
  lastPointerType = e.pointerType || 'mouse'
  if (e.pointerType === 'mouse' && e.button !== 0) return
  const rect = getMediaRect()
  if (!rect) return

  stageWrapRef.value?.focus({ preventScroll: true })
  try {
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
  } catch {
    // Ignore pointer capture rejection on transient touch events
  }

  const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
  lastPointerPos = { x, y }

  // Mobile / tablet touch & pen: native multi-touch passthrough (up to 10 simultaneous fingers).
  if (e.pointerType !== 'mouse') {
    const slot = allocateTouchSlot()
    if (slot < 0) return
    const scrcpyId = slot === 0 ? POINTER_PRIMARY : slot
    activeTouches.set(e.pointerId, { slot, scrcpyId, x, y })
    emit('control', { type: 'touch', action: 'down', x, y, pointerId: scrcpyId, buttons: 0 })
    return
  }

  activePointerDown.value = true
  activeTouchId.value = e.pointerId

  if (e.ctrlKey || e.altKey) {
    isPinching.value = true
    pinchPoint.value = { x, y }
    emitPinchTouch('down', x, y)
  } else {
    isPinching.value = false
    pinchPoint.value = null
    emit('control', { type: 'touch', action: 'down', x, y, pointerId: POINTER_PRIMARY, buttons: 0 })
  }
}

function onPointerMove(e: PointerEvent) {
  const rect = getMediaRect()
  if (!rect) return

  if (e.pointerType !== 'mouse') {
    const entry = activeTouches.get(e.pointerId)
    if (!entry) return
    const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
    entry.x = x
    entry.y = y
    emit('control', { type: 'touch', action: 'move', x, y, pointerId: entry.scrcpyId, buttons: 0 })
    return
  }

  if (!activePointerDown.value || activeTouchId.value !== e.pointerId) return
  const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
  lastPointerPos = { x, y }
  if (isPinching.value) {
    pinchPoint.value = { x, y }
    emitPinchTouch('move', x, y)
  } else {
    emit('control', { type: 'touch', action: 'move', x, y, pointerId: POINTER_PRIMARY, buttons: 0 })
  }
}

function onPointerUp(e: PointerEvent) {
  if (e.pointerType !== 'mouse') {
    const entry = activeTouches.get(e.pointerId)
    if (!entry) return
    activeTouches.delete(e.pointerId)
    const rect = getMediaRect()
    const pos = rect ? normalizePointerPosition(e.clientX, e.clientY, rect) : { x: entry.x, y: entry.y }
    emit('control', { type: 'touch', action: 'up', x: pos.x, y: pos.y, pointerId: entry.scrcpyId, buttons: 0 })
    return
  }

  if (!activePointerDown.value || activeTouchId.value !== e.pointerId) return
  activePointerDown.value = false
  activeTouchId.value = null

  const rect = getMediaRect()
  if (!rect) {
    isPinching.value = false
    pinchPoint.value = null
    return
  }
  const { x, y } = normalizePointerPosition(e.clientX, e.clientY, rect)
  if (isPinching.value) {
    emitPinchTouch('up', x, y)
    isPinching.value = false
    pinchPoint.value = null
  } else {
    emit('control', { type: 'touch', action: 'up', x, y, pointerId: POINTER_PRIMARY, buttons: 0 })
  }
}

function onLostPointerCapture(e: PointerEvent) {
  if (e.pointerType !== 'mouse') {
    const entry = activeTouches.get(e.pointerId)
    if (entry) {
      activeTouches.delete(e.pointerId)
      emit('control', { type: 'touch', action: 'up', x: entry.x, y: entry.y, pointerId: entry.scrcpyId, buttons: 0 })
    }
    return
  }
  releaseStuckPointer()
}

function releaseStuckPointer() {
  if (activeTouches.size > 0) {
    for (const entry of activeTouches.values()) {
      emit('control', { type: 'touch', action: 'up', x: entry.x, y: entry.y, pointerId: entry.scrcpyId, buttons: 0 })
    }
    activeTouches.clear()
  }

  if (!activePointerDown.value) return
  activePointerDown.value = false
  activeTouchId.value = null
  if (isPinching.value) {
    emitPinchTouch('up', lastPointerPos.x, lastPointerPos.y)
    isPinching.value = false
    pinchPoint.value = null
  } else {
    emit('control', {
      type: 'touch',
      action: 'up',
      x: lastPointerPos.x,
      y: lastPointerPos.y,
      pointerId: POINTER_PRIMARY,
      buttons: 0
    })
  }
}

function clearWheelPinchTimers() {
  while (wheelPinchTimers.length > 0) {
    const id = wheelPinchTimers.pop()
    if (id !== undefined) clearTimeout(id)
  }
  wheelPinching = false
}

function onContextMenu(e: MouseEvent) {
  e.preventDefault()
  // Only map desktop right-click to Android Back; mobile long-press stays on the remote device.
  const ptrType = (e as PointerEvent).pointerType || lastPointerType
  if (ptrType === 'mouse' && activeTouches.size === 0) {
    emit('control', { type: 'action', name: 'back' })
  }
}

function onWheel(e: WheelEvent) {
  e.preventDefault()
  const rect = getMediaRect()
  if (!rect) return

  // Ctrl + Wheel simulates a quick 2-finger pinch zoom around screen center.
  if (e.ctrlKey && !e.altKey) {
    if (wheelPinching || e.deltaY === 0) return
    wheelPinching = true
    const zoomIn = e.deltaY < 0
    const startOff = zoomIn ? 0.08 : 0.24
    const midOff = 0.16
    const endOff = zoomIn ? 0.24 : 0.08

    emitPinchTouch('down', 0.5 + startOff, 0.5 + startOff)
    wheelPinchTimers.push(
      window.setTimeout(() => emitPinchTouch('move', 0.5 + midOff, 0.5 + midOff), 25),
      window.setTimeout(() => emitPinchTouch('move', 0.5 + endOff, 0.5 + endOff), 50),
      window.setTimeout(() => {
        emitPinchTouch('up', 0.5 + endOff, 0.5 + endOff)
        clearWheelPinchTimers()
      }, 75)
    )
    return
  }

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

function onDragEnter(e: DragEvent) {
  if (!e.dataTransfer?.types.includes('Files')) return
  e.preventDefault()
  dragDepth++
  isDraggingFile.value = true
}

function onDragOver(e: DragEvent) {
  if (!e.dataTransfer?.types.includes('Files')) return
  e.preventDefault()
}

function onDragLeave() {
  if (dragDepth > 0) dragDepth--
  if (dragDepth === 0) {
    isDraggingFile.value = false
  }
}

function onDrop(e: DragEvent) {
  e.preventDefault()
  dragDepth = 0
  isDraggingFile.value = false
  const file = e.dataTransfer?.files?.[0]
  if (file) {
    emit('file-drop', file)
  }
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

onMounted(() => {
  setupDecoder()
  updateStageAvailSize()
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => {
      updateStageAvailSize()
    })
    if (stageWrapRef.value) resizeObserver.observe(stageWrapRef.value)
    if (dockWrapRef.value) resizeObserver.observe(dockWrapRef.value)
  }
  window.addEventListener('resize', updateStageAvailSize)
  window.addEventListener('blur', releaseStuckPointer)
  fpsTimer = window.setInterval(() => {
    emit('fps-update', frameCounter)
    frameCounter = 0
  }, 1000)
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
  window.removeEventListener('resize', updateStageAvailSize)
  window.removeEventListener('blur', releaseStuckPointer)
  clearWheelPinchTimers()
  releaseStuckPointer()
  if (fpsTimer !== null) {
    clearInterval(fpsTimer)
  }
  if (pasteFocusTimer !== null) {
    clearTimeout(pasteFocusTimer)
  }
  adapter?.destroy()
  adapter = null
})

defineExpose({ feedVideoPacket, onSessionResize })
</script>

<template>
  <div
    ref="stageWrapRef"
    class="stage-wrapper"
    tabindex="0"
    @keydown="onKeyDown"
    @keyup="onKeyUp"
    @paste="onPaste"
    @dragenter="onDragEnter"
    @dragover="onDragOver"
    @dragleave="onDragLeave"
    @drop="onDrop"
  >
    <textarea
      ref="pasteCatcherRef"
      class="paste-catcher"
      tabindex="-1"
      aria-hidden="true"
      @paste="onPaste"
      @input="onPasteCatcherInput"
    ></textarea>
    <div class="stage-canvas-slot">
      <div
        class="phone-frame"
        :style="phoneFrameStyle"
        @pointerdown="onPointerDown"
        @pointermove="onPointerMove"
        @pointerup="onPointerUp"
        @pointercancel="onPointerUp"
        @lostpointercapture="onLostPointerCapture"
        @contextmenu="onContextMenu"
        @wheel="onWheel"
      >
        <div ref="mediaHostRef" class="media-host"></div>

        <template v-if="isPinching && pinchPoint">
          <span
            class="pinch-dot primary"
            :style="{ left: `${pinchPoint.x * 100}%`, top: `${pinchPoint.y * 100}%` }"
          ></span>
          <span
            class="pinch-dot virtual"
            :style="{ left: `${(1 - pinchPoint.x) * 100}%`, top: `${(1 - pinchPoint.y) * 100}%` }"
          ></span>
        </template>

        <div v-if="streamState !== 'streaming'" class="stage-overlay">
          <div class="overlay-badge">
            <span class="pulse-dot" :class="streamState"></span>
            <span>{{ statusMessage || '选择设备并开始投屏' }}</span>
          </div>
          <button
            v-if="serial && !isReconnecting && (streamState === 'idle' || streamState === 'stopped' || streamState === 'error')"
            class="overlay-start-btn"
            @pointerdown.stop
            @click.stop="emit('start-stream')"
          >
            ▶ 立即开始投屏
          </button>
          <p v-if="decoderError" class="overlay-error">解码器提示: {{ decoderError }}</p>
        </div>
      </div>
    </div>

    <div ref="dockWrapRef" class="dock-slot">
      <DeviceDock
        :serial="serial"
        :connected="streamState === 'streaming'"
        @control="emit('control', $event)"
      />
    </div>

    <div v-if="isDraggingFile" class="drop-overlay">
      <div class="drop-card">释放文件：`.apk` 自动安装，其他文件推送至 `/sdcard/Download/`</div>
    </div>
  </div>
</template>

<style scoped>
.stage-wrapper {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 12px;
  outline: none;
  padding: 12px;
  background-color: var(--bg-app);
  background-image: radial-gradient(var(--stage-dot) 1px, transparent 1px);
  background-size: 20px 20px;
}

.stage-canvas-slot {
  display: contents;
}

.dock-slot {
  display: flex;
  align-items: center;
  max-height: 100%;
  flex-shrink: 0;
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
  max-height: 100%;
  max-width: 100%;
  background: var(--phone-screen);
  border-radius: 22px;
  border: 3px solid var(--phone-bezel);
  box-shadow: var(--shadow-phone);
  overflow: hidden;
  touch-action: none;
  user-select: none;
  -webkit-user-select: none;
  -webkit-touch-callout: none;
  cursor: crosshair;
  flex-shrink: 0;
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

.overlay-start-btn {
  pointer-events: auto;
  padding: 9px 18px;
  border-radius: 9px;
  background: #16a34a;
  border: 1px solid #22c55e;
  color: #fff;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  box-shadow: 0 8px 20px rgba(22, 163, 74, 0.35);
}

.overlay-start-btn:hover {
  background: #15803d;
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

.drop-overlay {
  position: absolute;
  inset: 12px;
  border-radius: 16px;
  border: 2px dashed #38bdf8;
  background: rgba(15, 23, 42, 0.84);
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
  z-index: 20;
}

.drop-card {
  padding: 14px 20px;
  border-radius: 10px;
  background: #1e293b;
  color: #e0f2fe;
  font-size: 13px;
  font-weight: 500;
}

.pinch-dot {
  position: absolute;
  width: 24px;
  height: 24px;
  margin-left: -12px;
  margin-top: -12px;
  border-radius: 50%;
  border: 2px solid #38bdf8;
  background: rgba(56, 189, 248, 0.25);
  pointer-events: none;
  z-index: 15;
}

.pinch-dot.virtual {
  border-color: #f472b6;
  background: rgba(244, 114, 182, 0.25);
}

@media (max-width: 900px) {
  .stage-wrapper {
    flex-direction: column;
    justify-content: space-between;
    gap: 6px;
    padding: 6px 8px calc(6px + env(safe-area-inset-bottom, 0px));
  }

  .stage-canvas-slot {
    display: flex;
    flex: 1;
    min-width: 0;
    min-height: 0;
    width: 100%;
    align-items: center;
    justify-content: center;
  }

  .dock-slot {
    width: 100%;
    max-height: none;
  }

  .phone-frame {
    border-radius: 16px;
    border-width: 2px;
  }

  .overlay-badge {
    font-size: 12px;
    padding: 8px 12px;
  }
}
</style>
