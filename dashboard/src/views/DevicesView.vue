<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">代理用户 / 设备授权</h1>
        <p class="tm-page-sub">支持 Yamabiko 自动 <code>yb_</code> 密钥或自定义 SOCKS5/HTTP 用户名密码，独立订阅 Token 与一键吊销</p>
      </div>
      <n-button size="small" type="primary" @click="openCreate">添加代理用户 / 设备</n-button>
    </div>

    <n-alert :type="settings?.exposure_mode === 'public' ? 'info' : 'warning'" class="mb-4" title="认证与传输安全说明">
      <template v-if="settings?.exposure_mode === 'public'">
        当前为 <strong>public 公网模式</strong>：至少需要保留 <strong>1 个启用</strong> 的代理用户，且不可停用或吊销最后一个启用用户。建议同时在「系统设置」启用 TLS 加密传输。
      </template>
      <template v-else>
        未启用 TLS 时，SOCKS5 代理段在局域网内<strong>未加密</strong>，仅适合可信内网。若计划切换至 <code>public</code> 公网模式，请先创建并启用至少 1 个代理用户。
      </template>
    </n-alert>

    <!-- LAN / Exposure Quick Settings Card -->
    <div v-if="settings" class="tm-card mb-4">
      <div class="flex flex-wrap items-center justify-between gap-3 mb-3">
        <div class="flex items-center gap-3 flex-wrap">
          <span class="font-semibold text-sm">暴露模式与访问控制</span>
          <n-radio-group v-model:value="settings.exposure_mode" size="small">
            <n-radio-button value="local">本机 (local)</n-radio-button>
            <n-radio-button value="lan">局域网 (lan)</n-radio-button>
            <n-radio-button value="public">公网 (public)</n-radio-button>
          </n-radio-group>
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

    <!-- Users / Devices Table -->
    <div class="tm-card overflow-x-auto">
      <n-empty v-if="devices.length === 0" description="暂无代理用户 / 授权设备，点击右上角添加" />
      <table v-else class="w-full text-sm border-collapse min-w-[860px]">
        <thead>
          <tr class="text-left text-xs border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
            <th class="py-2 pr-3">用户名 / 设备名</th>
            <th class="py-2 pr-3">凭据类型</th>
            <th class="py-2 pr-3">密码 / 密钥</th>
            <th class="py-2 pr-3">状态</th>
            <th class="py-2 pr-3">最近使用</th>
            <th class="py-2 pr-3">备注</th>
            <th class="py-2 text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="d in devices" :key="d.id" class="border-b" style="border-color: var(--tm-border)">
            <td class="py-2.5 pr-3 font-medium">{{ d.name }}</td>
            <td class="py-2.5 pr-3">
              <n-tag size="small" :type="isYbKey(d.socks_key) ? 'info' : 'warning'" :bordered="false">
                {{ isYbKey(d.socks_key) ? 'yb_ 密钥' : '自定义密码' }}
              </n-tag>
            </td>
            <td class="py-2.5 pr-3 mono text-xs">
              {{ maskSecret(d.socks_key) }}
            </td>
            <td class="py-2.5 pr-3">
              <n-tag size="small" :type="d.enabled ? 'success' : 'default'">{{ d.enabled ? '已启用' : '已禁用' }}</n-tag>
            </td>
            <td class="py-2.5 pr-3 text-xs">{{ formatTime(d.last_seen_at) }}</td>
            <td class="py-2.5 pr-3 text-xs">{{ d.note || '-' }}</td>
            <td class="py-2.5 text-right whitespace-nowrap">
              <n-space justify="end" size="small">
                <n-button size="tiny" type="primary" @click="showDetail(d)">详情 / 凭据</n-button>
                <n-button size="tiny" @click="openEdit(d)">编辑</n-button>
                <n-button size="tiny" @click="toggleDevice(d)">{{ d.enabled ? '停用' : '启用' }}</n-button>
                <n-button size="tiny" @click="rotateDevice(d)">轮换密钥</n-button>
                <n-button size="tiny" type="error" @click="deleteDevice(d)">吊销</n-button>
              </n-space>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Create Modal -->
    <n-modal v-model:show="addVisible" preset="card" title="添加代理用户 / 授权设备" style="max-width: 480px">
      <n-form label-placement="top">
        <n-form-item label="用户名 / 设备名称（字母/数字/-/_）">
          <n-input v-model:value="createForm.name" placeholder="例如：iphone-16 或 alice" />
        </n-form-item>
        <n-form-item label="自定义密码（可选）">
          <div class="w-full">
            <n-input
              v-model:value="createForm.password"
              type="password"
              show-password-on="click"
              placeholder="留空自动生成 yb_ 密钥；填写则至少 6 位"
              class="mono"
            />
            <div class="text-xs mt-1" style="color: var(--tm-text-secondary)">
              留空将自动生成高强度 <code>yb_</code> 密钥；填入自定义密码（≥ 6 位）时按自定义密码保存。
            </div>
          </div>
        </n-form-item>
        <n-form-item label="自定义订阅 Token（可选）">
          <n-input v-model:value="createForm.sub_token" placeholder="留空自动生成随机 Token" class="mono" />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="createForm.note" placeholder="可选备注" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button @click="addVisible = false">取消</n-button>
          <n-button type="primary" :loading="creating" @click="createDevice">创建并保存</n-button>
        </div>
      </template>
    </n-modal>

    <!-- Edit Modal -->
    <n-modal v-model:show="editVisible" preset="card" :title="`编辑代理用户 · ${editTarget?.name}`" style="max-width: 480px">
      <n-form label-placement="top">
        <n-form-item label="启用状态">
          <n-switch v-model:value="editForm.enabled" />
        </n-form-item>
        <n-form-item label="新密码 / 密钥（可选）">
          <n-input
            v-model:value="editForm.password"
            type="password"
            show-password-on="click"
            placeholder="留空保持不变；填写则更新（≥ 6 位或合法 yb_ 密钥）"
            class="mono"
          />
        </n-form-item>
        <n-form-item label="新订阅 Token（可选）">
          <n-input
            v-model:value="editForm.sub_token"
            placeholder="留空保持不变；填写则更新"
            class="mono"
          />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="editForm.note" placeholder="可选备注" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button @click="editVisible = false">取消</n-button>
          <n-button type="primary" :loading="updating" @click="saveEdit">保存修改</n-button>
        </div>
      </template>
    </n-modal>

    <!-- Detail Modal -->
    <n-modal
      v-model:show="detailVisible"
      preset="card"
      :title="`代理凭据 · ${detailDev?.name}`"
      style="max-width: 560px"
      @after-leave="revokeDetailQr"
    >
      <div v-if="detailDev" class="flex flex-col gap-3">
        <div class="flex items-center gap-2">
          <n-tag size="small" :type="isYbKey(detailDev.socks_key) ? 'info' : 'warning'" :bordered="false">
            {{ isYbKey(detailDev.socks_key) ? 'yb_ 密钥' : '自定义密码' }}
          </n-tag>
          <n-tag size="small" :type="detailDev.enabled ? 'success' : 'default'">
            {{ detailDev.enabled ? '已启用' : '已禁用' }}
          </n-tag>
        </div>
        <div>
          <div class="text-xs mb-1" style="color: var(--tm-text-secondary)">
            SOCKS5 / HTTP 代理密码（用户名填 {{ detailDev.name }}）
          </div>
          <div class="flex gap-2">
            <n-input :value="detailDev.socks_key" readonly class="mono text-xs" />
            <n-button @click="doCopy(detailDev.socks_key, '代理密码/密钥')">复制</n-button>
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
          <img v-if="detailQrUrl" :src="detailQrUrl" alt="订阅二维码" class="w-[196px] h-[196px] object-contain" />
          <div v-else class="w-[196px] h-[196px] flex items-center justify-center text-xs text-slate-500">
            {{ detailQrLoading ? '二维码生成中...' : '暂无二维码' }}
          </div>
          <span class="text-xs text-slate-600 mt-1">
            {{ settings?.exposure_mode === 'public' ? '公网' : '局域网' }} Clash 订阅二维码
          </span>
        </div>
      </div>
    </n-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useDialog, useMessage } from 'naive-ui'
