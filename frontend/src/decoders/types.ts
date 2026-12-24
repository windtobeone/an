export type DecoderKind = 'webcodecs' | 'mse'

export interface DecoderCallbacks {
  onFrameDecoded?: () => void
  onError?: (err: string) => void
  onRequestKeyframe?: () => void
}

export interface VideoDecoderAdapter {
  readonly kind: DecoderKind
  init(container: HTMLElement, width: number, height: number): void
  resize(width: number, height: number): void
  feedPacket(isConfig: boolean, isKeyFrame: boolean, ptsUs: number, payload: Uint8Array): void
  destroy(): void
}

export function canUseWebCodecs(): boolean {
  return typeof window !== 'undefined' && window.isSecureContext && typeof VideoDecoder !== 'undefined'
}

