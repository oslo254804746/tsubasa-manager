<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">网络监控</h1>
        <p class="tm-page-sub">查看真实 RTT、丢包估计、FEC 重建统计、多路径状态与主动连通性测速</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <n-select v-model:value="selectedNodeId" :options="nodeOptions" size="small" style="width: 240px" @update:value="loadHistory" />
        <n-button size="small" :loading="probing" :disabled="!selectedNodeId" @click="runProbe">TCP/UDP 实测</n-button>
        <n-button size="small" type="primary" :loading="speeding" :disabled="!selectedNodeId" @click="runSpeed">下载测速</n-button>
      </div>
    </div>

    <n-alert type="info" class="mb-4" :show-icon="true">
      指标真实性说明：以下标「实测」的数值均直接读取自 Yamabiko 控制接口 <code>/status</code>；上游 v310.29 未单独暴露 HARQ 计数、底层冗余字节数与残余丢包计数器，绝不伪造。
    </n-alert>

    <!-- Selected Node Telemetry Cards -->
    <div v-if="selectedNode" class="grid grid-cols-2 md:grid-cols-4 gap-3 mb-4">
      <div class="tm-card">
        <div class="tm-kpi-label">入站原始丢包率 <n-tag size="tiny" type="success" :bordered="false">实测</n-tag></div>
        <div class="tm-kpi-value">{{ tel ? `${tel.raw_loss_pct.toFixed(2)}%` : '-' }}</div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">残余丢包率目标 <n-tag size="tiny" type="warning" :bordered="false">目标值</n-tag></div>
        <div class="tm-kpi-value">{{ selectedNode.fec_enabled ? `${(selectedNode.fec_target * 100).toFixed(3)}%` : 'FEC 关闭' }}</div>
        <div class="text-xs mt-1" style="color: var(--tm-text-secondary)">上游未暴露实测残余计数器</div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">FEC 重建 / 已交付 <n-tag size="tiny" type="success" :bordered="false">实测</n-tag></div>
        <div class="tm-kpi-value">{{ tel ? `${tel.recovered} / ${tel.delivered}` : '-' }}</div>
        <div class="text-xs mt-1" style="color: var(--tm-text-secondary)">
          恢复占比：{{ tel && tel.delivered > 0 ? `${(tel.fec_recovery_ratio * 100).toFixed(2)}%` : '-' }}
        </div>
      </div>
      <div class="tm-card">
        <div class="tm-kpi-label">后量子加密 / 有效载荷 <n-tag size="tiny" type="success" :bordered="false">实测</n-tag></div>
        <div class="text-lg font-bold mt-1">{{ tel ? (tel.secured ? '已启用 PQ' : '未协商') : '-' }}</div>
        <div class="text-xs mt-1" style="color: var(--tm-text-secondary)">
          冗余开销：上游未暴露原始线字节
        </div>
      </div>
    </div>

    <!-- Additional Tunnel Metrics -->
    <div v-if="tel" class="grid grid-cols-2 md:grid-cols-5 gap-3 mb-4 text-xs">
      <div class="tm-card"><div class="tm-kpi-label">当前 RTT</div><div class="font-bold text-base tabular-nums">{{ tel.rtt_ms.toFixed(1) }} ms</div></div>
      <div class="tm-card"><div class="tm-kpi-label">最小 RTT</div><div class="font-bold text-base tabular-nums">{{ tel.min_rtt_ms.toFixed(1) }} ms</div></div>
      <div class="tm-card"><div class="tm-kpi-label">估算带宽 BtlBw</div><div class="font-bold text-base tabular-nums">{{ tel.btlbw_mbps.toFixed(2) }} Mbps</div></div>
      <div class="tm-card"><div class="tm-kpi-label">MaxWire / 避让窗口</div><div class="font-bold text-base tabular-nums">{{ tel.max_wire }} ({{ tel.window_lo }}-{{ tel.window_hi }})</div></div>
      <div class="tm-card"><div class="tm-kpi-label">应用层累计流量</div><div class="font-bold text-sm tabular-nums">↑{{ formatBytes(tel.bytes_up) }} / ↓{{ formatBytes(tel.bytes_down) }}</div></div>
    </div>

    <!-- Charts -->
    <div class="grid grid-cols-1 xl:grid-cols-2 gap-4 mb-4">
      <div class="tm-card">
        <div class="font-semibold text-sm mb-2">RTT 与原始丢包率趋势</div>
        <div ref="rttChartEl" style="width: 100%; height: 260px"></div>
      </div>
      <div class="tm-card">
        <div class="font-semibold text-sm mb-2">节点实时速率（应用层载荷）</div>
        <div ref="rateChartEl" style="width: 100%; height: 260px"></div>
      </div>
    </div>

    <!-- Probe Result & Multi-path Table -->
    <div class="grid grid-cols-1 xl:grid-cols-2 gap-4">
      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">最近主动探测结果</div>
        <div v-if="lastProbe" class="grid grid-cols-3 gap-3 text-sm">
          <div class="p-3 rounded-lg" style="background: var(--tm-surface-muted)">
            <div class="text-xs" style="color: var(--tm-text-secondary)">TCP 可用性</div>
            <div class="font-bold mt-1" :style="{ color: lastProbe.tcp_ok ? '#10b981' : '#ef4444' }">
              {{ lastProbe.tcp_ok ? `通 · ${lastProbe.tcp_rtt_ms} ms` : '失败' }}
            </div>
            <div v-if="lastProbe.tcp_error" class="text-xs mt-1 break-all">{{ lastProbe.tcp_error }}</div>
          </div>
          <div class="p-3 rounded-lg" style="background: var(--tm-surface-muted)">
            <div class="text-xs" style="color: var(--tm-text-secondary)">UDP ASSOCIATE</div>
            <div class="font-bold mt-1" :style="{ color: lastProbe.udp_ok ? '#10b981' : '#ef4444' }">
              {{ lastProbe.udp_ok ? `通 · ${lastProbe.udp_rtt_ms} ms` : '失败' }}
            </div>
            <div v-if="lastProbe.udp_error" class="text-xs mt-1 break-all">{{ lastProbe.udp_error }}</div>
          </div>
          <div class="p-3 rounded-lg" style="background: var(--tm-surface-muted)">
            <div class="text-xs" style="color: var(--tm-text-secondary)">下载测速</div>
            <div class="font-bold mt-1">
              {{ lastSpeed !== null ? `${lastSpeed.toFixed(2)} Mbps` : (selectedNode?.last_download_mbps ? `${selectedNode.last_download_mbps.toFixed(2)} Mbps` : '-') }}
            </div>
          </div>
        </div>
        <n-empty v-else description="点击右上角「TCP/UDP 实测」通过该节点发起真实请求" />
      </div>

      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">多路径状态（paths &gt; 1 时由 Yamabiko 上报）</div>
        <n-empty v-if="!tel?.paths?.length" description="当前为单路径模式或节点未运行" />
        <table v-else class="w-full text-xs border-collapse">
          <thead>
            <tr class="text-left border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
              <th class="py-1.5 pr-2">路径 ID</th>
              <th class="py-1.5 pr-2">状态</th>
              <th class="py-1.5 pr-2">RTT</th>
              <th class="py-1.5 pr-2">丢包率</th>
              <th class="py-1.5">发送 / 接收</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in tel.paths" :key="p.id" class="border-b" style="border-color: var(--tm-border)">
              <td class="py-1.5 pr-2 mono">#{{ p.id }}</td>
              <td class="py-1.5 pr-2">
                <n-tag size="tiny" :type="p.dead ? 'error' : p.active ? 'success' : 'default'">
                  {{ p.dead ? '失效' : p.active ? '主用' : '备用' }}
                </n-tag>
              </td>
              <td class="py-1.5 pr-2 tabular-nums">{{ p.rtt_ms }} ms</td>
              <td class="py-1.5 pr-2 tabular-nums">{{ p.loss !== undefined ? `${(p.loss * 100).toFixed(2)}%` : '采样中' }}</td>
              <td class="py-1.5 tabular-nums">{{ p.sent }} / {{ p.received }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useMessage } from 'naive-ui'
