import { extractH264CodecString } from './sps'
import type { VideoDecoderAdapter } from './types'

export class WebCodecsDecoderAdapter implements VideoDecoderAdapter {
  readonly kind = 'webcodecs' as const

  private canvas: HTMLCanvasElement | null = null
  private ctx: CanvasRenderingContext2D | null = null
  private decoder: VideoDecoder | null = null
  private width = 0
  private height = 0
  private configured = false
  private waitingForKey = true
  private configPayload: Uint8Array | null = null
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

  init(container: HTMLElement, width: number, height: number): void {
    this.destroy()
    this.width = width
    this.height = height

    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, width)
    canvas.height = Math.max(1, height)
    canvas.className = 'stream-surface'
    container.replaceChildren(canvas)

    this.canvas = canvas
    this.ctx = canvas.getContext('2d', { alpha: false })
  }

  resize(width: number, height: number): void {
    this.width = width
    this.height = height
    if (this.canvas) {
      this.canvas.width = Math.max(1, width)
      this.canvas.height = Math.max(1, height)
    }
    this.configured = false
    this.waitingForKey = true
  }

  feedPacket(isConfig: boolean, isKeyFrame: boolean, ptsUs: number, payload: Uint8Array): void {
    if (isConfig) {
      this.configPayload = new Uint8Array(payload)
      this.configureDecoder(this.configPayload)
      return
    }

    if (!this.decoder || this.decoder.state === 'closed' || !this.configured) {
      if (this.configPayload) {
        this.configureDecoder(this.configPayload)
      } else {
        return
      }
    }

    if (this.waitingForKey) {
      if (!isKeyFrame) {
        return
      }
      this.waitingForKey = false
    }

    let chunkData = payload
    if (isKeyFrame && this.configPayload) {
      const merged = new Uint8Array(this.configPayload.length + payload.length)
      merged.set(this.configPayload, 0)
      merged.set(payload, this.configPayload.length)
      chunkData = merged
    }

    if (!this.decoder || this.decoder.state !== 'configured') {
      return
    }

    // Backpressure protection: drop P-frames if decoder queue builds up and resync on next IDR
    if (this.decoder.decodeQueueSize > 8 && !isKeyFrame) {
      this.waitingForKey = true
      this.onRequestKeyframe?.()
      return
    }

    try {
      const chunk = new EncodedVideoChunk({
        type: isKeyFrame ? 'key' : 'delta',
        timestamp: ptsUs,
        data: chunkData
      })
      this.decoder.decode(chunk)
    } catch (err) {
      this.waitingForKey = true
      this.onRequestKeyframe?.()
      this.onError?.(err instanceof Error ? err.message : String(err))
    }
  }

  private configureDecoder(configPayload: Uint8Array): void {
    const codec = extractH264CodecString(configPayload)

    if (!this.decoder || this.decoder.state === 'closed') {
      this.decoder = new VideoDecoder({
        output: (frame) => {
          this.renderFrame(frame)
        },
        error: (err) => {
          this.configured = false
          this.waitingForKey = true
          this.onRequestKeyframe?.()
          this.onError?.(err.message)
        }
      })
    }

    this.decoder.configure({
      codec,
      codedWidth: this.width || undefined,
      codedHeight: this.height || undefined,
      hardwareAcceleration: 'prefer-hardware',
      optimizeForLatency: true
    })
    this.configured = true
    this.waitingForKey = true
  }

  private renderFrame(frame: VideoFrame): void {
    try {
      if (this.canvas && this.ctx) {
        if (this.canvas.width !== frame.displayWidth || this.canvas.height !== frame.displayHeight) {
          this.canvas.width = frame.displayWidth
          this.canvas.height = frame.displayHeight
        }
        this.ctx.drawImage(frame, 0, 0, this.canvas.width, this.canvas.height)
        this.onFrameDecoded?.()
      }
    } finally {
      frame.close()
    }
  }

  destroy(): void {
    if (this.decoder) {
      try {
        if (this.decoder.state !== 'closed') {
          this.decoder.close()
        }
      } catch {
        // ignore close errors
      }
      this.decoder = null
    }
    this.configured = false
    this.waitingForKey = true
    this.configPayload = null
    if (this.canvas) {
      this.canvas.remove()
      this.canvas = null
    }
    this.ctx = null
  }
}

