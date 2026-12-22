<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">节点管理</h1>
        <p class="tm-page-sub">管理 Tsubasa 出口节点、自动端口分配、分享链接导入与启停控制</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <n-button size="small" @click="openImportModal">批量/链接导入</n-button>
        <n-button size="small" type="primary" @click="openCreateModal">新增节点</n-button>
      </div>
    </div>

    <!-- Filter & Batch Toolbar -->
    <div class="tm-card mb-4">
      <div class="flex flex-wrap items-center gap-2 justify-between">
        <div class="flex flex-wrap items-center gap-2">
          <n-input v-model:value="search" placeholder="搜索名称 / 地址 / 标签 / 端口" clearable size="small" style="width: 240px" />
          <n-select v-model:value="filterGroup" :options="groupOptions" clearable placeholder="全部分组" size="small" style="width: 140px" />
          <n-select v-model:value="filterState" :options="stateOptions" clearable placeholder="全部状态" size="small" style="width: 120px" />
          <n-select v-model:value="sortBy" :options="sortOptions" size="small" style="width: 130px" />
        </div>
        <div class="flex items-center gap-2">
          <n-radio-group v-model:value="viewMode" size="small">
            <n-radio-button value="table">表格</n-radio-button>
            <n-radio-button value="card">卡片</n-radio-button>
          </n-radio-group>
        </div>
      </div>

      <div v-if="selectedIds.length > 0" class="flex flex-wrap items-center gap-2 mt-3 pt-3 border-t" style="border-color: var(--tm-border)">
        <span class="text-xs" style="color: var(--tm-text-secondary)">已选 {{ selectedIds.length }} 项：</span>
        <n-button size="tiny" type="success" @click="batchAction('start')">批量启动</n-button>
        <n-button size="tiny" @click="batchAction('stop')">批量停止</n-button>
        <n-button size="tiny" @click="batchAction('restart')">批量重启</n-button>
        <n-button size="tiny" type="error" @click="confirmBatchDelete">批量删除</n-button>
        <n-button size="tiny" text @click="selectedIds = []">取消选择</n-button>
      </div>
    </div>

    <!-- Table View -->
    <div v-if="viewMode === 'table'" class="tm-card overflow-x-auto">
      <n-empty v-if="filteredNodes.length === 0" description="暂无匹配节点，点击右上角新增或导入节点" />
      <table v-else class="w-full text-sm border-collapse min-w-[980px]">
        <thead>
          <tr class="text-left text-xs border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
            <th class="py-2 pr-2 w-8">
              <n-checkbox :checked="allSelected" @update:checked="toggleSelectAll" />
            </th>
            <th class="py-2 pr-3">节点名称 / 地区</th>
            <th class="py-2 pr-3">服务器地址</th>
            <th class="py-2 pr-3">本地端口</th>
            <th class="py-2 pr-3">状态</th>
            <th class="py-2 pr-3">延迟</th>
            <th class="py-2 pr-3">丢包（实测）</th>
            <th class="py-2 pr-3">路径</th>
            <th class="py-2 pr-3">速率 / 累计</th>
            <th class="py-2 text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="n in filteredNodes" :key="n.id" class="border-b hover:bg-black/5 dark:hover:bg-white/5" style="border-color: var(--tm-border)">
            <td class="py-2.5 pr-2">
              <n-checkbox :checked="selectedIds.includes(n.id)" @update:checked="(v: boolean) => toggleSelect(n.id, v)" />
            </td>
            <td class="py-2.5 pr-3">
              <div class="font-medium flex items-center gap-1.5">
                <span>{{ regionFlag(n.region) }}</span>
                <span>{{ n.name }}</span>
                <n-tooltip v-if="n.import_warnings?.length">
                  <template #trigger>
                    <n-tag size="tiny" type="warning">提示</n-tag>
                  </template>
                  <div v-for="(w, i) in n.import_warnings" :key="i">{{ w }}</div>
                </n-tooltip>
              </div>
              <div class="flex flex-wrap gap-1 mt-1">
                <n-tag size="tiny" :bordered="false">{{ n.group_name }}</n-tag>
                <n-tag size="tiny" type="info" :bordered="false">{{ n.transport }}</n-tag>
                <n-tag v-for="t in n.tags" :key="t" size="tiny" :bordered="false">#{{ t }}</n-tag>
              </div>
            </td>
            <td class="py-2.5 pr-3 mono text-xs">{{ n.server_host }}:{{ n.server_port }}</td>
            <td class="py-2.5 pr-3 mono text-xs">{{ n.socks_port }}</td>
            <td class="py-2.5 pr-3">
              <n-tooltip v-if="n.runtime?.last_error">
                <template #trigger>
                  <n-tag size="small" :type="stateType(n.runtime?.state)">{{ stateLabel(n.runtime?.state) }}</n-tag>
                </template>
                {{ n.runtime.last_error }}
              </n-tooltip>
              <n-tag v-else size="small" :type="stateType(n.runtime?.state)">{{ stateLabel(n.runtime?.state) }}</n-tag>
            </td>
            <td class="py-2.5 pr-3 tabular-nums text-xs">
              <div>TCP: {{ n.last_tcp_ok === true ? `${n.last_tcp_rtt_ms} ms` : n.last_tcp_ok === false ? '失败' : (n.telemetry?.rtt_ms ? `${n.telemetry.rtt_ms.toFixed(0)} ms` : '-') }}</div>
              <div style="color: var(--tm-text-secondary)">UDP: {{ n.last_udp_ok === true ? `${n.last_udp_rtt_ms} ms` : n.last_udp_ok === false ? '失败' : '-' }}</div>
            </td>
            <td class="py-2.5 pr-3 tabular-nums text-xs">
              {{ n.telemetry ? `${n.telemetry.raw_loss_pct.toFixed(2)}%` : '-' }}
            </td>
            <td class="py-2.5 pr-3 tabular-nums text-xs">{{ n.telemetry?.path_count ?? n.paths }}</td>
            <td class="py-2.5 pr-3 tabular-nums text-xs">
              <div>↑{{ formatRate(n.telemetry?.rate_up ?? 0) }} ↓{{ formatRate(n.telemetry?.rate_down ?? 0) }}</div>
              <div style="color: var(--tm-text-secondary)">总 {{ formatBytes(n.total_bytes_up + n.total_bytes_down) }}</div>
            </td>
            <td class="py-2.5 text-right whitespace-nowrap">
              <n-space justify="end" size="small">
                <n-button v-if="n.runtime?.state !== 'running'" size="tiny" type="primary" :loading="busyId === n.id" @click="nodeOp(n.id, 'start')">启动</n-button>
                <n-button v-else size="tiny" :loading="busyId === n.id" @click="nodeOp(n.id, 'stop')">停止</n-button>
                <n-button size="tiny" :loading="testingId === n.id" @click="testNode(n.id)">测速</n-button>
                <n-button size="tiny" @click="openEditModal(n)">编辑</n-button>
                <n-dropdown :options="rowActions" @select="(k: string | number) => handleRowAction(k, n)">
                  <n-button size="tiny">更多</n-button>
                </n-dropdown>
              </n-space>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Card View -->
    <div v-else class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
      <n-empty v-if="filteredNodes.length === 0" class="col-span-full tm-card" description="暂无匹配节点" />
      <div v-for="n in filteredNodes" :key="n.id" class="tm-card flex flex-col gap-3">
        <div class="flex items-start justify-between gap-2">
          <div class="min-w-0">
            <div class="font-semibold text-sm truncate">{{ regionFlag(n.region) }} {{ n.name }}</div>
            <div class="mono text-xs mt-0.5 truncate" style="color: var(--tm-text-secondary)">{{ n.server_host }}:{{ n.server_port }}</div>
          </div>
          <n-tag size="small" :type="stateType(n.runtime?.state)">{{ stateLabel(n.runtime?.state) }}</n-tag>
        </div>
        <div class="grid grid-cols-3 gap-2 text-xs">
          <div class="p-2 rounded" style="background: var(--tm-surface-muted)">
            <div style="color: var(--tm-text-secondary)">本地端口</div>
            <div class="mono font-semibold mt-0.5">{{ n.socks_port }}</div>
          </div>
          <div class="p-2 rounded" style="background: var(--tm-surface-muted)">
            <div style="color: var(--tm-text-secondary)">延迟</div>
            <div class="tabular-nums font-semibold mt-0.5">{{ n.last_tcp_ok ? `${n.last_tcp_rtt_ms}ms` : '-' }}</div>
          </div>
          <div class="p-2 rounded" style="background: var(--tm-surface-muted)">
            <div style="color: var(--tm-text-secondary)">累计流量</div>
            <div class="tabular-nums font-semibold mt-0.5">{{ formatBytes(n.total_bytes_up + n.total_bytes_down) }}</div>
          </div>
        </div>
        <div class="flex flex-wrap gap-1">
          <n-tag size="tiny" :bordered="false">{{ n.group_name }}</n-tag>
          <n-tag size="tiny" type="info" :bordered="false">{{ n.transport }}</n-tag>
          <n-tag size="tiny" :bordered="false">paths={{ n.paths }}</n-tag>
          <n-tag v-if="n.fec_enabled" size="tiny" type="success" :bordered="false">FEC</n-tag>
        </div>
        <div class="flex justify-end gap-2 pt-2 border-t" style="border-color: var(--tm-border)">
          <n-button v-if="n.runtime?.state !== 'running'" size="tiny" type="primary" @click="nodeOp(n.id, 'start')">启动</n-button>
          <n-button v-else size="tiny" @click="nodeOp(n.id, 'stop')">停止</n-button>
          <n-button size="tiny" @click="testNode(n.id)">检测</n-button>
          <n-button size="tiny" @click="openEditModal(n)">编辑</n-button>
          <n-button size="tiny" @click="openShareModal(n)">分享</n-button>
        </div>
      </div>
    </div>

    <!-- Node Editor Modal (Basic / Advanced / TOML) -->
    <n-modal v-model:show="editorVisible" preset="card" :title="editingId ? '编辑节点' : '新增节点'" style="max-width: 760px">
      <n-tabs type="line" animated>
        <n-tab-pane name="basic" tab="基础配置">
          <n-alert type="info" class="mb-3" :show-icon="true">
            标记「服务端一致」的参数必须与远端 Tsubasa 出口保持相同；其余参数可按客户端网络独立调整。
          </n-alert>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <n-form-item label="节点名称"><n-input v-model:value="form.name" placeholder="例如：🇯🇵 日本东京-Tsubasa" /></n-form-item>
            <n-form-item label="所属分组"><n-input v-model:value="form.group_name" placeholder="默认分组" /></n-form-item>
            <n-form-item label="服务器地址（服务端一致）"><n-input v-model:value="form.server_host" placeholder="IP 或域名" /></n-form-item>
            <n-form-item label="服务器端口（服务端一致）"><n-input-number v-model:value="form.server_port" :min="1" :max="65535" class="w-full" /></n-form-item>
            <n-form-item :label="editingId ? '认证密码（留空保持不变，环境变量传递）' : '认证密码（服务端一致，环境变量传递）'" class="sm:col-span-2">
              <n-input v-model:value="form.password" type="password" show-password-on="click" placeholder="TSUBASA_PASSWORD" />
            </n-form-item>
            <n-form-item label="传输模式 transport（服务端一致）">
              <n-select v-model:value="form.transport" :options="transportOptions" />
            </n-form-item>
            <n-form-item label="多路径 paths（客户端可调，仅 UDP）">
              <n-input-number v-model:value="form.paths" :min="1" :max="16" class="w-full" />
            </n-form-item>
            <n-form-item label="标签（逗号分隔）">
              <n-input v-model:value="tagsInput" placeholder="高速, 游戏, 东京" />
            </n-form-item>
            <n-form-item label="备注">
              <n-input v-model:value="form.note" placeholder="可选备注" />
            </n-form-item>
          </div>
          <div class="flex flex-wrap gap-6 mt-2">
            <n-checkbox v-model:checked="form.obfs_enabled">外层混淆 obfs（服务端一致，与 look 互斥）</n-checkbox>
            <n-checkbox v-model:checked="form.fec_enabled">前向纠错 FEC（服务端一致）</n-checkbox>
            <n-checkbox v-model:checked="form.enabled">启用节点</n-checkbox>
          </div>
        </n-tab-pane>

        <n-tab-pane name="advanced" tab="高级参数">
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <n-form-item label="伪装外观 look（服务端一致）">
              <n-select v-model:value="form.look" :options="lookOptions" />
            </n-form-item>
            <n-form-item label="look_name / SNI">
              <n-input v-model:value="form.look_name" placeholder="www.example.org" />
            </n-form-item>
            <n-form-item label="tcp_sni（无 look 时）">
              <n-input v-model:value="form.tcp_sni" placeholder="可选 TLS SNI" />
            </n-form-item>
            <n-form-item label="线路 MTU"><n-input-number v-model:value="form.mtu" :min="576" :max="9000" class="w-full" /></n-form-item>
            <n-form-item label="内层 TUN MTU"><n-input-number v-model:value="form.tun_mtu" :min="576" :max="9000" class="w-full" /></n-form-item>
            <n-form-item label="内层地址 tun_addr"><n-input v-model:value="form.tun_addr" placeholder="10.9.0.2/24" /></n-form-item>
            <n-form-item label="FEC gen"><n-input-number v-model:value="form.fec_gen" :min="1" :max="128" class="w-full" /></n-form-item>
            <n-form-item label="FEC min"><n-input-number v-model:value="form.fec_min" :min="0" :max="32" class="w-full" /></n-form-item>
            <n-form-item label="FEC target（残余目标）"><n-input-number v-model:value="form.fec_target" :step="0.001" :min="0" :max="0.5" class="w-full" /></n-form-item>
            <n-form-item label="keepalive"><n-input v-model:value="form.keepalive" placeholder="15s" /></n-form-item>
            <n-form-item label="reorder_hold"><n-input v-model:value="form.reorder_hold" placeholder="40ms" /></n-form-item>
            <n-form-item label="reorder_depth"><n-input-number v-model:value="form.reorder_depth" :min="0" :max="65536" class="w-full" /></n-form-item>
            <n-form-item label="max_rate"><n-input v-model:value="form.max_rate" placeholder="如 30M" /></n-form-item>
            <n-form-item label="conn_window"><n-input v-model:value="form.conn_window" placeholder="如 32M" /></n-form-item>
            <n-form-item label="hop 会话轮换"><n-input v-model:value="form.hop" placeholder="如 10m" /></n-form-item>
            <n-form-item label="window"><n-input v-model:value="form.window" placeholder="auto" /></n-form-item>
            <n-form-item label="policy"><n-input v-model:value="form.policy" placeholder="auto" /></n-form-item>
            <n-form-item label="obfs_prefix">
              <n-select v-model:value="form.obfs_prefix" :options="[{ label: 'tls', value: 'tls' }, { label: 'none', value: 'none' }]" />
            </n-form-item>
          </div>
          <div class="flex flex-wrap gap-5 mt-2">
            <n-checkbox v-model:checked="form.fec_harq">FEC HARQ</n-checkbox>
            <n-checkbox v-model:checked="form.streams_tcp">streams.tcp（TCP 流化）</n-checkbox>
            <n-checkbox v-model:checked="form.streams_udp">streams.udp（关闭则走 IP 包纠错）</n-checkbox>
            <n-checkbox v-model:checked="form.reorder">reorder 重排序</n-checkbox>
            <n-checkbox v-model:checked="form.pmtu">PMTU 探测</n-checkbox>
            <n-checkbox v-model:checked="form.calibrate">calibrate 自校准</n-checkbox>
            <n-checkbox v-model:checked="form.cc_enabled">cc 拥塞控制（服务端一致）</n-checkbox>
            <n-checkbox v-model:checked="form.tcp_insecure">tcp_insecure</n-checkbox>
          </div>
        </n-tab-pane>

        <n-tab-pane v-if="editingId" name="toml" tab="生成 TOML 预览">
          <div class="mb-2 flex justify-between items-center">
            <span class="text-xs" style="color: var(--tm-text-secondary)">注意：服务器密码不包含在 TOML 中，由 Manager 通过 TSUBASA_PASSWORD 环境变量安全注入。</span>
            <n-button size="tiny" @click="loadNodeToml(editingId!)">刷新</n-button>
          </div>
          <pre class="tm-code-block max-h-80">{{ tomlPreview || '加载中...' }}</pre>
        </n-tab-pane>
      </n-tabs>

      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button @click="editorVisible = false">取消</n-button>
          <n-button type="primary" :loading="saving" @click="saveNode">保存节点</n-button>
        </div>
      </template>
    </n-modal>

    <!-- Batch Import Modal (URI / Base64 / TOML / QR Image) -->
    <n-modal v-model:show="importVisible" preset="card" title="导入节点（tsubasa:// / Base64 / TOML / 二维码图片）" style="max-width: 680px">
      <div class="flex flex-col gap-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <n-input v-model:value="importGroup" placeholder="可选：导入到指定分组" size="small" style="width: 220px" />
          <label class="cursor-pointer">
            <input type="file" accept="image/*" class="hidden" @change="decodeQrImage" />
            <n-button size="small" tag="span">从二维码图片识别</n-button>
          </label>
        </div>
        <n-input
          v-model:value="importContent"
          type="textarea"
          :rows="8"
          placeholder="粘贴单条或多行 tsubasa:// 链接、Base64 订阅内容，或 Yamabiko TOML 配置..."
        />
        <div v-if="importWarnings.length > 0">
          <n-alert type="warning" title="导入兼容性提示（参数未静默丢弃）">
            <ul class="m-0 pl-4 text-xs">
              <li v-for="(w, i) in importWarnings" :key="i">{{ w }}</li>
            </ul>
          </n-alert>
        </div>
        <div v-if="importPreviewCount !== null" class="text-xs" style="color: var(--tm-text-secondary)">
          已识别 {{ importPreviewCount }} 个节点，确认后将自动分配持久化 SOCKS5 端口。
        </div>
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button @click="previewImport">预览解析</n-button>
          <n-button type="primary" :loading="importing" @click="commitImport">确认导入</n-button>
        </div>
      </template>
    </n-modal>

    <!-- Share URI & QR Modal -->
    <n-modal v-model:show="shareVisible" preset="card" :title="`分享节点 · ${shareNodeName}`" style="max-width: 480px">
      <div class="flex flex-col items-center gap-3">
        <canvas ref="shareQrCanvas" class="rounded-lg bg-white p-2 border" style="border-color: var(--tm-border)"></canvas>
        <n-input :value="shareUri" type="textarea" :rows="3" readonly class="mono text-xs" />
        <n-button type="primary" block @click="copyShareUri">复制 tsubasa:// 分享链接</n-button>
      </div>
    </n-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useDialog, useMessage, type DropdownOption } from 'naive-ui'