import * as echarts from 'echarts'
import { useAppStore } from '@/stores/app'
import { api, formatBytes } from '@/api/client'
import type { ProbeResult, TrafficSample } from '@/types'

const store = useAppStore()
const message = useMessage()
const selectedNodeId = ref<number | null>(null)
const samples = ref<TrafficSample[]>([])
const probing = ref(false)
const speeding = ref(false)
const lastProbe = ref<ProbeResult | null>(null)
const lastSpeed = ref<number | null>(null)

const rttChartEl = ref<HTMLElement | null>(null)
const rateChartEl = ref<HTMLElement | null>(null)
let rttChart: echarts.ECharts | null = null
let rateChart: echarts.ECharts | null = null

const nodeOptions = computed(() => store.nodes.map((n) => ({ label: `${n.name} (:${n.socks_port})`, value: n.id })))
const selectedNode = computed(() => store.nodes.find((n) => n.id === selectedNodeId.value) || null)
const tel = computed(() => selectedNode.value?.telemetry || null)

function renderCharts() {
  const dark = store.darkMode
  const axisColor = dark ? '#64748b' : '#94a3b8'
  const textColor = dark ? '#cbd5e1' : '#334155'
  const xs = samples.value.map((s) => new Date(s.ts * 1000).toLocaleTimeString('zh-CN', { hour12: false }))

  if (rttChartEl.value) {
    if (!rttChart) rttChart = echarts.init(rttChartEl.value)
    rttChart.setOption({
      animation: false,
      tooltip: { trigger: 'axis' },
      legend: { top: 0, textStyle: { color: textColor } },
      grid: { left: 46, right: 46, top: 34, bottom: 26 },
      xAxis: { type: 'category', data: xs, axisLabel: { color: axisColor, fontSize: 11 } },
      yAxis: [
        { type: 'value', name: 'ms', axisLabel: { color: axisColor, fontSize: 11 }, splitLine: { lineStyle: { color: dark ? '#263140' : '#e2e8f0' } } },
        { type: 'value', name: '%', axisLabel: { color: axisColor, fontSize: 11 }, splitLine: { show: false } },
      ],
      series: [
        { name: 'RTT (ms)', type: 'line', showSymbol: false, data: samples.value.map((s) => s.rtt_ms), lineStyle: { color: '#0891b2' } },
        { name: '原始丢包 (%)', type: 'line', yAxisIndex: 1, showSymbol: false, data: samples.value.map((s) => s.loss_pct), lineStyle: { color: '#f59e0b' } },
      ],
    })
  }
  if (rateChartEl.value) {
    if (!rateChart) rateChart = echarts.init(rateChartEl.value)
    rateChart.setOption({
      animation: false,
      tooltip: { trigger: 'axis', valueFormatter: (v: number) => `${v} KB/s` },
      legend: { top: 0, textStyle: { color: textColor } },
      grid: { left: 48, right: 16, top: 34, bottom: 26 },
      xAxis: { type: 'category', data: xs, axisLabel: { color: axisColor, fontSize: 11 } },
      yAxis: { type: 'value', name: 'KB/s', axisLabel: { color: axisColor, fontSize: 11 }, splitLine: { lineStyle: { color: dark ? '#263140' : '#e2e8f0' } } },
      series: [
        { name: '上传', type: 'line', showSymbol: false, data: samples.value.map((s) => Number((s.rate_up / 1024).toFixed(2))), lineStyle: { color: '#0891b2' } },
        { name: '下载', type: 'line', showSymbol: false, data: samples.value.map((s) => Number((s.rate_down / 1024).toFixed(2))), lineStyle: { color: '#10b981' } },
      ],
    })
  }
}

