import type { WSClientMessage } from '../types/protocol'

// Android KeyEvent constants (android/keycodes.h)
export const ANDROID_KEYCODE = {
  HOME: 3,
  BACK: 4,
  NUM_0: 7,
  A: 29,
  SPACE: 62,
  ENTER: 66,
  DEL: 67, // Backspace
  TAB: 61,
  ESCAPE: 111,
  FORWARD_DEL: 112,
  DPAD_UP: 19,
  DPAD_DOWN: 20,
  DPAD_LEFT: 21,
  DPAD_RIGHT: 22,
  MOVE_HOME: 122,
  MOVE_END: 123,
  PAGE_UP: 92,
  PAGE_DOWN: 93,
  CUT: 277,
  COPY: 278,
  PASTE: 279
} as const

// Android metastate flags (android/input.h)
const AMETA_SHIFT_ON = 0x01
const AMETA_ALT_ON = 0x02
const AMETA_CTRL_ON = 0x1000
const AMETA_META_ON = 0x10000

const CODE_TO_KEYCODE: Record<string, number> = {
  Enter: ANDROID_KEYCODE.ENTER,
  NumpadEnter: ANDROID_KEYCODE.ENTER,
  Backspace: ANDROID_KEYCODE.DEL,
  Delete: ANDROID_KEYCODE.FORWARD_DEL,
  Tab: ANDROID_KEYCODE.TAB,
  Escape: ANDROID_KEYCODE.ESCAPE,
  Space: ANDROID_KEYCODE.SPACE,
  ArrowUp: ANDROID_KEYCODE.DPAD_UP,
  ArrowDown: ANDROID_KEYCODE.DPAD_DOWN,
  ArrowLeft: ANDROID_KEYCODE.DPAD_LEFT,
  ArrowRight: ANDROID_KEYCODE.DPAD_RIGHT,
  Home: ANDROID_KEYCODE.MOVE_HOME,
  End: ANDROID_KEYCODE.MOVE_END,
  PageUp: ANDROID_KEYCODE.PAGE_UP,
  PageDown: ANDROID_KEYCODE.PAGE_DOWN
}

export function computeMetaState(e: KeyboardEvent): number {
  let meta = 0
  if (e.shiftKey) meta |= AMETA_SHIFT_ON
  if (e.altKey) meta |= AMETA_ALT_ON
  if (e.ctrlKey) meta |= AMETA_CTRL_ON
  if (e.metaKey) meta |= AMETA_META_ON
  return meta
}

export function isPasteShortcut(e: KeyboardEvent): boolean {
  return (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'v'
}

/**
 * Convert a browser keydown event to one or more WSClientMessage commands.
 * Printable ASCII characters without Ctrl/Alt/Meta use `text` injection so symbols
 * like !@#$ match the user's keyboard layout accurately.
 */
export function mapKeyboardEvent(e: KeyboardEvent, type: 'down' | 'up'): WSClientMessage | null {
  // Ignore pure modifier presses
  if (['Shift', 'Control', 'Alt', 'Meta', 'CapsLock'].includes(e.key)) {
    return null
  }

  // Let browser native paste event handle Ctrl+V / Cmd+V so host clipboard syncs to device.
  if (isPasteShortcut(e)) {
    return null
  }

  // Handle Ctrl/Cmd shortcuts (Select All / Copy / Cut / Paste)
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.length === 1) {
    const lower = e.key.toLowerCase()
    if (lower >= 'a' && lower <= 'z') {
      const code = ANDROID_KEYCODE.A + (lower.charCodeAt(0) - 97)
      return {
        type: 'key',
        action: type,
        keycode: code,
        repeat: e.repeat ? 1 : 0,
        metastate: AMETA_CTRL_ON | (e.shiftKey ? AMETA_SHIFT_ON : 0)
      }
    }
  }

  // Navigation & editing keys
  const mappedKeycode = CODE_TO_KEYCODE[e.code]
  if (mappedKeycode !== undefined) {
    return {
      type: 'key',
      action: type,
      keycode: mappedKeycode,
      repeat: e.repeat ? 1 : 0,
      metastate: computeMetaState(e)
    }
  }

  // Printable ASCII characters: send on keydown via INJECT_TEXT
  if (!e.ctrlKey && !e.altKey && !e.metaKey && e.key.length === 1) {
    const codePoint = e.key.charCodeAt(0)
    if (codePoint >= 0x20 && codePoint <= 0x7e) {
      if (type === 'down') {
        return { type: 'text', text: e.key }
      }
      return null
    }
  }

  return null
}

/**
 * Compute normalized [0, 1] coordinates inside the actual rendered element rect.
 */
export function normalizePointerPosition(
  clientX: number,
  clientY: number,
  rect: DOMRect
): { x: number; y: number } {
  if (rect.width <= 0 || rect.height <= 0) {
    return { x: 0, y: 0 }
  }
  const x = Math.min(1, Math.max(0, (clientX - rect.left) / rect.width))
  const y = Math.min(1, Math.max(0, (clientY - rect.top) / rect.height))
  return { x, y }
}