import { api, apiFetchBlob, copyText, formatTime } from '@/api/client'
import { useAppStore } from '@/stores/app'
import type { DeviceItem, LANInterface, Settings, SettingsUpdatePayload } from '@/types'

const store = useAppStore()
const message = useMessage()
const dialog = useDialog()
const settings = ref<Settings | null>(null)
const nics = ref<LANInterface[]>([])
const devices = ref<DeviceItem[]>([])
const allowText = ref('')
const noKeyText = ref('')
const savingLAN = ref(false)

const addVisible = ref(false)
const creating = ref(false)
const createForm = ref({
  name: '',
  password: '',
  sub_token: '',
  note: '',
})

const editVisible = ref(false)
const updating = ref(false)
const editTarget = ref<DeviceItem | null>(null)
const editForm = ref({
  enabled: true,
  password: '',
  sub_token: '',
  note: '',
})

const detailVisible = ref(false)
const detailDev = ref<DeviceItem | null>(null)
const detailQrUrl = ref('')
const detailQrLoading = ref(false)
let detailQrSeq = 0

const nicOptions = computed(() =>
  nics.value.map((n) => ({ label: `${n.ip} (${n.name}${n.private ? ' · 内网' : ''})`, value: n.ip }))
)

function isYbKey(key: string): boolean {
  return Boolean(key && key.startsWith('yb_'))
}

function maskSecret(key: string): string {
  if (!key) return '-'
  if (key.length <= 10) return '••••••'
  return `${key.slice(0, 6)}••••${key.slice(-4)}`
}