async function loadHistory() {
  if (!selectedNodeId.value) return
  lastProbe.value = null
  lastSpeed.value = null
  samples.value = await api.get<TrafficSample[]>(`/telemetry/history?node_id=${selectedNodeId.value}&minutes=60`)
  renderCharts()
}

async function runProbe() {
  if (!selectedNodeId.value) return
  probing.value = true
  try {
    lastProbe.value = await api.post<ProbeResult>(`/nodes/${selectedNodeId.value}/test`, {})
    message.success('真实代理连通性探测完成')
    await store.refreshNodes()
  } catch (e: any) {
    message.error(e.message || '探测失败')
  } finally {
    probing.value = false
  }
}

async function runSpeed() {
  if (!selectedNodeId.value) return
  speeding.value = true
  try {
    const res = await api.post<{ download_mbps: number }>(`/nodes/${selectedNodeId.value}/speedtest`, {})
    lastSpeed.value = res.download_mbps
    message.success(`测速完成: ${res.download_mbps.toFixed(2)} Mbps`)
    await store.refreshNodes()
  } catch (e: any) {
    message.error(e.message || '测速失败')
  } finally {
    speeding.value = false
  }
}

watch(() => store.darkMode, renderCharts)
watch(() => store.overview?.ts, () => {
  if (tel.value && selectedNodeId.value) {
    samples.value.push({
      id: Date.now(),
      node_id: selectedNodeId.value,
      ts: Math.floor(Date.now() / 1000),
      bytes_up: tel.value.bytes_up,
      bytes_down: tel.value.bytes_down,
      rate_up: tel.value.rate_up,
      rate_down: tel.value.rate_down,
      rtt_ms: tel.value.rtt_ms,
      loss_pct: tel.value.raw_loss_pct,
      delivered: tel.value.delivered,
      recovered: tel.value.recovered,
    })
    if (samples.value.length > 180) samples.value.shift()
    renderCharts()
  }
})

function onResize() {
  rttChart?.resize()
  rateChart?.resize()
}

onMounted(async () => {
  await store.refreshNodes()
  const running = store.nodes.find((n) => n.runtime?.state === 'running')
  selectedNodeId.value = running?.id ?? store.nodes[0]?.id ?? null
  if (selectedNodeId.value) await loadHistory()
  window.addEventListener('resize', onResize)
})

onUnmounted(() => {
  window.removeEventListener('resize', onResize)
  rttChart?.dispose()
  rateChart?.dispose()
})
</script>
