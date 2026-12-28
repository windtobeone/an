import JMuxer from 'jmuxer'
import type { DecoderCallbacks, VideoDecoderAdapter } from './types'

export class MSEDecoderAdapter implements VideoDecoderAdapter {
  readonly kind = 'mse' as const

  private videoEl: HTMLVideoElement | null = null
  private jmuxer: JMuxer | null = null
  private configPayload: Uint8Array | null = null
  private width = 0
  private height = 0
  private hasSessionSize = false
  private waitingForKey = true
  private onFrameDecoded?: () => void
  private onError?: (err: string) => void
  private onRequestKeyframe?: () => void

  constructor(callbacks?: DecoderCallbacks) {
    this.onFrameDecoded = callbacks?.onFrameDecoded
    this.onError = callbacks?.onError
    this.onRequestKeyframe = callbacks?.onRequestKeyframe
  }

  init(container: HTMLElement, width: number, height: number): void {
    this.destroy()
    this.width = width
    this.height = height
    this.hasSessionSize = false

    const video = document.createElement('video')
    video.className = 'stream-surface'
    video.autoplay = true
    video.muted = true
    video.playsInline = true
    video.controls = false
    container.replaceChildren(video)
    this.videoEl = video

    this.createJMuxer(video)
  }

  resize(width: number, height: number): void {
    if (!this.hasSessionSize) {
      this.width = width
      this.height = height
      this.hasSessionSize = true
      return
    }
    if (this.width === width && this.height === height) {
      // Same resolution (e.g. RESET_VIDEO encoder restart): keep current video frame visible
      // and wait for the next SPS/PPS + IDR instead of tearing down MediaSource (which flashes black).
      this.waitingForKey = true
      return
    }
    this.width = width
    this.height = height
    if (this.videoEl) {
      this.createJMuxer(this.videoEl)
    }
  }

  private createJMuxer(video: HTMLVideoElement): void {
    if (this.jmuxer) {
      this.jmuxer.destroy()
      this.jmuxer = null
    }
    this.waitingForKey = true
    this.jmuxer = new JMuxer({
      node: video,
      mode: 'video',
      flushingTime: 0,
      maxDelay: 120,
      fps: 60,
      clearBuffer: true,
      debug: false,
      onError: (err) => {
        this.waitingForKey = true
        this.onRequestKeyframe?.()
        this.onError?.(typeof err === 'string' ? err : JSON.stringify(err))
      }
    })
    void video.play().catch(() => {
      // Autoplay is permitted when muted; ignore initial promise rejection.
    })
  }

  feedPacket(isConfig: boolean, isKeyFrame: boolean, _ptsUs: number, payload: Uint8Array): void {
    if (isConfig) {
      this.configPayload = new Uint8Array(payload)
      this.waitingForKey = true
      return
    }
    if (!this.jmuxer) {
      return
    }

    if (this.waitingForKey) {
      if (!isKeyFrame || !this.configPayload) {
        return
      }
      this.waitingForKey = false
    }

    let videoData = payload
    if (isKeyFrame && this.configPayload) {
      const merged = new Uint8Array(this.configPayload.length + payload.length)
      merged.set(this.configPayload, 0)
      merged.set(payload, this.configPayload.length)
      videoData = merged
    }

    this.jmuxer.feed({ video: videoData })
    this.onFrameDecoded?.()
    this.catchUpLiveEdge()
  }

  private catchUpLiveEdge(): void {
    const video = this.videoEl
    if (!video || video.buffered.length === 0) {
      return
    }
    const end = video.buffered.end(video.buffered.length - 1)
    if (end - video.currentTime > 0.55) {
      video.currentTime = Math.max(0, end - 0.1)
    }
  }

  destroy(): void {
    if (this.jmuxer) {
      try {
        this.jmuxer.destroy()
      } catch {
        // ignore
      }
      this.jmuxer = null
    }
    if (this.videoEl) {
      this.videoEl.srcObject = null
      this.videoEl.remove()
      this.videoEl = null
    }
    this.configPayload = null
    this.width = 0
    this.height = 0
    this.hasSessionSize = false
    this.waitingForKey = true
  }
}

