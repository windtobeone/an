import { describe, expect, it } from 'vitest'
import {
  defaultStreamPrefsForHost,
  getNextLowerQualityTier,
  isPrivateOrLocalHost
} from './streamQuality'

describe('streamQuality adaptive defaults & downgrade ladder', () => {
  it('classifies LAN / Tailscale / localhost vs public WAN hostnames accurately', () => {
    expect(isPrivateOrLocalHost('localhost')).toBe(true)
    expect(isPrivateOrLocalHost('127.0.0.1')).toBe(true)
    expect(isPrivateOrLocalHost('10.157.89.174')).toBe(true)
    expect(isPrivateOrLocalHost('192.168.201.131')).toBe(true)
    expect(isPrivateOrLocalHost('172.18.0.5')).toBe(true)
    expect(isPrivateOrLocalHost('100.64.12.34')).toBe(true)
    expect(isPrivateOrLocalHost('home.lan')).toBe(true)

    expect(isPrivateOrLocalHost('adb.example.com')).toBe(false)
    expect(isPrivateOrLocalHost('161.153.100.87')).toBe(false)
    expect(isPrivateOrLocalHost('172.32.0.1')).toBe(false)
  })

  it('chooses 1080p/4M/60 for LAN and 720p/2M/30 for public VPS domain', () => {
    const lan = defaultStreamPrefsForHost('10.157.89.174')
    expect(lan.maxSize).toBe(1080)
    expect(lan.bitRate).toBe(4000000)
    expect(lan.maxFps).toBe(60)

    const wan = defaultStreamPrefsForHost('adb.example.com')
    expect(wan.maxSize).toBe(720)
    expect(wan.bitRate).toBe(2000000)
    expect(wan.maxFps).toBe(30)
  })

  it('steps down cleanly through all quality tiers and stops at saver tier', () => {
    const s1 = getNextLowerQualityTier({ maxSize: 1440, bitRate: 8000000, maxFps: 60 })
    expect(s1?.id).toBe('ultra')

    const s2 = getNextLowerQualityTier({ maxSize: 1080, bitRate: 4000000, maxFps: 60 })
    expect(s2?.id).toBe('balanced')

    const s3 = getNextLowerQualityTier({ maxSize: 720, bitRate: 2000000, maxFps: 30 })
    expect(s3?.id).toBe('smooth')

    const s4 = getNextLowerQualityTier({ maxSize: 720, bitRate: 1000000, maxFps: 30 })
    expect(s4?.id).toBe('saver')

    const s5 = getNextLowerQualityTier({ maxSize: 540, bitRate: 500000, maxFps: 20 })
    expect(s5).toBeNull()
  })
})

