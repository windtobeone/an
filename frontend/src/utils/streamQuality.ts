import type { DecoderKind } from '../decoders/types'

export interface QualityTier {
  id: 'ultra' | 'balanced' | 'smooth' | 'saver'
  label: string
  maxSize: number
  bitRate: number
  maxFps: number
}

export interface StreamPrefs {
  maxSize: number
  bitRate: number
  maxFps: number
  preferredDecoder: 'auto' | DecoderKind
  autoDowngrade: boolean
}

export const QUALITY_TIERS: readonly QualityTier[] = [
  { id: 'ultra', label: '1080p · 4 Mbps · 60 FPS', maxSize: 1080, bitRate: 4000000, maxFps: 60 },
  { id: 'balanced', label: '720p · 2 Mbps · 30 FPS', maxSize: 720, bitRate: 2000000, maxFps: 30 },
  { id: 'smooth', label: '720p · 1 Mbps · 30 FPS', maxSize: 720, bitRate: 1000000, maxFps: 30 },
  { id: 'saver', label: '540p · 500 Kbps · 20 FPS', maxSize: 540, bitRate: 500000, maxFps: 20 }
]

export const VALID_MAX_SIZES = new Set([540, 720, 1080, 1440])
export const VALID_BIT_RATES = new Set([500000, 1000000, 2000000, 4000000, 8000000])
export const VALID_MAX_FPS = new Set([20, 30, 60])
export const VALID_DECODERS = new Set<'auto' | DecoderKind>(['auto', 'webcodecs', 'mse'])

/**
 * Returns true if the hostname represents localhost, RFC1918 LAN IP,
 * Tailscale CGNAT (100.64.0.0/10), IPv6 ULA/loopback, or local mDNS suffix.
 */
export function isPrivateOrLocalHost(rawHost: string): boolean {
  const host = rawHost.trim().toLowerCase().replace(/^\[|\]$/g, '')
  if (!host || host === 'localhost' || host === '::1') return true
  if (host.endsWith('.local') || host.endsWith('.lan') || host.endsWith('.internal')) return true
  if (/^f[cd][0-9a-f]{2}:/i.test(host) || /^fe80:/i.test(host)) return true

  const ipv4 = host.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/)
  if (!ipv4) return false

  const [a, b, c, d] = ipv4.slice(1).map(Number)
  if ([a, b, c, d].some((n) => n > 255)) return false
  if (a === 10 || a === 127) return true
  if (a === 192 && b === 168) return true
  if (a === 172 && b >= 16 && b <= 31) return true
  if (a === 100 && b >= 64 && b <= 127) return true
  if (a === 169 && b === 254) return true
  return false
}

/**
 * Picks smart initial stream defaults based on access host:
 * - LAN / Tailscale direct: 1080p / 4 Mbps / 60 FPS
 * - Public domain / WAN VPS: 720p / 2 Mbps / 30 FPS
 */
export function defaultStreamPrefsForHost(hostname: string): StreamPrefs {
  const isLan = isPrivateOrLocalHost(hostname)
  const tier = isLan ? QUALITY_TIERS[0] : QUALITY_TIERS[1]
  return {
    maxSize: tier.maxSize,
    bitRate: tier.bitRate,
    maxFps: tier.maxFps,
    preferredDecoder: 'auto',
    autoDowngrade: true
  }
}

/**
 * Computes the next strictly lower quality tier for debounced downgrade.
 * Returns null if already at or below the lowest saver tier.
 */
export function getNextLowerQualityTier(current: {
  maxSize: number
  bitRate: number
  maxFps: number
}): QualityTier | null {
  for (const tier of QUALITY_TIERS) {
    const lowerBitrate = tier.bitRate < current.bitRate
    const sameBitrateLowerResOrFps =
      tier.bitRate === current.bitRate &&
      (tier.maxSize < current.maxSize || tier.maxFps < current.maxFps)
    if (lowerBitrate || sameBitrateLowerResOrFps) {
      return tier
    }
  }
  return null
}

