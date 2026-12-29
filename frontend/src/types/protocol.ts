export interface AdbDevice {
  serial: string
  state: string
  model: string
  product: string
  transport: 'usb' | 'tcp' | string
}

export interface HealthResponse {
  status: string
  adbVersion?: string
  adbSocket?: string
  scrcpyVersion: string
}

export interface AuthStatusResponse {
  authRequired: boolean
  authenticated: boolean
}

export interface SessionEvent {
  type: 'session'
  serial: string
  deviceName: string
  codec: string
  width: number
  height: number
}

export interface StatusEvent {
  type: 'status'
  state: 'connecting' | 'streaming' | 'stopped' | 'error'
  message?: string
}

export interface ClipboardEvent {
  type: 'clipboard'
  text: string
}

export interface CongestionEvent {
  type: 'congestion'
  droppedFrames: number
  windowSec: number
}

export type ServerTextEvent = SessionEvent | StatusEvent | ClipboardEvent | CongestionEvent

export type LogcatServerEvent =
  | {
      type: 'logs'
      lines: string[]
    }
  | {
      type: 'status'
      state: 'streaming' | 'stopped' | 'error'
      message?: string
    }

export type TouchAction = 'down' | 'move' | 'up'
export type KeyAction = 'down' | 'up'
export type DeviceActionName =
  | 'back'
  | 'home'
  | 'recents'
  | 'power'
  | 'volume_up'
  | 'volume_down'
  | 'rotate'
  | 'screen_off'
  | 'screen_on'
  | 'expand_notifications'
  | 'collapse_panels'
  | 'reset_video'

export type WSClientMessage =
  | {
      type: 'touch'
      action: TouchAction
      x: number
      y: number
      pointerId?: number
      buttons?: number
    }
  | {
      type: 'scroll'
      x: number
      y: number
      hscroll: number
      vscroll: number
      buttons?: number
    }
  | {
      type: 'key'
      action: KeyAction
      keycode: number
      repeat?: number
      metastate?: number
    }
  | {
      type: 'text'
      text: string
    }
  | {
      type: 'clipboard'
      text: string
      paste: boolean
    }
  | {
      type: 'action'
      name: DeviceActionName
    }
  | {
      type: 'config'
      maxSize: number
      bitRate: number
      maxFps: number
    }

export const WS_FLAG_CONFIG = 0x01
export const WS_FLAG_KEYFRAME = 0x02

