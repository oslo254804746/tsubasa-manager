<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">设备管理与局域网共享</h1>
        <p class="tm-page-sub">复用 Yamabiko 官方 <code>[socks-keys]</code> 热重载机制，支持设备独立密钥、订阅 Token 与一键吊销</p>
      </div>
      <n-button size="small" type="primary" @click="addVisible = true">添加授权设备</n-button>
    </div>

    <n-alert type="warning" class="mb-4" title="局域网传输安全限制">
      SOCKS5 代理段在局域网内<strong>未加密</strong>，仅适合可信家庭或办公内网。请勿将未认证的 SOCKS5 端口暴露到公网；建议为每台手机/电脑创建独立 <code>yb_...</code> 密钥。
    </n-alert>

    <!-- LAN Settings Card -->
    <div v-if="settings" class="tm-card mb-4">
      <div class="flex flex-wrap items-center justify-between gap-3 mb-3">
        <div class="flex items-center gap-3">
          <span class="font-semibold text-sm">局域网共享开关</span>
          <n-switch v-model:value="settings.lan_enabled" />
          <span class="text-xs" style="color: var(--tm-text-secondary)">
            {{ settings.lan_enabled ? '已开启（监听局域网网卡）' : '已关闭（仅监听 127.0.0.1）' }}
          </span>
        </div>
        <n-button size="small" type="primary" :loading="savingLAN" @click="saveLAN">保存并应用</n-button>
      </div>

      <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-3">
        <n-form-item label="绑定 IP">
          <n-input v-model:value="settings.lan_bind_addr" placeholder="0.0.0.0" size="small" />
        </n-form-item>
        <n-form-item label="发布地址（订阅中的 server）">
          <n-select
            v-model:value="settings.lan_publish_host"
            :options="nicOptions"
            filterable
            tag
            clearable
            placeholder="自动选择首选内网 IPv4"
            size="small"
          />
        </n-form-item>
        <n-form-item label="额外允许网段 socks.allow">
          <n-input v-model:value="allowText" placeholder="如 100.64.0.0/10" size="small" />
        </n-form-item>
        <n-form-item label="免密钥设备 socks.no-key">
          <n-input v-model:value="noKeyText" placeholder="如 192.168.1.50" size="small" />
        </n-form-item>
      </div>
    </div>

    <!-- Device Table -->
    <div class="tm-card overflow-x-auto">
      <n-empty v-if="devices.length === 0" description="暂无授权设备，点击右上角添加" />
      <table v-else class="w-full text-sm border-collapse min-w-[780px]">
        <thead>
          <tr class="text-left text-xs border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
            <th class="py-2 pr-3">设备名</th>
            <th class="py-2 pr-3">SOCKS 密钥 (yb_)</th>
            <th class="py-2 pr-3">状态</th>
            <th class="py-2 pr-3">最近使用</th>
            <th class="py-2 pr-3">备注</th>
            <th class="py-2 text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="d in devices" :key="d.id" class="border-b" style="border-color: var(--tm-border)">
            <td class="py-2.5 pr-3 font-medium">{{ d.name }}</td>
            <td class="py-2.5 pr-3 mono text-xs">
              {{ d.socks_key ? `${d.socks_key.slice(0, 8)}••••${d.socks_key.slice(-6)}` : '-' }}
            </td>
            <td class="py-2.5 pr-3">
              <n-tag size="small" :type="d.enabled ? 'success' : 'default'">{{ d.enabled ? '已启用' : '已禁用' }}</n-tag>
            </td>
            <td class="py-2.5 pr-3 text-xs">{{ formatTime(d.last_seen_at) }}</td>
            <td class="py-2.5 pr-3 text-xs">{{ d.note || '-' }}</td>
            <td class="py-2.5 text-right whitespace-nowrap">
              <n-space justify="end" size="small">
                <n-button size="tiny" type="primary" @click="showDetail(d)">详情 / 密钥</n-button>
                <n-button size="tiny" @click="toggleDevice(d)">{{ d.enabled ? '停用' : '启用' }}</n-button>
                <n-button size="tiny" @click="rotateDevice(d)">轮换密钥</n-button>
                <n-button size="tiny" type="error" @click="deleteDevice(d)">吊销</n-button>
              </n-space>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <n-modal v-model:show="addVisible" preset="card" title="添加授权设备" style="max-width: 440px">
      <n-form>
        <n-form-item label="设备名称（字母/数字/-/_）"><n-input v-model:value="newName" placeholder="例如：iphone-16" /></n-form-item>
        <n-form-item label="备注"><n-input v-model:value="newNote" placeholder="可选备注" /></n-form-item>
      </n-form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button @click="addVisible = false">取消</n-button>
          <n-button type="primary" @click="createDevice">生成密钥并保存</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="detailVisible" preset="card" :title="`设备凭据 · ${detailDev?.name}`" style="max-width: 560px">
      <div v-if="detailDev" class="flex flex-col gap-3">
        <div>
          <div class="text-xs mb-1" style="color: var(--tm-text-secondary)">SOCKS5 / HTTP 代理密码（用户名填设备名 {{ detailDev.name }} 或任意值）</div>
          <div class="flex gap-2">
            <n-input :value="detailDev.socks_key" readonly class="mono text-xs" />
            <n-button @click="doCopy(detailDev.socks_key, 'SOCKS 密钥')">复制</n-button>
          </div>
        </div>
        <div>
          <div class="text-xs mb-1" style="color: var(--tm-text-secondary)">独立订阅 Token</div>
          <div class="flex gap-2">
            <n-input :value="detailDev.sub_token" readonly class="mono text-xs" />
            <n-button @click="doCopy(detailDev.sub_token, '订阅 Token')">复制</n-button>
          </div>
        </div>
        <div class="flex flex-col items-center p-3 rounded-lg bg-white border" style="border-color: var(--tm-border)">
          <canvas ref="qrCanvas"></canvas>
          <span class="text-xs text-slate-600 mt-1">局域网 Clash 订阅二维码</span>
        </div>
      </div>
    </n-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useDialog, useMessage } from 'naive-ui'
