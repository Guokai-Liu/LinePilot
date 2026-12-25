export class ApiError extends Error {
  status: number
  code: string
  fields?: Record<string, unknown>

  constructor(status: number, payload: unknown) {
    const body = (payload ?? {}) as { error?: { code?: string; message?: string; fields?: Record<string, unknown> } }
    const message = body.error?.message || `请求失败（HTTP ${status}）`
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = body.error?.code || 'request_failed'
    this.fields = body.error?.fields
  }
}

export function errorText(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.fields && Object.keys(error.fields).length > 0) {
      const extra = Object.entries(error.fields)
        .slice(0, 4)
        .map(([k, v]) => `${k}: ${typeof v === 'string' ? v : JSON.stringify(v)}`)
        .join('；')
      return `${error.message}（${extra}）`
    }
    return error.message
  }
  if (error instanceof Error) return error.message
  return String(error)
}

export async function api<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers = new Headers(options.headers)
  if (options.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json')
  headers.set('Accept', 'application/json')
  const response = await fetch(path, { ...options, headers, credentials: 'same-origin' })
  const text = await response.text()
  let payload: unknown = null
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = { raw: text }
    }
  }
  if (!response.ok) throw new ApiError(response.status, payload)
  return payload as T
}

export function post<T>(path: string, body?: unknown, headers?: Record<string, string>): Promise<T> {
  return api<T>(path, {
    method: 'POST',
    headers,
    body: body === undefined ? '{}' : JSON.stringify(body),
  })
}

export function patch<T>(path: string, body?: unknown): Promise<T> {
  return api<T>(path, { method: 'PATCH', body: body === undefined ? '{}' : JSON.stringify(body) })
}

export function idemKey(prefix = 'ui'): string {
  const uuid = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(36).slice(2)}`
  return `${prefix}-${uuid}`
}

export function compactQuery(filters: Record<string, string | undefined | null>): string {
  const params = new URLSearchParams()
  Object.entries(filters).forEach(([key, value]) => {
    if (value !== undefined && value !== null && value !== '') params.set(key, value)
  })
  const query = params.toString()
  return query ? `?${query}` : ''
}

export async function downloadFile(path: string, fallbackName: string): Promise<void> {
  const response = await fetch(path, { credentials: 'same-origin' })
  if (!response.ok) {
    let payload: unknown = null
    try { payload = await response.json() } catch { /* ignore */ }
    throw new ApiError(response.status, payload)
  }
  const blob = await response.blob()
  const disposition = response.headers.get('Content-Disposition') || ''
  const match = disposition.match(/filename="?([^";]+)"?/i)
  const filename = match?.[1] || fallbackName
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

export async function uploadImport(content: string, filename: string, idempotencyKey: string): Promise<unknown> {
  return post('/api/imports/orders/preview', { content, filename, idempotency_key: idempotencyKey })
}
