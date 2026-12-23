import { ref } from 'vue'
import type { BackendProfile } from '@/types'

export const BACKENDS_STORAGE_KEY = 'tsubasa_backends'
export const ACTIVE_BACKEND_ID_KEY = 'tsubasa_active_backend_id'

export function normalizeBaseUrl(raw: string): string {
  const trimmed = (raw || '').trim()
  if (!trimmed) return ''
  return trimmed.replace(/\/+$/, '')
}

export function buildApiUrl(baseUrl: string, path: string): string {
  const base = normalizeBaseUrl(baseUrl)
  const suffix = path.startsWith('/') ? path : `/${path}`
  return `${base}/api/v1${suffix}`
}

export function loadBackends(): BackendProfile[] {
  try {
    const raw = localStorage.getItem(BACKENDS_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed
      .filter((item): item is BackendProfile => item && typeof item === 'object' && typeof item.id === 'string')
      .map((item) => ({
        id: item.id,
        name: String(item.name || '').trim() || (item.baseUrl ? item.baseUrl : '当前主机 (同源)'),
        baseUrl: normalizeBaseUrl(String(item.baseUrl || '')),
        secret: String(item.secret || ''),
      }))
  } catch {
    return []
  }
}

export function saveBackends(list: BackendProfile[]): void {
  try {
    localStorage.setItem(BACKENDS_STORAGE_KEY, JSON.stringify(list))
  } catch {
    // ignore storage errors
  }
}

export function getActiveBackendId(): string {
  try {
    return localStorage.getItem(ACTIVE_BACKEND_ID_KEY) || ''
  } catch {
    return ''
  }
}

export function setActiveBackendId(id: string): void {
  try {
    if (id) localStorage.setItem(ACTIVE_BACKEND_ID_KEY, id)
    else localStorage.removeItem(ACTIVE_BACKEND_ID_KEY)
  } catch {
    // ignore storage errors
  }
}

export function getActiveBackend(): BackendProfile | null {
  const id = getActiveBackendId()
  if (!id) return null
  return loadBackends().find((b) => b.id === id) || null
}

export const configWriteFailed = ref(false)

let activeTarget: { baseUrl: string; secret: string } | null = null

export function setActiveConnection(baseUrl: string, secret: string): void {
  if (activeTarget?.baseUrl !== normalizeBaseUrl(baseUrl)) configWriteFailed.value = false
  activeTarget = {
    baseUrl: normalizeBaseUrl(baseUrl),
    secret: secret || '',
  }
}

export function clearActiveConnection(): void {
  configWriteFailed.value = false
  activeTarget = null
}

function currentTarget(): { baseUrl: string; secret: string } {
  if (activeTarget) return activeTarget
  const stored = getActiveBackend()
  if (stored) {
    return { baseUrl: normalizeBaseUrl(stored.baseUrl), secret: stored.secret || '' }
  }
  return { baseUrl: '', secret: '' }
}

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

let onUnauthorized: (() => void) | null = null
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function parseErrorResponse(resp: Response): Promise<string> {
  const text = await resp.text().catch(() => '')
  if (text) {
    try {
      const data = JSON.parse(text)
      if (data && typeof data === 'object' && typeof data.error === 'string' && data.error) {
        return data.error
      }
    } catch {
      return text.slice(0, 200)
    }
  }
  return `请求失败 (HTTP ${resp.status})`
}

export async function apiRequestWithTarget<T>(
  baseUrl: string,
  secret: string,
  path: string,
  init: RequestInit = {},
  options: { notifyUnauthorized?: boolean } = {}
): Promise<T> {
  const headers = new Headers(init.headers || {})
  const cleanSecret = (secret || '').trim()
  if (cleanSecret && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${cleanSecret}`)
  }
  if (init.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  const resp = await fetch(buildApiUrl(baseUrl, path), {
    ...init,
    headers,
    credentials: 'omit',
  })
  const persisted = resp.headers.get('X-Tsubasa-Config-Persisted')
  if (persisted !== null && activeTarget?.baseUrl === normalizeBaseUrl(baseUrl)) {
    configWriteFailed.value = persisted === 'false'
  }
  if (options.notifyUnauthorized && resp.status === 401 && !path.startsWith('/auth/')) {
    onUnauthorized?.()
  }
  const text = await resp.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = text
    }
  }
  if (!resp.ok) {
    const msg =
      data && typeof data === 'object' && 'error' in data && typeof (data as { error: unknown }).error === 'string'
        ? (data as { error: string }).error
        : `请求失败 (HTTP ${resp.status})`
    throw new ApiError(resp.status, msg)
  }
  return data as T
}

export async function apiRequest<T>(path: string, init: RequestInit = {}): Promise<T> {
  const target = currentTarget()
  return apiRequestWithTarget<T>(target.baseUrl, target.secret, path, init, { notifyUnauthorized: true })
}

export async function apiFetchBlob(path: string, signal?: AbortSignal): Promise<Blob> {
  const target = currentTarget()
  const headers = new Headers()
  const cleanSecret = (target.secret || '').trim()
  if (cleanSecret) {
    headers.set('Authorization', `Bearer ${cleanSecret}`)
  }
  const resp = await fetch(buildApiUrl(target.baseUrl, path), {
    method: 'GET',
    headers,
    credentials: 'omit',
    cache: 'no-store',
    signal,
  })
  if (resp.status === 401) {
    onUnauthorized?.()
  }
  if (!resp.ok) {
    throw new ApiError(resp.status, await parseErrorResponse(resp))
  }
  return resp.blob()
}

export interface SSEHandlers {
  onOpen?: () => void
  onEvent?: (event: string, data: string) => void
  onError?: (err: unknown) => void
}

function dispatchSSEBlock(block: string, handlers: SSEHandlers) {
  let eventName = 'message'
  const dataLines: string[] = []
  for (const rawLine of block.split('\n')) {
    if (!rawLine || rawLine.startsWith(':')) continue
    const sep = rawLine.indexOf(':')
    const field = sep === -1 ? rawLine : rawLine.slice(0, sep)
    const value = sep === -1 ? '' : rawLine.slice(sep + 1).replace(/^ /, '')
    if (field === 'event') {
      eventName = value || 'message'
    } else if (field === 'data') {
      dataLines.push(value)
    }
  }
  if (dataLines.length > 0) {
    handlers.onEvent?.(eventName, dataLines.join('\n'))
  }
}

export async function streamSSE(path: string, handlers: SSEHandlers, signal: AbortSignal): Promise<void> {
  const target = currentTarget()
  const headers = new Headers({
    Accept: 'text/event-stream',
    'Cache-Control': 'no-cache',
  })
  const cleanSecret = (target.secret || '').trim()
  if (cleanSecret) {
    headers.set('Authorization', `Bearer ${cleanSecret}`)
  }

  const resp = await fetch(buildApiUrl(target.baseUrl, path), {
    method: 'GET',
    headers,
    credentials: 'omit',
    cache: 'no-store',
    signal,
  })
  if (resp.status === 401) {
    onUnauthorized?.()
    throw new ApiError(401, await parseErrorResponse(resp))
  }
  if (!resp.ok) {
    throw new ApiError(resp.status, await parseErrorResponse(resp))
  }
  if (!resp.body) {
    throw new Error('当前浏览器不支持 SSE 流式读取')
  }

  handlers.onOpen?.()

  const reader = resp.body.getReader()
  const decoder = new TextDecoder('utf-8')
  let buffer = ''
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n').replace(/\r/g, '\n')
      let boundary = buffer.indexOf('\n\n')
      while (boundary !== -1) {
        const block = buffer.slice(0, boundary)
        buffer = buffer.slice(boundary + 2)
        if (block.trim()) {
          dispatchSSEBlock(block, handlers)
        }
        boundary = buffer.indexOf('\n\n')
      }
    }
    buffer += decoder.decode().replace(/\r\n/g, '\n').replace(/\r/g, '\n')
    if (buffer.trim()) {
      dispatchSSEBlock(buffer, handlers)
    }
  } finally {
    try {
      reader.releaseLock()
    } catch {
      // ignore release errors
    }
  }
}

export const api = {
  get: <T>(path: string) => apiRequest<T>(path),
  post: <T>(path: string, body?: unknown) =>
    apiRequest<T>(path, { method: 'POST', body: body !== undefined ? JSON.stringify(body) : undefined }),
  put: <T>(path: string, body?: unknown) =>
    apiRequest<T>(path, { method: 'PUT', body: body !== undefined ? JSON.stringify(body) : undefined }),
  del: <T>(path: string) => apiRequest<T>(path, { method: 'DELETE' }),
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = bytes
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(2)} ${units[i]}`
}

export function formatRate(bytesPerSec: number): string {
  return `${formatBytes(bytesPerSec)}/s`
}

export function formatDuration(sec: number): string {
  if (!sec || sec <= 0) return '-'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  if (d > 0) return `${d}天 ${h}小时`
  if (h > 0) return `${h}时 ${m}分`
  if (m > 0) return `${m}分 ${s}秒`
  return `${s}秒`
}

export function formatTime(iso: string): string {
  if (!iso) return '-'
  try {
    return new Date(iso).toLocaleString('zh-CN', { hour12: false })
  } catch {
    return iso
  }
}

export function regionFlag(code: string): string {
  const map: Record<string, string> = {
    JP: '🇯🇵', US: '🇺🇸', HK: '🇭🇰', SG: '🇸🇬', TW: '🇹🇼',
    KR: '🇰🇷', GB: '🇬🇧', DE: '🇩🇪', FR: '🇫🇷', NL: '🇳🇱',
    CA: '🇨🇦', AU: '🇦🇺', CN: '🇨🇳',
  }
  return map[code?.toUpperCase()] || '🌐'
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  }
}