import QRCode from 'qrcode'
import jsQR from 'jsqr'
import { useAppStore } from '@/stores/app'
import { api, copyText, formatBytes, formatRate, regionFlag } from '@/api/client'
import type { NodeItem, ProbeResult } from '@/types'

const store = useAppStore()
const message = useMessage()
const dialog = useDialog()

const search = ref('')
const filterGroup = ref<string | null>(null)
const filterState = ref<string | null>(null)
const sortBy = ref('id')
const viewMode = ref<'table' | 'card'>('table')
const selectedIds = ref<number[]>([])
const busyId = ref<number | null>(null)
const testingId = ref<number | null>(null)

const stateOptions = [
  { label: '运行中', value: 'running' },
  { label: '按需待机', value: 'sleeping' },
  { label: '已停止', value: 'stopped' },
  { label: '异常', value: 'error' },
]
const sortOptions = [
  { label: '默认顺序', value: 'id' },
  { label: '按名称', value: 'name' },
  { label: '按延迟', value: 'rtt' },
  { label: '按端口', value: 'port' },
  { label: '按流量', value: 'traffic' },
]
const transportOptions = [
  { label: 'udp（推荐）', value: 'udp' },
  { label: 'tcp', value: 'tcp' },
  { label: 'auto（UDP 优先，回退 TCP）', value: 'auto' },
  { label: 'faketcp', value: 'faketcp' },
  { label: 'faketcp-auto', value: 'faketcp-auto' },
]
const lookOptions = [
  { label: '无（使用 obfs）', value: '' },
  { label: 'quic（UDP 类传输）', value: 'quic' },
  { label: 'tls（TCP 类传输）', value: 'tls' },
]
const rowActions: DropdownOption[] = [
  { label: '重启节点', key: 'restart' },
  { label: '分享 / 二维码', key: 'share' },
  { label: '复制节点', key: 'duplicate' },
  { label: '删除节点', key: 'delete' },
]

