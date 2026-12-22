import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api, setStoredToken } from '@/api/client'
import type { EventItem, LogEntry, NodeItem, OverviewSnapshot, RuntimeInfo } from '@/types'

export const useAppStore = defineStore('app', () => {
  const initialized = ref<boolean>(true)
  const authenticated = ref<boolean>(false)
  const authChecked = ref<boolean>(false)
  const darkMode = ref<boolean>(localStorage.getItem('tsubasa_theme') === 'dark')

  const engineReady = ref<boolean>(false)
  const engineVersion = ref<string>('')
  const overview = ref<OverviewSnapshot | null>(null)
  const nodes = ref<NodeItem[]>([])
  const events = ref<EventItem[]>([])
  const liveLogs = ref<LogEntry[]>([])
  const sseConnected = ref<boolean>(false)
  let sse: EventSource | null = null

  function applyTheme(dark: boolean) {
    darkMode.value = dark
    document.documentElement.classList.toggle('dark', dark)
    localStorage.setItem('tsubasa_theme', dark ? 'dark' : 'light')
  }

  function toggleTheme() {
    applyTheme(!darkMode.value)
  }

  async function checkAuth() {
    try {
      const res = await api.get<{ initialized: boolean; authenticated: boolean }>('/auth/status')
      initialized.value = res.initialized
      authenticated.value = res.authenticated
    } catch {
      authenticated.value = false
    } finally {
      authChecked.value = true
    }
  }

  async function setup(password: string) {
    const res = await api.post<{ token: string }>('/auth/setup', { password })
    setStoredToken(res.token)
    initialized.value = true
    authenticated.value = true
    connectSSE()
    await refreshOverview()
    await refreshNodes()
  }

  async function login(password: string) {
    const res = await api.post<{ token: string }>('/auth/login', { password })
    setStoredToken(res.token)
    authenticated.value = true
    connectSSE()
    await refreshOverview()
    await refreshNodes()
  }

  async function logout() {
    try {
      await api.post('/auth/logout')
    } catch {
      // ignore
    }
    disconnectSSE()
    setStoredToken('')
    authenticated.value = false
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

  function connectSSE() {
    if (sse) return
    sse = new EventSource('/api/v1/events')
    sse.onopen = () => {
      sseConnected.value = true
    }
    sse.onerror = () => {
      sseConnected.value = false
    }
    sse.addEventListener('overview', (e) => {
      try {
        const snap = JSON.parse((e as MessageEvent).data) as OverviewSnapshot
        overview.value = snap
        for (const n of nodes.value) {
          const tel = snap.nodes?.[String(n.id)]
          if (tel) n.telemetry = tel
        }
      } catch {
        // ignore
      }
    })
    sse.addEventListener('node_state', (e) => {
      try {
        const rt = JSON.parse((e as MessageEvent).data) as RuntimeInfo
        const target = nodes.value.find((n) => n.id === rt.node_id)
        if (target) target.runtime = rt
      } catch {
        // ignore
      }
    })
    sse.addEventListener('event', (e) => {
      try {
        const ev = JSON.parse((e as MessageEvent).data) as EventItem
        events.value = [ev, ...events.value].slice(0, 50)
      } catch {
        // ignore
      }
    })
    sse.addEventListener('log', (e) => {
      try {
        const entry = JSON.parse((e as MessageEvent).data) as LogEntry
        liveLogs.value.push(entry)
        if (liveLogs.value.length > 500) liveLogs.value.shift()
      } catch {
        // ignore
      }
    })
  }

  function disconnectSSE() {
    if (sse) {
      sse.close()
      sse = null
      sseConnected.value = false
    }
  }

  applyTheme(darkMode.value)

  return {
    initialized,
    authenticated,
    authChecked,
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
    checkAuth,
    setup,
    login,
    logout,
    refreshOverview,
    refreshNodes,
    connectSSE,
    disconnectSSE,
  }
})
