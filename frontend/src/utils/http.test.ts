import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchJSON } from './http'

describe('fetchJSON', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('parses valid JSON responses', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response(JSON.stringify({ ok: true }), { status: 200 }))
    )
    const res = await fetchJSON<{ ok: boolean }>('/api/health')
    expect(res).toEqual({ status: 200, ok: true, data: { ok: true }, errorText: '' })
  })

  it('extracts JSON error fields on API failure', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: 'invalid address' }), { status: 400 }))
    )
    const res = await fetchJSON('/api/devices/connect')
    expect(res.ok).toBe(false)
    expect(res.status).toBe(400)
    expect(res.errorText).toBe('invalid address')
  })

  it('degrades gracefully on non-JSON reverse proxy HTML error pages', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response('<html><body>502 Bad Gateway</body></html>', {
          status: 502,
          statusText: 'Bad Gateway'
        })
      )
    )
    const res = await fetchJSON('/api/devices')
    expect(res.ok).toBe(false)
    expect(res.status).toBe(502)
    expect(res.data).toBeNull()
    expect(res.errorText).toBe('HTTP 502 Bad Gateway')
  })
})