const groupOptions = computed(() => {
  const gs = Array.from(new Set(store.nodes.map((n) => n.group_name).filter(Boolean)))
  return gs.map((g) => ({ label: g, value: g }))
})

const filteredNodes = computed(() => {
  const q = search.value.trim().toLowerCase()
  let list = store.nodes.filter((n) => {
    if (filterGroup.value && n.group_name !== filterGroup.value) return false
    if (filterState.value && (n.runtime?.state || 'stopped') !== filterState.value) return false
    if (!q) return true
    return (
      n.name.toLowerCase().includes(q) ||
      n.server_host.toLowerCase().includes(q) ||
      String(n.socks_port).includes(q) ||
      (n.tags || []).some((t) => t.toLowerCase().includes(q))
    )
  })
  list = [...list]
  if (sortBy.value === 'name') list.sort((a, b) => a.name.localeCompare(b.name))
  else if (sortBy.value === 'port') list.sort((a, b) => a.socks_port - b.socks_port)
  else if (sortBy.value === 'rtt') list.sort((a, b) => (a.last_tcp_rtt_ms || 99999) - (b.last_tcp_rtt_ms || 99999))
  else if (sortBy.value === 'traffic') list.sort((a, b) => (b.total_bytes_up + b.total_bytes_down) - (a.total_bytes_up + a.total_bytes_down))
  return list
})

