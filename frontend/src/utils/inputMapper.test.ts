import { describe, expect, it } from 'vitest'
import { ANDROID_KEYCODE, isPasteShortcut, mapKeyboardEvent, normalizePointerPosition } from './inputMapper'

function fakeKeyEvent(init: Partial<KeyboardEvent>): KeyboardEvent {
  return {
    key: '',
    code: '',
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    shiftKey: false,
    repeat: false,
    ...init
  } as KeyboardEvent
}

describe('inputMapper', () => {
  it('detects Ctrl+V / Cmd+V paste shortcuts and suppresses raw key injection', () => {
    const ctrlV = fakeKeyEvent({ key: 'v', ctrlKey: true })
    const cmdV = fakeKeyEvent({ key: 'V', metaKey: true })
    expect(isPasteShortcut(ctrlV)).toBe(true)
    expect(isPasteShortcut(cmdV)).toBe(true)
    expect(mapKeyboardEvent(ctrlV, 'down')).toBeNull()
  })

  it('maps printable ASCII on keydown to text injection and ignores keyup', () => {
    const ev = fakeKeyEvent({ key: '@', code: 'Digit2', shiftKey: true })
    expect(mapKeyboardEvent(ev, 'down')).toEqual({ type: 'text', text: '@' })
    expect(mapKeyboardEvent(ev, 'up')).toBeNull()
  })

  it('maps navigation keys and Ctrl shortcuts to Android keycodes', () => {
    const enter = fakeKeyEvent({ key: 'Enter', code: 'Enter' })
    expect(mapKeyboardEvent(enter, 'down')).toEqual({
      type: 'key',
      action: 'down',
      keycode: ANDROID_KEYCODE.ENTER,
      repeat: 0,
      metastate: 0
    })

    const ctrlA = fakeKeyEvent({ key: 'a', code: 'KeyA', ctrlKey: true })
    expect(mapKeyboardEvent(ctrlA, 'down')).toEqual({
      type: 'key',
      action: 'down',
      keycode: ANDROID_KEYCODE.A,
      repeat: 0,
      metastate: 0x1000
    })
  })

  it('clamps normalized pointer coordinates strictly to [0, 1]', () => {
    const rect = { left: 100, top: 50, width: 200, height: 400 } as DOMRect
    expect(normalizePointerPosition(200, 250, rect)).toEqual({ x: 0.5, y: 0.5 })
    expect(normalizePointerPosition(0, -10, rect)).toEqual({ x: 0, y: 0 })
    expect(normalizePointerPosition(999, 999, rect)).toEqual({ x: 1, y: 1 })
    expect(normalizePointerPosition(10, 10, { left: 0, top: 0, width: 0, height: 0 } as DOMRect)).toEqual({
      x: 0,
      y: 0
    })
  })
})

