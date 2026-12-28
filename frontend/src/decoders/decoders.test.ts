import { afterEach, describe, expect, it, vi } from 'vitest'

const jmuxerCtor = vi.fn()
const jmuxerDestroy = vi.fn()
const jmuxerFeed = vi.fn()

vi.mock('jmuxer', () => ({
  default: class MockJMuxer {
    constructor(opts: unknown) {
      jmuxerCtor(opts)
    }
    feed(data: unknown) {
      jmuxerFeed(data)
    }
    destroy() {
      jmuxerDestroy()
    }
  }
}))

import { MSEDecoderAdapter } from './mse'
import { WebCodecsDecoderAdapter } from './webcodecs'

describe('Decoder resize anti-black-flash behavior', () => {
  afterEach(() => {
    vi.clearAllMocks()
    vi.unstubAllGlobals()
  })

  it('WebCodecsDecoderAdapter does not rewrite identical canvas dimensions on encoder reset', () => {
    let widthSetCount = 0
    let heightSetCount = 0
    let wVal = 0
    let hVal = 0

    const fakeCanvas = {
      className: '',
      get width() {
        return wVal
      },
      set width(v: number) {
        widthSetCount++
        wVal = v
      },
      get height() {
        return hVal
      },
      set height(v: number) {
        heightSetCount++
        hVal = v
      },
      getContext: () => ({ drawImage: vi.fn() }),
      remove: vi.fn()
    }
    const fakeContainer = { replaceChildren: vi.fn() } as unknown as HTMLElement

    vi.stubGlobal('document', {
      createElement: () => fakeCanvas
    })

    const adapter = new WebCodecsDecoderAdapter()
    adapter.init(fakeContainer, 1080, 2400)
    expect(widthSetCount).toBe(1)
    expect(heightSetCount).toBe(1)

    // Same-dimension session header (after RESET_VIDEO): must NOT touch canvas.width/height
    adapter.resize(1080, 2400)
    expect(widthSetCount).toBe(1)
    expect(heightSetCount).toBe(1)

    // Actual orientation change: MUST update canvas dimensions
    adapter.resize(2400, 1080)
    expect(widthSetCount).toBe(2)
    expect(heightSetCount).toBe(2)
    expect(wVal).toBe(2400)
    expect(hVal).toBe(1080)

    adapter.destroy()
  })

  it('MSEDecoderAdapter keeps JMuxer alive on identical resolution resize and recreates on rotation', () => {
    const fakeVideo = {
      className: '',
      autoplay: false,
      muted: false,
      playsInline: false,
      controls: true,
      srcObject: null,
      buffered: { length: 0, end: () => 0 },
      currentTime: 0,
      play: () => Promise.resolve(),
      remove: vi.fn()
    }
    const fakeContainer = { replaceChildren: vi.fn() } as unknown as HTMLElement

    vi.stubGlobal('document', {
      createElement: () => fakeVideo
    })

    const adapter = new MSEDecoderAdapter()
    adapter.init(fakeContainer, 1080, 2400)
    expect(jmuxerCtor).toHaveBeenCalledTimes(1)

    // First session header records real resolution without tearing down initial JMuxer
    adapter.resize(1080, 2400)
    expect(jmuxerCtor).toHaveBeenCalledTimes(1)

    // Repeated same-size session header after RESET_VIDEO must NOT recreate JMuxer
    adapter.resize(1080, 2400)
    expect(jmuxerCtor).toHaveBeenCalledTimes(1)
    expect(jmuxerDestroy).not.toHaveBeenCalled()

    // True rotation must recreate JMuxer
    adapter.resize(2400, 1080)
    expect(jmuxerDestroy).toHaveBeenCalledTimes(1)
    expect(jmuxerCtor).toHaveBeenCalledTimes(2)

    adapter.destroy()
  })
})
