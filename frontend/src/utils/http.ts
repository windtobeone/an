export interface FetchJSONResult<T> {
  status: number
  ok: boolean
  data: T | null
  errorText: string
}

/**
 * Fetch wrapper that safely parses JSON bodies and degrades gracefully when a
 * reverse proxy returns non-JSON error pages (e.g. 502/504 HTML or 413 text).
 */
export async function fetchJSON<T>(
  input: RequestInfo | URL,
  init?: RequestInit
): Promise<FetchJSONResult<T>> {
  const res = await fetch(input, init)
  const raw = await res.text()
  let data: T | null = null
  let errorText = ''

  if (raw) {
    try {
      data = JSON.parse(raw) as T
      const maybeErr = (data as Record<string, unknown> | null)?.error
      if (typeof maybeErr === 'string' && maybeErr.trim()) {
        errorText = maybeErr
      }
    } catch {
      errorText = `HTTP ${res.status}${res.statusText ? ' ' + res.statusText : ''}`
    }
  }

  if (!res.ok && !errorText) {
    errorText = `HTTP ${res.status}${res.statusText ? ' ' + res.statusText : ''}`
  }

  return { status: res.status, ok: res.ok, data, errorText }
}

