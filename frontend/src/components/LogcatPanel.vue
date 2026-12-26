<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { LogcatServerEvent } from '../types/protocol'

const props = defineProps<{
  serial: string
  visible: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const MAX_LINES = 2000
const lines = ref<string[]>([])
const levelFilter = ref<'ALL' | 'V' | 'D' | 'I' | 'W' | 'E'>('ALL')
const keyword = ref('')
const autoScroll = ref(true)
const state = ref<'idle' | 'streaming' | 'stopped' | 'error'>('idle')
const statusMsg = ref('')
const listRef = ref<HTMLElement | null>(null)

let ws: WebSocket | null = null

const levelRank: Record<string, number> = { V: 1, D: 2, I: 3, W: 4, E: 5, F: 6 }

function extractLevel(line: string): string {
  // Matches `12-08 21:28:01.123 I/Tag( 123): ...`
  const m = line.match(/^\d{2}-\d{2}\s+\d{2}:\d{2}:\d{2}\.\d+\s+([VDIWEF])\//)
  return m ? m[1] : 'I'
}

const filteredLines = computed(() => {
  const minRank = levelFilter.value === 'ALL' ? 0 : (levelRank[levelFilter.value] ?? 0)
  const kw = keyword.value.trim().toLowerCase()
  return lines.value.filter((line) => {
    if (minRank > 0) {
      const rank = levelRank[extractLevel(line)] ?? 3
      if (rank < minRank) return false
    }
    if (kw && !line.toLowerCase().includes(kw)) {
      return false
    }
    return true
  })
})

function connect() {
  disconnect()
  if (!props.serial) return

  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const url = `${proto}//${window.location.host}/ws/logcat/${encodeURIComponent(props.serial)}?tail=200`
  state.value = 'idle'
  statusMsg.value = '正在连接 Logcat...'

  const socket = new WebSocket(url)
  ws = socket
  socket.onmessage = (ev) => {
    if (ws !== socket || typeof ev.data !== 'string') return
    try {
      const msg = JSON.parse(ev.data) as LogcatServerEvent
      if (msg.type === 'status') {
        state.value = msg.state
        statusMsg.value = msg.message || ''
      } else if (msg.type === 'logs' && msg.lines.length > 0) {
        const next = lines.value.concat(msg.lines)
        lines.value = next.length > MAX_LINES ? next.slice(next.length - MAX_LINES) : next
        if (autoScroll.value) {
          void nextTick(() => {
            if (listRef.value) {
              listRef.value.scrollTop = listRef.value.scrollHeight
            }
          })
        }
      }
    } catch {
      // Ignore malformed JSON logcat frame
    }
  }
  socket.onerror = () => {
    if (ws !== socket) return
    state.value = 'error'
    statusMsg.value = 'Logcat WebSocket 连接失败'
  }
  socket.onclose = () => {
    if (ws !== socket) return
    if (state.value === 'streaming') {
      state.value = 'stopped'
      statusMsg.value = 'Logcat 已断开'
    }
    ws = null
  }
}

function disconnect() {
  if (ws) {
    const old = ws
    ws = null
    old.onopen = null
    old.onmessage = null
    old.onerror = null
    old.onclose = null
    old.close()
  }
  state.value = 'idle'
}

function clearLogs() {
  lines.value = []
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({ type: 'clear' }))
  }
}

function exportLogs() {
  const blob = new Blob([filteredLines.value.join('\n')], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `logcat-${props.serial || 'device'}-${Date.now()}.log`
  a.click()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function lineClass(line: string): string {
  const lvl = extractLevel(line)
  if (lvl === 'E' || lvl === 'F') return 'lvl-err'
  if (lvl === 'W') return 'lvl-warn'
  if (lvl === 'D' || lvl === 'V') return 'lvl-dim'
  return 'lvl-info'
}

watch(
  () => [props.visible, props.serial] as const,
  ([vis, serial], prev) => {
    if (prev && prev[1] !== serial) {
      lines.value = []
    }
    if (vis && serial) {
      connect()
    } else {
      disconnect()
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  disconnect()
})
</script>

<template>
  <section v-if="visible" class="logcat-drawer">
    <div class="logcat-header">
      <div class="logcat-title">
        <span class="dot" :class="state"></span>
        <strong>实时 Logcat</strong>
        <span class="count">{{ filteredLines.length }} 行</span>
        <span v-if="statusMsg" class="status-txt">{{ statusMsg }}</span>
      </div>
      <div class="logcat-actions">
        <select v-model="levelFilter" class="ctrl">
          <option value="ALL">全部级别</option>
          <option value="V">Verbose+</option>
          <option value="D">Debug+</option>
          <option value="I">Info+</option>
          <option value="W">Warn+</option>
          <option value="E">Error+</option>
        </select>
        <input v-model="keyword" class="ctrl search" placeholder="过滤包名 / Tag / 关键字..." />
        <button class="ctrl" @click="autoScroll = !autoScroll">
          {{ autoScroll ? '暂停滚动' : '自动滚动' }}
        </button>
        <button class="ctrl" @click="clearLogs">清空</button>
        <button class="ctrl" @click="exportLogs">导出</button>
        <button class="ctrl" @click="connect">重连</button>
        <button class="ctrl" @click="emit('close')">关闭</button>
      </div>
    </div>

    <div ref="listRef" class="logcat-body">
      <div v-for="(line, idx) in filteredLines" :key="idx" class="log-line" :class="lineClass(line)">
        {{ line }}
      </div>
      <div v-if="filteredLines.length === 0" class="empty">暂无匹配日志</div>
    </div>
  </section>
</template>

<style scoped>
.logcat-drawer {
  height: 250px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: var(--bg-logcat);
  border-top: 1px solid var(--border-subtle);
}

.logcat-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 12px;
  background: var(--bg-surface);
  border-bottom: 1px solid var(--border-subtle);
}

.logcat-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
}

.dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--text-muted);
}

.dot.streaming {
  background: #22c55e;
}

.dot.error {
  background: #ef4444;
}

.count,
.status-txt {
  color: var(--text-muted);
  font-size: 11px;
}

.logcat-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.ctrl {
  background: var(--bg-btn);
  color: var(--text-primary);
  border: 1px solid var(--border-strong);
  border-radius: 6px;
  padding: 4px 8px;
  font-size: 12px;
  cursor: pointer;
}

.ctrl.search {
  background: var(--bg-input);
  width: 190px;
  cursor: text;
}

.logcat-body {
  flex: 1;
  overflow-y: auto;
  padding: 6px 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  line-height: 1.45;
}

.log-line {
  white-space: pre-wrap;
  word-break: break-all;
}

.lvl-err {
  color: var(--log-err);
}

.lvl-warn {
  color: var(--log-warn);
}

.lvl-info {
  color: var(--log-info);
}

.lvl-dim {
  color: var(--log-dim);
}

.empty {
  color: var(--text-muted);
  padding: 12px 0;
}

@media (max-width: 900px) {
  .logcat-drawer {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    height: 58dvh;
    z-index: 52;
    border-top: 1px solid var(--border-strong);
    border-radius: 16px 16px 0 0;
    box-shadow: 0 -12px 36px rgba(0, 0, 0, 0.28);
    padding-bottom: env(safe-area-inset-bottom, 0px);
  }

  .logcat-actions {
    width: 100%;
  }

  .ctrl.search {
    flex: 1;
    min-width: 120px;
    width: auto;
    font-size: 16px;
  }
}
</style>