const allSelected = computed(() => filteredNodes.value.length > 0 && filteredNodes.value.every((n) => selectedIds.value.includes(n.id)))

function toggleSelect(id: number, checked: boolean) {
  if (checked && !selectedIds.value.includes(id)) selectedIds.value.push(id)
  if (!checked) selectedIds.value = selectedIds.value.filter((x) => x !== id)
}

function toggleSelectAll(checked: boolean) {
  selectedIds.value = checked ? filteredNodes.value.map((n) => n.id) : []
}

function stateType(st?: string): 'success' | 'info' | 'error' | 'warning' | 'default' {
  if (st === 'running') return 'success'
  if (st === 'starting') return 'warning'
  if (st === 'sleeping') return 'info'
  if (st === 'error') return 'error'
  return 'default'
}

function stateLabel(st?: string): string {
  const m: Record<string, string> = { running: '运行中', starting: '启动中', sleeping: '按需待机', error: '异常', stopped: '已停止' }
  return m[st || 'stopped'] || '已停止'
}

async function nodeOp(id: number, op: 'start' | 'stop' | 'restart') {
  busyId.value = id
  try {
    await api.post(`/nodes/${id}/${op}`)
    message.success(op === 'start' ? '节点已启动' : op === 'stop' ? '节点已停止' : '节点已重启')
    await store.refreshNodes()
  } catch (e: any) {
    message.error(e.message || '操作失败')
  } finally {
    busyId.value = null
  }
}

