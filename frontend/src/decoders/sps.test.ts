import { describe, expect, it } from 'vitest'
import { extractH264CodecString, splitAnnexBNALs } from './sps'

describe('H.264 Annex-B SPS parser', () => {
  it('splits 4-byte and 3-byte Annex-B start codes into NAL units', () => {
    const buf = new Uint8Array([
      0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x2a,
      0x00, 0x00, 0x01, 0x68, 0xee, 0x3c, 0x80
    ])
    const nals = splitAnnexBNALs(buf)
    expect(nals).toHaveLength(2)
    expect(Array.from(nals[0])).toEqual([0x67, 0x64, 0x00, 0x2a])
    expect(Array.from(nals[1])).toEqual([0x68, 0xee, 0x3c, 0x80])
  })

  it('extracts avc1.PPCCLL codec string from SPS NAL (type 7)', () => {
    const highProfile42 = new Uint8Array([
      0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x2a, 0xac, 0xd9
    ])
    expect(extractH264CodecString(highProfile42)).toBe('avc1.64002a')

    const baseline31 = new Uint8Array([
      0x00, 0x00, 0x01, 0x27, 0x42, 0xe0, 0x1f
    ])
    expect(extractH264CodecString(baseline31)).toBe('avc1.42e01f')
  })

  it('falls back to baseline avc1.42e01f when no valid SPS NAL is present', () => {
    const ppsOnly = new Uint8Array([0x00, 0x00, 0x00, 0x01, 0x68, 0xce])
    expect(extractH264CodecString(ppsOnly)).toBe('avc1.42e01f')
    expect(extractH264CodecString(new Uint8Array())).toBe('avc1.42e01f')
  })
})

