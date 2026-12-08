declare module 'jmuxer' {
  export interface JMuxerOptions {
    node: string | HTMLMediaElement
    mode?: 'both' | 'video' | 'audio'
    flushingTime?: number
    maxDelay?: number
    fps?: number
    clearBuffer?: boolean
    debug?: boolean
    onError?: (data: unknown) => void
  }

  export default class JMuxer {
    constructor(options: JMuxerOptions)
    feed(data: { video?: Uint8Array; audio?: Uint8Array; duration?: number }): void
    destroy(): void
  }
}