async function testNode(id: number) {
  testingId.value = id
  try {
    const res = await api.post<ProbeResult>(`/nodes/${id}/test`, {})
    const parts = [
      res.tcp_ok ? `TCP ${res.tcp_rtt_ms}ms` : `TCP 失败(${res.tcp_error || ''})`,
      res.udp_ok ? `UDP ${res.udp_rtt_ms}ms` : `UDP 失败(${res.udp_error || ''})`,
    ]
    if (res.tcp_ok) message.success(parts.join(' · '))
    else message.warning(parts.join(' · '))
    await store.refreshNodes()
  } catch (e: any) {
    message.error(e.message || '检测失败')
  } finally {
    testingId.value = null
  }
}

async function batchAction(action: 'start' | 'stop' | 'restart' | 'delete') {
  try {
    await api.post('/nodes/batch', { ids: selectedIds.value, action })
    message.success('批量操作已执行')
    selectedIds.value = []
    await store.refreshNodes()
  } catch (e: any) {
    message.error(e.message || '批量操作失败')
  }
}

function confirmBatchDelete() {
  dialog.warning({
    title: '确认批量删除',
    content: `确定删除选中的 ${selectedIds.value.length} 个节点并回收端口吗？`,
    positiveText: '确认删除',
    negativeText: '取消',
    onPositiveClick: () => batchAction('delete'),
  })
}

