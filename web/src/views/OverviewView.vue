<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">概览</h1>
        <p class="tm-page-sub">节点运行状态、实时流量与 Tsubasa FEC 恢复概况</p>
      </div>
      <div class="flex items-center gap-2">
        <n-button size="small" @click="router.push({ name: 'nodes' })">管理节点</n-button>
        <n-button size="small" type="primary" @click="router.push({ name: 'distribution' })">订阅分发</n-button>
      </div>
    </div>

    <n-alert v-if="!store.engineReady" type="warning" class="mb-4" title="尚未检测到可用的 Yamabiko 引擎">
      请前往
      <n-button text type="primary" @click="router.push({ name: 'engine' })">引擎管理</n-button>
      一键下载校验官方 Yamabiko Release，或手动导入本地可执行文件路径。
    </n-alert>

    <!-- 6 KPI Cards -->
    <div class="grid grid-cols-2 md:grid-cols-3 xl:grid-cols-6 gap-3 mb-4">
      <div class="tm-card">
        <div class="tm-kpi-label">节点总数</div>
        <div class="tm-kpi-value">{{ snap?.total_nodes ?? store.nodes.length }}</div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">在线节点</div>
        <div class="tm-kpi-value" style="color: #10b981">
          {{ snap?.online_nodes ?? 0 }}
          <span v-if="(snap?.sleeping_nodes ?? 0) > 0" class="text-xs font-normal ml-1" style="color: var(--tm-text-secondary)">
            / 待机 {{ snap?.sleeping_nodes }}
          </span>
        </div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">当前上传</div>
        <div class="tm-kpi-value" style="color: #0891b2">{{ formatRate(snap?.rate_up ?? 0) }}</div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">当前下载</div>
        <div class="tm-kpi-value" style="color: #0284c7">{{ formatRate(snap?.rate_down ?? 0) }}</div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">今日流量（有效载荷）</div>
        <div class="tm-kpi-value">{{ formatBytes((snap?.today_up ?? 0) + (snap?.today_down ?? 0)) }}</div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">总内存占用</div>
        <div class="tm-kpi-value">{{ formatBytes(snap?.memory_bytes ?? 0) }}</div>
      </div>
    </div>

    <!-- Middle row: Chart + Health/FEC -->
    <div class="grid grid-cols-1 xl:grid-cols-3 gap-4 mb-4">
      <div class="tm-card xl:col-span-2">
        <div class="flex items-center justify-between mb-2">
          <div class="font-semibold text-sm">实时上下行流量曲线（应用层载荷）</div>
          <span class="text-xs" style="color: var(--tm-text-secondary)">最近 60 分钟</span>
        </div>
        <div ref="chartEl" style="width: 100%; height: 260px"></div>
      </div>

      <div class="tm-card flex flex-col gap-3">
        <div class="font-semibold text-sm">网络质量与 FEC 恢复情况</div>
        <div class="grid grid-cols-2 gap-3">
          <div class="p-3 rounded-lg" style="background: var(--tm-surface-muted)">
            <div class="text-xs" style="color: var(--tm-text-secondary)">平均 RTT</div>
            <div class="text-lg font-bold tabular-nums mt-1">
              {{ snap && snap.avg_rtt_ms > 0 ? `${snap.avg_rtt_ms.toFixed(1)} ms` : '-' }}
            </div>
          </div>
          <div class="p-3 rounded-lg" style="background: var(--tm-surface-muted)">
            <div class="text-xs" style="color: var(--tm-text-secondary)">入站原始丢包（实测）</div>
            <div class="text-lg font-bold tabular-nums mt-1">
              {{ snap && snap.online_nodes > 0 ? `${snap.avg_loss_pct.toFixed(2)}%` : '-' }}
            </div>
          </div>
          <div class="p-3 rounded-lg" style="background: var(--tm-surface-muted)">
            <div class="text-xs" style="color: var(--tm-text-secondary)">已交付数据报</div>
            <div class="text-lg font-bold tabular-nums mt-1">{{ (snap?.total_delivered ?? 0).toLocaleString() }}</div>
          </div>
          <div class="p-3 rounded-lg" style="background: var(--tm-surface-muted)">
            <div class="text-xs" style="color: var(--tm-text-secondary)">FEC 重建恢复</div>
            <div class="text-lg font-bold tabular-nums mt-1" style="color: #0891b2">
              {{ (snap?.total_recovered ?? 0).toLocaleString() }}
            </div>
          </div>
        </div>
        <div class="text-xs leading-relaxed" style="color: var(--tm-text-secondary)">
          数据来源：Yamabiko 控制接口 <code>/status</code>。当前上游 v310.29 未单独提供原始冗余字节数与残余丢包计数器，仪表盘仅展示实测值。
        </div>
        <div class="flex items-center justify-between pt-2 border-t text-xs" style="border-color: var(--tm-border)">
          <span>节点健康分布</span>
          <div class="flex gap-2">
            <n-tag size="tiny" type="success">在线 {{ snap?.online_nodes ?? 0 }}</n-tag>
            <n-tag size="tiny" type="info">待机 {{ snap?.sleeping_nodes ?? 0 }}</n-tag>
            <n-tag size="tiny" type="error">异常 {{ snap?.error_nodes ?? 0 }}</n-tag>
          </div>
        </div>
      </div>
    </div>

    <!-- Bottom row: Active & Error Nodes + Events -->
    <div class="grid grid-cols-1 xl:grid-cols-3 gap-4">
      <div class="tm-card xl:col-span-2">
        <div class="flex items-center justify-between mb-3">
          <div class="font-semibold text-sm">活跃 / 异常节点</div>
          <n-button text size="tiny" type="primary" @click="router.push({ name: 'nodes' })">查看全部</n-button>
        </div>
        <n-empty v-if="highlightNodes.length === 0" description="暂无活跃或异常节点，请先添加并启动节点" />
        <div v-else class="overflow-x-auto">
          <table class="w-full text-sm border-collapse">
            <thead>
              <tr class="text-left text-xs border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
                <th class="py-2 pr-3">节点</th>
                <th class="py-2 pr-3">状态</th>
                <th class="py-2 pr-3">本地端口</th>
                <th class="py-2 pr-3">RTT</th>
                <th class="py-2 pr-3">丢包（实测）</th>
                <th class="py-2">速率</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="n in highlightNodes" :key="n.id" class="border-b" style="border-color: var(--tm-border)">
                <td class="py-2 pr-3 font-medium">
                  {{ regionFlag(n.region) }} {{ n.name }}
                </td>
                <td class="py-2 pr-3">
                  <n-tag size="small" :type="stateType(n.runtime?.state)">{{ stateLabel(n.runtime?.state) }}</n-tag>
                </td>
                <td class="py-2 pr-3 mono text-xs">127.0.0.1:{{ n.socks_port }}</td>
                <td class="py-2 pr-3 tabular-nums">
                  {{ n.telemetry?.rtt_ms ? `${n.telemetry.rtt_ms.toFixed(1)} ms` : (n.last_tcp_ok ? `${n.last_tcp_rtt_ms} ms` : '-') }}
                </td>
                <td class="py-2 pr-3 tabular-nums">
                  {{ n.telemetry ? `${n.telemetry.raw_loss_pct.toFixed(2)}%` : '-' }}
                </td>
                <td class="py-2 tabular-nums text-xs">
                  ↑ {{ formatRate(n.telemetry?.rate_up ?? 0) }} / ↓ {{ formatRate(n.telemetry?.rate_down ?? 0) }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="tm-card">
        <div class="flex items-center justify-between mb-3">
          <div class="font-semibold text-sm">最近运行事件</div>
          <n-button text size="tiny" type="primary" @click="router.push({ name: 'logs' })">日志</n-button>
        </div>
        <n-empty v-if="store.events.length === 0" description="暂无运行事件" />
        <div v-else class="flex flex-col gap-2 max-h-64 overflow-y-auto tm-scrollbar">
          <div
            v-for="ev in store.events.slice(0, 12)"
            :key="ev.id"
            class="text-xs p-2 rounded-lg border"
            style="background: var(--tm-surface-muted); border-color: var(--tm-border)"
          >
            <div class="flex items-center justify-between gap-2 mb-1">
              <n-tag size="tiny" :type="ev.level === 'error' ? 'error' : ev.level === 'warn' ? 'warning' : 'info'">
                {{ ev.source }}
              </n-tag>
              <span style="color: var(--tm-text-secondary)">{{ formatTime(ev.created_at) }}</span>
            </div>
            <div class="break-words">{{ ev.message }}</div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import * as echarts from 'echarts'
import { useAppStore } from '@/stores/app'
import { api, formatBytes, formatRate, formatTime, regionFlag } from '@/api/client'
import type { TrafficSample } from '@/types'

const store = useAppStore()
const router = useRouter()
const chartEl = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null
const samples = ref<TrafficSample[]>([])

const snap = computed(() => store.overview)

const highlightNodes = computed(() => {
  const activeOrErr = store.nodes.filter((n) => n.runtime?.state === 'running' || n.runtime?.state === 'error' || n.runtime?.state === 'sleeping')
  return (activeOrErr.length > 0 ? activeOrErr : store.nodes).slice(0, 8)
})

function stateType(st?: string): 'success' | 'info' | 'error' | 'warning' | 'default' {
  if (st === 'running') return 'success'
  if (st === 'starting') return 'warning'
  if (st === 'sleeping') return 'info'
  if (st === 'error') return 'error'
  return 'default'
}

function stateLabel(st?: string): string {
  const map: Record<string, string> = {
    running: '运行中',
    starting: '启动中',
    sleeping: '按需待机',
    error: '异常',
    stopped: '已停止',
  }
  return map[st || 'stopped'] || '已停止'
}

function renderChart() {
  if (!chartEl.value) return
  if (!chart) {
    chart = echarts.init(chartEl.value)
  }
  const dark = store.darkMode
  const axisColor = dark ? '#64748b' : '#94a3b8'
  const textColor = dark ? '#cbd5e1' : '#334155'
  const xs = samples.value.map((s) => new Date(s.ts * 1000).toLocaleTimeString('zh-CN', { hour12: false }))
  const up = samples.value.map((s) => Number((s.rate_up / 1024).toFixed(2)))
  const down = samples.value.map((s) => Number((s.rate_down / 1024).toFixed(2)))

  chart.setOption({
    animation: false,
    tooltip: { trigger: 'axis', valueFormatter: (v: number) => `${v} KB/s` },
    legend: { top: 0, textStyle: { color: textColor } },
    grid: { left: 48, right: 16, top: 34, bottom: 26 },
    xAxis: { type: 'category', data: xs, axisLabel: { color: axisColor, fontSize: 11 }, boundaryGap: false },
    yAxis: {
      type: 'value',
      name: 'KB/s',
      nameTextStyle: { color: axisColor, fontSize: 11 },
      axisLabel: { color: axisColor, fontSize: 11 },
      splitLine: { lineStyle: { color: dark ? '#263140' : '#e2e8f0' } },
    },
    series: [
      {
        name: '上传',
        type: 'line',
        smooth: true,
        showSymbol: false,
        data: up,
        lineStyle: { color: '#0891b2', width: 2 },
        areaStyle: { color: 'rgba(8, 145, 178, 0.12)' },
      },
      {
        name: '下载',
        type: 'line',
        smooth: true,
        showSymbol: false,
        data: down,
        lineStyle: { color: '#10b981', width: 2 },
        areaStyle: { color: 'rgba(16, 185, 129, 0.12)' },
      },
    ],
  })
}

async function loadHistory() {
  try {
    samples.value = await api.get<TrafficSample[]>('/telemetry/history?node_id=0&minutes=60')
    renderChart()
  } catch {
    // ignore
  }
}

watch(
  () => store.overview?.ts,
  (ts) => {
    if (!ts || !store.overview) return
    samples.value.push({
      id: ts,
      node_id: 0,
      ts,
      bytes_up: store.overview.today_up,
      bytes_down: store.overview.today_down,
      rate_up: store.overview.rate_up,
      rate_down: store.overview.rate_down,
      rtt_ms: store.overview.avg_rtt_ms,
      loss_pct: store.overview.avg_loss_pct,
      delivered: store.overview.total_delivered,
      recovered: store.overview.total_recovered,
    })
    if (samples.value.length > 180) samples.value.shift()
    renderChart()
  }
)

watch(() => store.darkMode, renderChart)

function onResize() {
  chart?.resize()
}

onMounted(async () => {
  await Promise.all([store.refreshOverview(), store.refreshNodes(), loadHistory()])
  window.addEventListener('resize', onResize)
})

onUnmounted(() => {
  window.removeEventListener('resize', onResize)
  chart?.dispose()
  chart = null
})
</script>