import QRCode from 'qrcode'
import { api, copyText, formatTime } from '@/api/client'
import type { DeviceItem, LANInterface, Settings } from '@/types'

const message = useMessage()
const dialog = useDialog()
const settings = ref<Settings | null>(null)
const nics = ref<LANInterface[]>([])
const devices = ref<DeviceItem[]>([])
const allowText = ref('')
const noKeyText = ref('')
const savingLAN = ref(false)

const addVisible = ref(false)
const newName = ref('')
const newNote = ref('')

const detailVisible = ref(false)
const detailDev = ref<DeviceItem | null>(null)
const qrCanvas = ref<HTMLCanvasElement | null>(null)

const nicOptions = computed(() =>
  nics.value.map((n) => ({ label: `${n.ip} (${n.name}${n.private ? ' · 内网' : ''})`, value: n.ip }))
)

async function load() {
  const [st, ifs, ds] = await Promise.all([
    api.get<Settings>('/settings'),
    api.get<LANInterface[]>('/network/interfaces'),
    api.get<DeviceItem[]>('/devices'),
  ])
  settings.value = st
  nics.value = ifs
  devices.value = ds
  allowText.value = (st.socks_allow_cidrs || []).join(', ')
  noKeyText.value = (st.socks_no_key_ips || []).join(', ')
}

async function saveLAN() {
  if (!settings.value) return
  savingLAN.value = true
  try {
    settings.value.socks_allow_cidrs = allowText.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean)
    settings.value.socks_no_key_ips = noKeyText.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean)
    await api.put('/settings', settings.value)
    message.success('局域网设置已保存并生效')
    await load()
  } catch (e: any) {
    message.error(e.message || '保存失败')
  } finally {
    savingLAN.value = false
  }
}

async function createDevice() {
  try {
    const dev = await api.post<DeviceItem>('/devices', { name: newName.value.trim(), note: newNote.value.trim() })
    message.success('设备已创建，运行中实例将在 2 秒内热加载')
    addVisible.value = false
    newName.value = ''
    newNote.value = ''
    await load()
    await showDetail(dev)
  } catch (e: any) {
    message.error(e.message || '创建失败')
  }
}

async function toggleDevice(d: DeviceItem) {
  await api.put(`/devices/${d.id}`, { enabled: !d.enabled })
  message.success(d.enabled ? '设备已停用' : '设备已启用')
  await load()
}

async function rotateDevice(d: DeviceItem) {
  const updated = await api.post<DeviceItem>(`/devices/${d.id}/rotate`)
  message.success('密钥已轮换')
  await load()
  await showDetail(updated)
}

function deleteDevice(d: DeviceItem) {
  dialog.warning({
    title: '吊销设备',
    content: `确定吊销「${d.name}」并删除其密钥与订阅 Token 吗？`,
    positiveText: '确认吊销',
    negativeText: '取消',
    onPositiveClick: async () => {
      await api.del(`/devices/${d.id}`)
      message.success('设备已吊销并触发热更新')
      await load()
    },
  })
}

async function showDetail(d: DeviceItem) {
  detailDev.value = d
  detailVisible.value = true
  await nextTick()
  if (qrCanvas.value && settings.value) {
    const host = settings.value.lan_publish_host || nics.value[0]?.ip || '127.0.0.1'
    const port = settings.value.sub_listen.split(':').pop() || '18081'
    const url = `http://${host}:${port}/sub/clash?token=${d.sub_token}&mode=lan`
    await QRCode.toCanvas(qrCanvas.value, url, { width: 196, margin: 1 })
  }
}

async function doCopy(txt: string, label: string) {
  if (await copyText(txt)) message.success(`已复制${label}`)
}

onMounted(() => load().catch(() => {}))
</script>