async function handleRowAction(key: string | number, n: NodeItem) {
  if (key === 'restart') await nodeOp(n.id, 'restart')
  else if (key === 'share') await openShareModal(n)
  else if (key === 'duplicate') {
    await api.post(`/nodes/${n.id}/duplicate`)
    message.success('节点已复制')
    await store.refreshNodes()
  } else if (key === 'delete') {
    dialog.warning({
      title: '删除节点',
      content: `确定删除「${n.name}」并停止对应进程吗？`,
      positiveText: '删除',
      negativeText: '取消',
      onPositiveClick: async () => {
        await api.del(`/nodes/${n.id}`)
        message.success('节点已删除')
        await store.refreshNodes()
      },
    })
  }
}

// --- Editor ---
const editorVisible = ref(false)
const editingId = ref<number | null>(null)
const saving = ref(false)
const tomlPreview = ref('')
const tagsInput = ref('')

function emptyForm() {
  return {
    name: '',
    group_name: '默认分组',
    note: '',
    enabled: true,
    server_host: '',
    server_port: 15300,
    password: '',
    transport: 'udp',
    obfs_enabled: true,
    obfs_prefix: 'tls',
    look: '',
    look_name: '',
    tcp_sni: '',
    tcp_insecure: false,
    fec_enabled: true,
    cc_enabled: false,
    paths: 1,
    mtu: 1452,
    tun_mtu: 1380,
    tun_addr: '10.9.0.2/24',
    fec_gen: 16,
    fec_min: 1,
    fec_target: 0.001,
    fec_harq: true,
    streams_tcp: true,
    streams_udp: false,
    reorder: true,
    reorder_hold: '',
    reorder_depth: 0,
    keepalive: '15s',
    pmtu: true,
    calibrate: true,
    window: 'auto',
    policy: 'auto',
    max_rate: '',
    conn_window: '',
    hop: '',
    apps_smart_dns: '1.1.1.1',
  }
}

