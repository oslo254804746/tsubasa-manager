<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">运行日志</h1>
        <p class="tm-page-sub">实时查看脱敏后的管理器与各 Yamabiko 实例日志（密码、密钥与 Token 已自动掩码）</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <n-select v-model:value="selectedNodeId" :options="nodeOptions" size="small" style="width: 200px" @update:value="load" />
        <n-input v-model:value="keyword" placeholder="过滤关键字" clearable size="small" style="width: 180px" />
        <n-checkbox v-model:checked="autoScroll">自动滚动</n-checkbox>
        <n-button size="small" :loading="downloading" @click="download">下载</n-button>
        <n-button size="small" type="error" @click="clear">清空</n-button>
      </div>
    </div>

    <div ref="logBox" class="tm-log-box tm-scrollbar" style="height: calc(100vh - 210px); min-height: 400px">
      <div v-if="filtered.length === 0" class="text-slate-500">暂无日志记录</div>
      <div v-for="(l, idx) in filtered" :key="idx" class="whitespace-pre-wrap break-all">
        <span class="text-slate-500">{{ formatTime(l.timestamp) }}</span>
        <span
          class="mx-1.5 font-semibold"
          :style="{ color: l.level === 'error' ? '#f87171' : l.level === 'warn' ? '#fbbf24' : '#38bdf8' }"
        >[{{ l.level }}]</span>
        <span class="text-teal-400 mr-1.5">[{{ l.source }}]</span>
        <span>{{ l.message }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useMessage } from 'naive-ui'
import { api, apiFetchBlob, formatTime } from '@/api/client'
import { useAppStore } from '@/stores/app'
import type { LogEntry } from '@/types'

const store = useAppStore()
const message = useMessage()
const selectedNodeId = ref<number>(0)
const keyword = ref('')
const autoScroll = ref(true)
const downloading = ref(false)
const logs = ref<LogEntry[]>([])
const logBox = ref<HTMLElement | null>(null)

const nodeOptions = computed(() => [
  { label: '全部日志', value: 0 },
  ...store.nodes.map((n) => ({ label: `节点 · ${n.name}`, value: n.id })),
])

const filtered = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return logs.value.filter((l) => {
    if (selectedNodeId.value > 0 && l.node_id !== selectedNodeId.value) return false
    if (!q) return true
    return l.message.toLowerCase().includes(q) || l.source.toLowerCase().includes(q)
  })
})

function scrollToBottom() {
  if (!autoScroll.value || !logBox.value) return
  nextTick(() => {
    if (logBox.value) logBox.value.scrollTop = logBox.value.scrollHeight
  })
}

async function load() {
  logs.value = await api.get<LogEntry[]>(`/logs?node_id=${selectedNodeId.value}&limit=400`)
  scrollToBottom()
}

async function clear() {
  await api.del(`/logs?node_id=${selectedNodeId.value}`)
  logs.value = []
  message.success('日志已清空')
}

async function download() {
  downloading.value = true
  try {
    const blob = await apiFetchBlob(`/logs/download?node_id=${selectedNodeId.value}`)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = selectedNodeId.value > 0 ? `node-${selectedNodeId.value}.log` : 'tsubasa-manager.log'
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch (e: any) {
    message.error(e?.message || '下载日志失败')
  } finally {
    downloading.value = false
  }
}

watch(
  () => store.liveLogs.length,
  () => {
    const last = store.liveLogs[store.liveLogs.length - 1]
    if (!last) return
    if (selectedNodeId.value === 0 || last.node_id === selectedNodeId.value) {
      logs.value.push(last)
      if (logs.value.length > 600) logs.value.shift()
      scrollToBottom()
    }
  }
)

onMounted(async () => {
  await store.refreshNodes().catch(() => {})
  await load().catch(() => {})
})
</script>
