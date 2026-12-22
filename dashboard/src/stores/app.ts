import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import {
  ApiError,
  api,
  apiRequestWithTarget,
  clearActiveConnection,
  getActiveBackendId,
  loadBackends,
  normalizeBaseUrl,
  saveBackends,
  setActiveBackendId,
  setActiveConnection,
  streamSSE,
} from '@/api/client'
import type {
  AuthStatus,
  BackendMeta,
  BackendProfile,
  EventItem,
  LogEntry,
  NodeItem,
  OverviewSnapshot,
  RuntimeInfo,
} from '@/types'

function generateId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `be_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`
}

function deriveBackendName(baseUrl: string): string {
  const clean = normalizeBaseUrl(baseUrl)
  if (!clean) return '当前主机 (同源)'
  try {
    const u = new URL(clean)
    return u.host || clean
  } catch {
    return clean
  }
}

function isAuthStatus(v: unknown): v is AuthStatus {
  return !!v && typeof v === 'object' && typeof (v as AuthStatus).authenticated === 'boolean'
}

function isBackendMeta(v: unknown): v is BackendMeta {
  return !!v && typeof v === 'object' && (v as BackendMeta).status === 'ok'
}

export const useAppStore = defineStore('app', () => {
  const backends = ref<BackendProfile[]>(loadBackends())
  const activeBackendId = ref<string>(getActiveBackendId())
  const activeBackend = computed<BackendProfile | null>(
    () => backends.value.find((b) => b.id === activeBackendId.value) || null
  )

  const connected = ref<boolean>(false)
  const connectionChecked = ref<boolean>(false)
  const authMode = ref<'none' | 'secret'>('none')
  const meta = ref<BackendMeta | null>(null)
  const lastConnectError = ref<string>('')
  const darkMode = ref<boolean>(localStorage.getItem('tsubasa_theme') === 'dark')

  const engineReady = ref<boolean>(false)
  const engineVersion = ref<string>('')
  const overview = ref<OverviewSnapshot | null>(null)
  const nodes = ref<NodeItem[]>([])
  const events = ref<EventItem[]>([])
  const liveLogs = ref<LogEntry[]>([])
  const sseConnected = ref<boolean>(false)

  let sseAbort: AbortController | null = null
  let sseTimer: number | null = null
  let sseActive = false
  let sseAttempt = 0

  function applyTheme(dark: boolean) {
    darkMode.value = dark
    document.documentElement.classList.toggle('dark', dark)
    localStorage.setItem('tsubasa_theme', dark ? 'dark' : 'light')
  }

  function toggleTheme() {
    applyTheme(!darkMode.value)
  }

  function persistBackends(next: BackendProfile[]) {
    backends.value = next
    saveBackends(next)
  }

  function clearRuntimeData() {
    overview.value = null
    nodes.value = []
    events.value = []
    liveLogs.value = []
    meta.value = null
    engineReady.value = false
    engineVersion.value = ''
  }

  function upsertBackend(input: { id?: string; name?: string; baseUrl: string; secret: string }, matchByUrl = false): BackendProfile {
    const cleanUrl = normalizeBaseUrl(input.baseUrl)
    const cleanSecret = (input.secret || '').trim()
    const cleanName = (input.name || '').trim() || deriveBackendName(cleanUrl)
    const list = [...backends.value]

    let idx = -1
    if (input.id) {
      idx = list.findIndex((b) => b.id === input.id)
    }
    if (idx === -1 && matchByUrl) {
      idx = list.findIndex((b) => normalizeBaseUrl(b.baseUrl) === cleanUrl)
    }

    if (idx >= 0) {
      const updated: BackendProfile = {
        ...list[idx],
        name: cleanName,
        baseUrl: cleanUrl,
        secret: cleanSecret,
      }
      list[idx] = updated
      persistBackends(list)
      return updated
    }

    const created: BackendProfile = {
      id: input.id || generateId(),
      name: cleanName,
      baseUrl: cleanUrl,
      secret: cleanSecret,
    }
    list.unshift(created)
    persistBackends(list)
    return created
  }

  async function probeBackend(baseUrl: string, secret: string): Promise<{ status: AuthStatus; meta: BackendMeta }> {
    const cleanUrl = normalizeBaseUrl(baseUrl)
    const cleanSecret = (secret || '').trim()

    const status = await apiRequestWithTarget<AuthStatus>(cleanUrl, cleanSecret, '/auth/status')
    if (!isAuthStatus(status)) {
      throw new Error('目标地址未返回有效的 Tsubasa Manager /auth/status 响应')
    }
    if (!status.authenticated) {
      // Call /auth/login to obtain the exact backend error (e.g. invalid secret or non-loopback requirement)
      await apiRequestWithTarget(cleanUrl, cleanSecret, '/auth/login', {
        method: 'POST',
        body: JSON.stringify({ secret: cleanSecret }),
      })
    }
    const metaResp = await apiRequestWithTarget<BackendMeta>(cleanUrl, cleanSecret, '/meta')
    if (!isBackendMeta(metaResp)) {
      throw new Error('目标地址未返回有效的 /meta 响应')
    }
    return { status, meta: metaResp }
  }

  function applyConnectedState(profile: BackendProfile, status: AuthStatus, metaResp: BackendMeta) {
    disconnectSSE()
    clearRuntimeData()
    activeBackendId.value = profile.id
    setActiveBackendId(profile.id)
    setActiveConnection(profile.baseUrl, profile.secret)
    authMode.value = metaResp.auth_mode || status.auth_mode || 'none'
    meta.value = metaResp
    engineReady.value = Boolean(metaResp.engine_ready)
    engineVersion.value = metaResp.engine_version || ''
    connected.value = true
    connectionChecked.value = true
    lastConnectError.value = ''
  }

  async function connectWithProfile(
    input: { id?: string; name?: string; baseUrl: string; secret: string },
    options: { matchByUrl?: boolean } = {}
  ): Promise<BackendProfile> {
    const { status, meta: metaResp } = await probeBackend(input.baseUrl, input.secret)
    const saved = upsertBackend(input, Boolean(options.matchByUrl))
    applyConnectedState(saved, status, metaResp)
    connectSSE()
    await Promise.all([refreshOverview(), refreshNodes()]).catch(() => {})
    return saved
  }

  async function connectSavedBackend(id: string): Promise<BackendProfile> {
    const target = backends.value.find((b) => b.id === id)
    if (!target) {
      throw new Error('后端配置不存在')
    }
    const { status, meta: metaResp } = await probeBackend(target.baseUrl, target.secret)
    applyConnectedState(target, status, metaResp)
    connectSSE()
    await Promise.all([refreshOverview(), refreshNodes()]).catch(() => {})
    return target
  }

  function removeBackend(id: string) {
    const next = backends.value.filter((b) => b.id !== id)
    persistBackends(next)
    if (activeBackendId.value === id) {
      disconnect()
    }
  }

  function disconnect() {
    disconnectSSE()
    clearRuntimeData()
    clearActiveConnection()
    activeBackendId.value = ''
    setActiveBackendId('')
    connected.value = false
    connectionChecked.value = true
  }

  function extractUrlParams(): { api?: string; secret?: string; name?: string; found: boolean } {
    const searchParams = new URLSearchParams(window.location.search)
    const rawHash = window.location.hash || ''
    const qIdx = rawHash.indexOf('?')
    const hashParams = qIdx >= 0 ? new URLSearchParams(rawHash.slice(qIdx + 1)) : new URLSearchParams()

    const hasApi = searchParams.has('api') || hashParams.has('api')
    const hasSecret = searchParams.has('secret') || hashParams.has('secret')
    if (!hasApi && !hasSecret) return { found: false }

    const apiVal = searchParams.get('api') ?? hashParams.get('api') ?? ''
    const secretVal = searchParams.get('secret') ?? hashParams.get('secret') ?? ''
    const nameVal = searchParams.get('name') ?? hashParams.get('name') ?? ''

    // Clean credentials from address bar after capturing
    try {
      let cleanSearch = window.location.search
      if (searchParams.has('api') || searchParams.has('secret') || searchParams.has('name')) {
        searchParams.delete('api')
        searchParams.delete('secret')
        searchParams.delete('name')
        const s = searchParams.toString()
        cleanSearch = s ? `?${s}` : ''
      }
      let cleanHash = rawHash
      if (qIdx >= 0 && (hashParams.has('api') || hashParams.has('secret') || hashParams.has('name'))) {
        hashParams.delete('api')
        hashParams.delete('secret')
        hashParams.delete('name')
        const hs = hashParams.toString()
        cleanHash = hs ? `${rawHash.slice(0, qIdx)}?${hs}` : rawHash.slice(0, qIdx)
      }
      window.history.replaceState(null, '', `${window.location.pathname}${cleanSearch}${cleanHash}`)
    } catch {
      // ignore history errors
    }

    return { found: true, api: apiVal, secret: secretVal, name: nameVal }
  }

  async function initConnection(): Promise<boolean> {
    lastConnectError.value = ''
    try {
      // 1) Check URL params (?api=...&secret=..., search or hash query)
      const params = extractUrlParams()
      if (params.found) {
        try {
          await connectWithProfile(
            {
              name: params.name,
              baseUrl: params.api || '',
              secret: params.secret || '',
            },
            { matchByUrl: true }
          )
          return true
        } catch (e: unknown) {
          lastConnectError.value = e instanceof Error ? e.message : 'URL 参数自动连接失败'
          connected.value = false
          return false
        }
      }

      // 2) Try saved active backend
      const saved = backends.value.find((b) => b.id === activeBackendId.value)
      if (saved) {
        try {
          const { status, meta: metaResp } = await probeBackend(saved.baseUrl, saved.secret)
          applyConnectedState(saved, status, metaResp)
          return true
        } catch (e: unknown) {
          lastConnectError.value = e instanceof Error ? e.message : '连接已保存后端失败'
          connected.value = false
          return false
        }
      }

      // 3) Try same-origin /api/v1/auth/status (for /ui/ hosting)
      try {
        const status = await apiRequestWithTarget<AuthStatus>('', '', '/auth/status')
        if (isAuthStatus(status) && status.authenticated) {
          const metaResp = await apiRequestWithTarget<BackendMeta>('', '', '/meta')
          if (isBackendMeta(metaResp)) {
            const profile = upsertBackend(
              {
                id: 'same-origin',
                name: '当前主机 (同源)',
                baseUrl: '',
                secret: '',
              },
              true
            )
            applyConnectedState(profile, status, metaResp)
            return true
          }
        }
      } catch {
        // Same-origin backend is unavailable or requires secret; fall through to /connect
      }

      connected.value = false
      return false
    } finally {
      connectionChecked.value = true
    }
  }

  async function refreshMeta() {
    const res = await api.get<BackendMeta>('/meta')
    if (isBackendMeta(res)) {
      meta.value = res
      authMode.value = res.auth_mode
      engineReady.value = Boolean(res.engine_ready)
      engineVersion.value = res.engine_version || ''
    }
  }

  async function refreshOverview() {
    const res = await api.get<{
      snapshot: OverviewSnapshot
      events: EventItem[]
      engine_ready: boolean
      engine_version: string
    }>('/overview')
    overview.value = res.snapshot
    events.value = res.events || []
    engineReady.value = res.engine_ready
    engineVersion.value = res.engine_version
  }

  async function refreshNodes() {
    nodes.value = await api.get<NodeItem[]>('/nodes')
  }

  function handleSSEEvent(eventName: string, rawData: string) {
    try {
      if (eventName === 'overview') {
        const snap = JSON.parse(rawData) as OverviewSnapshot
        overview.value = snap
        for (const n of nodes.value) {
          const tel = snap.nodes?.[String(n.id)]
          if (tel) n.telemetry = tel
        }
      } else if (eventName === 'node_state') {
        const rt = JSON.parse(rawData) as RuntimeInfo
        const target = nodes.value.find((n) => n.id === rt.node_id)
        if (target) target.runtime = rt
      } else if (eventName === 'event') {
        const ev = JSON.parse(rawData) as EventItem
        events.value = [ev, ...events.value].slice(0, 50)
      } else if (eventName === 'log') {
        const entry = JSON.parse(rawData) as LogEntry
        liveLogs.value.push(entry)
        if (liveLogs.value.length > 500) liveLogs.value.shift()
      }
    } catch {
      // ignore malformed SSE payload
    }
  }

  async function runSSELoop() {
    while (sseActive && connected.value) {
      const controller = new AbortController()
      sseAbort = controller
      try {
        await streamSSE(
          '/events',
          {
            onOpen: () => {
              sseConnected.value = true
              sseAttempt = 0
            },
            onEvent: handleSSEEvent,
          },
          controller.signal
        )
        sseConnected.value = false
      } catch (err) {
        sseConnected.value = false
        if (controller.signal.aborted || !sseActive || !connected.value) {
          return
        }
        if (err instanceof ApiError && err.status === 401) {
          sseActive = false
          return
        }
      }
      if (!sseActive || !connected.value) return
      const delay = Math.min(15000, 1000 * Math.pow(2, sseAttempt))
      sseAttempt = Math.min(sseAttempt + 1, 6)
      await new Promise<void>((resolve) => {
        sseTimer = window.setTimeout(() => {
          sseTimer = null
          resolve()
        }, delay)
      })
    }
  }

  function connectSSE() {
    if (sseActive || !connected.value) return
    sseActive = true
    sseAttempt = 0
    void runSSELoop()
  }

  function disconnectSSE() {
    sseActive = false
    if (sseTimer !== null) {
      window.clearTimeout(sseTimer)
      sseTimer = null
    }
    if (sseAbort) {
      sseAbort.abort()
      sseAbort = null
    }
    sseConnected.value = false
  }

  function updateActiveBackendSecret(newSecret: string) {
    const id = activeBackendId.value
    if (!id) return
    const list = backends.value.map((b) => (b.id === id ? { ...b, secret: newSecret } : b))
    persistBackends(list)
    const cur = list.find((b) => b.id === id)
    if (cur) setActiveConnection(cur.baseUrl, cur.secret)
  }

  applyTheme(darkMode.value)

  return {
    backends,
    activeBackendId,
    activeBackend,
    connected,
    connectionChecked,
    authMode,
    meta,
    lastConnectError,
    darkMode,
    engineReady,
    engineVersion,
    overview,
    nodes,
    events,
    liveLogs,
    sseConnected,
    applyTheme,
    toggleTheme,
    initConnection,
    probeBackend,
    connectWithProfile,
    connectSavedBackend,
    removeBackend,
    disconnect,
    updateActiveBackendSecret,
    refreshMeta,
    refreshOverview,
    refreshNodes,
    connectSSE,
    disconnectSSE,
  }
})