const form = ref(emptyForm())

function openCreateModal() {
  editingId.value = null
  form.value = emptyForm()
  tagsInput.value = ''
  tomlPreview.value = ''
  editorVisible.value = true
}

function openEditModal(n: NodeItem) {
  editingId.value = n.id
  form.value = { ...emptyForm(), ...n, password: '' }
  tagsInput.value = (n.tags || []).join(', ')
  editorVisible.value = true
  loadNodeToml(n.id)
}

async function loadNodeToml(id: number) {
  tomlPreview.value = '加载中...'
  try {
    const res = await api.get<{ toml: string }>(`/nodes/${id}/toml`)
    tomlPreview.value = res.toml
  } catch (e: any) {
    tomlPreview.value = `无法生成 TOML：${e.message}`
  }
}

async function saveNode() {
  saving.value = true
  try {
    const payload = {
      ...form.value,
      tags: tagsInput.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean),
    }
    if (editingId.value) {
      await api.put(`/nodes/${editingId.value}`, payload)
      message.success('节点已更新')
    } else {
      await api.post('/nodes', payload)
      message.success('节点已创建并分配端口')
    }
    editorVisible.value = false
    await store.refreshNodes()
  } catch (e: any) {
    message.error(e.message || '保存失败')
  } finally {
    saving.value = false
  }
}

