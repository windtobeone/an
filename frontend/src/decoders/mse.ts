import JMuxer from 'jmuxer'
import type { VideoDecoderAdapter } from './types'

export class MSEDecoderAdapter implements VideoDecoderAdapter {
  readonly kind = 'mse' as const

  private videoEl: HTMLVideoElement | null = null
  private jmuxer: JMuxer | null = null
  private configPayload: Uint8Array | null = null
  private waitingForKey = true
  private onFrameDecoded?: () => void
  private onError?: (err: string) => void
  private onRequestKeyframe?: () => void

  constructor(callbacks?: {
    onFrameDecoded?: () => void
    onError?: (err: string) => void
    onRequestKeyframe?: () => void
  }) {
    this.onFrameDecoded = callbacks?.onFrameDecoded
    this.onError = callbacks?.onError
    this.onRequestKeyframe = callbacks?.onRequestKeyframe
  }

  init(container: HTMLElement, _width: number, _height: number): void {
    this.destroy()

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

  resize(_width: number, _height: number): void {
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
    if (end - video.currentTime > 0.28) {
      video.currentTime = Math.max(0, end - 0.05)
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
    this.waitingForKey = true
  }
}