function revokeDetailQr() {
  detailQrSeq++
  if (detailQrUrl.value) {
    URL.revokeObjectURL(detailQrUrl.value)
    detailQrUrl.value = ''
  }
}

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
    const { api_secret: _omit, ...rest } = settings.value
    const payload: SettingsUpdatePayload = {
      ...rest,
      lan_enabled: rest.exposure_mode === 'lan' || rest.exposure_mode === 'public',
      socks_allow_cidrs: allowText.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean),
      socks_no_key_ips: noKeyText.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean),
    }
    await api.put('/settings', payload)
    message.success('暴露模式与访问控制已保存并生效')
    await Promise.all([load(), store.refreshMeta()])
  } catch (e: any) {
    message.error(e?.message || '保存失败')
  } finally {
    savingLAN.value = false
  }
}

function openCreate() {
  createForm.value = { name: '', password: '', sub_token: '', note: '' }
  addVisible.value = true
}

async function createDevice() {
  const name = createForm.value.name.trim()
  if (!name) {
    message.warning('请输入用户名 / 设备名称')
    return
  }
  const password = createForm.value.password.trim()
  if (password && !password.startsWith('yb_') && password.length < 6) {
    message.warning('自定义密码长度至少 6 位，或留空自动生成 yb_ 密钥')
    return
  }
  creating.value = true
  try {
    const payload: Record<string, string> = {
      name,
      note: createForm.value.note.trim(),
    }
    if (password) payload.password = password
    const subToken = createForm.value.sub_token.trim()
    if (subToken) payload.sub_token = subToken

    const dev = await api.post<DeviceItem>('/devices', payload)
    message.success('代理用户 / 设备已创建，运行中实例将在 2 秒内热加载')
    addVisible.value = false
    await load()
    await showDetail(dev)
  } catch (e: any) {
    message.error(e?.message || '创建失败')
  } finally {
    creating.value = false
  }
}

function openEdit(d: DeviceItem) {
  editTarget.value = d
  editForm.value = {
    enabled: d.enabled,
    password: '',
    sub_token: '',
    note: d.note || '',
  }
  editVisible.value = true
}

async function saveEdit() {
  if (!editTarget.value) return
  const password = editForm.value.password.trim()
  if (password && !password.startsWith('yb_') && password.length < 6) {
    message.warning('自定义密码长度至少 6 位，或使用合法 yb_ 密钥')
    return
  }
  updating.value = true
  try {
    const payload: Record<string, unknown> = {
      enabled: editForm.value.enabled,
      note: editForm.value.note,
    }
    if (password) payload.password = password
    const subToken = editForm.value.sub_token.trim()
    if (subToken) payload.sub_token = subToken

    await api.put(`/devices/${editTarget.value.id}`, payload)
    message.success('代理用户 / 设备已更新')
    editVisible.value = false
    await load()
  } catch (e: any) {
    message.error(e?.message || '更新失败')
  } finally {
    updating.value = false
  }
}

async function toggleDevice(d: DeviceItem) {
  try {
    await api.put(`/devices/${d.id}`, { enabled: !d.enabled })
    message.success(d.enabled ? '已停用' : '已启用')
    await load()
  } catch (e: any) {
    message.error(e?.message || '操作失败')
  }
}

async function rotateDevice(d: DeviceItem) {
  try {
    const updated = await api.post<DeviceItem>(`/devices/${d.id}/rotate`)
    message.success('密钥与订阅 Token 已轮换')
    await load()
    await showDetail(updated)
  } catch (e: any) {
    message.error(e?.message || '轮换失败')
  }
}

function deleteDevice(d: DeviceItem) {
  dialog.warning({
    title: '吊销代理用户 / 设备',
    content: `确定吊销「${d.name}」并删除其密钥与订阅 Token 吗？`,
    positiveText: '确认吊销',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await api.del(`/devices/${d.id}`)
        message.success('已吊销并触发热更新')
        await load()
      } catch (e: any) {
        message.error(e?.message || '吊销失败')
      }
    },
  })
}

async function showDetail(d: DeviceItem) {
  detailDev.value = d
  detailVisible.value = true
  revokeDetailQr()
  const seq = detailQrSeq
  if (!settings.value) return

  const mode = settings.value.exposure_mode === 'public' ? 'public' : 'lan'
  const base = (settings.value.sub_base_url || '').trim().replace(/\/+$/, '')
  const host = settings.value.lan_publish_host || nics.value[0]?.ip || '127.0.0.1'
  const port = settings.value.sub_listen.split(':').pop() || '18081'
  const url = `${base || `http://${host}:${port}`}/sub/clash?token=${d.sub_token}&mode=${mode}`

  detailQrLoading.value = true
  try {
    const blob = await apiFetchBlob(`/export/qr?url=${encodeURIComponent(url)}`)
    if (seq !== detailQrSeq) return
    detailQrUrl.value = URL.createObjectURL(blob)
  } catch {
    // ignore qr failure
  } finally {
    if (seq === detailQrSeq) detailQrLoading.value = false
  }
}

async function doCopy(txt: string, label: string) {
  if (await copyText(txt)) message.success(`已复制${label}`)
}

onMounted(() => load().catch(() => {}))
onBeforeUnmount(() => revokeDetailQr())
</script>