// --- Import ---
const importVisible = ref(false)
const importContent = ref('')
const importGroup = ref('')
const importWarnings = ref<string[]>([])
const importPreviewCount = ref<number | null>(null)
const importing = ref(false)

function openImportModal() {
  importContent.value = ''
  importWarnings.value = []
  importPreviewCount.value = null
  importVisible.value = true
}

async function previewImport() {
  try {
    const res = await api.post<{ count: number; warnings: string[]; nodes: Array<{ warnings?: string[] }> }>('/nodes/import', {
      content: importContent.value,
      group_name: importGroup.value,
      preview: true,
    })
    importPreviewCount.value = res.count
    const ws = [...(res.warnings || [])]
    for (const item of res.nodes || []) {
      if (item.warnings?.length) ws.push(...item.warnings)
    }
    importWarnings.value = ws
  } catch (e: any) {
    message.error(e.message || '解析失败')
  }
}

async function commitImport() {
  importing.value = true
  try {
    const res = await api.post<{ count: number; warnings: string[] }>('/nodes/import', {
      content: importContent.value,
      group_name: importGroup.value,
      preview: false,
    })
    message.success(`成功导入 ${res.count} 个节点`)
    importVisible.value = false
    await store.refreshNodes()
  } catch (e: any) {
    message.error(e.message || '导入失败')
  } finally {
    importing.value = false
  }
}

async function decodeQrImage(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  try {
    const bmp = await createImageBitmap(file)
    const canvas = document.createElement('canvas')
    canvas.width = bmp.width
    canvas.height = bmp.height
    const ctx = canvas.getContext('2d')!
    ctx.drawImage(bmp, 0, 0)
    const imgData = ctx.getImageData(0, 0, bmp.width, bmp.height)
    const code = jsQR(imgData.data, bmp.width, bmp.height)
    if (!code?.data) {
      message.warning('未在图片中识别到二维码')
      return
    }
    importContent.value = importContent.value ? `${importContent.value}\n${code.data}` : code.data
    message.success('二维码识别成功')
  } catch (e: any) {
    message.error('图片解析失败: ' + e.message)
  } finally {
    input.value = ''
  }
}

// --- Share ---
const shareVisible = ref(false)
const shareNodeName = ref('')
const shareUri = ref('')
const shareQrCanvas = ref<HTMLCanvasElement | null>(null)

async function openShareModal(n: NodeItem) {
  try {
    const res = await api.get<{ uri: string; name: string }>(`/nodes/${n.id}/share`)
    shareNodeName.value = res.name
    shareUri.value = res.uri
    shareVisible.value = true
    await nextTick()
    if (shareQrCanvas.value) {
      await QRCode.toCanvas(shareQrCanvas.value, res.uri, { width: 220, margin: 1 })
    }
  } catch (e: any) {
    message.error(e.message || '获取分享链接失败')
  }
}

async function copyShareUri() {
  if (await copyText(shareUri.value)) message.success('已复制分享链接')
}

onMounted(() => {
  store.refreshNodes().catch(() => {})
})
</script>
