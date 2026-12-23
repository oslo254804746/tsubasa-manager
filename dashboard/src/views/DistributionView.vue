<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">订阅分发</h1>
        <p class="tm-page-sub">一键导出 Clash Verge Rev、Mihomo、OpenClash、v2rayNG、sing-box 配置与扩展脚本（绝不泄露 Tsubasa 原始密码）</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <n-tag size="small" :type="tlsEnabled ? 'success' : 'default'" round>
          {{ tlsEnabled ? 'TLS 已启用' : 'TLS 未启用' }}
        </n-tag>
        <n-radio-group v-model:value="mode" size="small" @update:value="loadPreview">
          <n-radio-button value="local">本机 (local)</n-radio-button>
          <n-radio-button value="lan">局域网 (lan)</n-radio-button>
          <n-radio-button value="public">公网 (public)</n-radio-button>
        </n-radio-group>
        <n-select
          v-if="mode === 'lan' || mode === 'public'"
          v-model:value="selectedDeviceId"
          :options="deviceOptions"
          clearable
          placeholder="选择代理用户 / 设备"
          size="small"
          style="width: 190px"
          @update:value="loadPreview"
        />
      </div>
    </div>

    <!-- Client Selector -->
    <div class="tm-card mb-4">
      <n-tabs v-model:value="client" type="segment" @update:value="onClientChange">
        <n-tab name="verge-client">Clash Verge Rev</n-tab>
        <n-tab name="mihomo-client">Mihomo</n-tab>
        <n-tab name="openclash-client">OpenClash</n-tab>
        <n-tab name="v2ray" :disabled="tlsEnabled">v2rayNG{{ tlsEnabled ? '（不支持网关 TLS）' : '' }}</n-tab>
        <n-tab name="singbox">sing-box</n-tab>
      </n-tabs>

      <!-- Clash sub-mode tabs -->
      <div v-if="isClashFamily" class="mt-3 flex flex-wrap items-center gap-3 justify-between">
        <n-radio-group v-model:value="clashSubMode" size="small" @update:value="loadPreview">
          <n-radio-button value="full">完整订阅 YAML</n-radio-button>
          <n-radio-button value="provider">Proxy Provider 片段</n-radio-button>
          <n-radio-button value="verge">Clash Verge 扩展脚本 (JS)</n-radio-button>
        </n-radio-group>

        <div v-if="clashSubMode === 'verge'" class="flex flex-wrap items-center gap-2">
          <n-input v-model:value="targetGroup" placeholder="目标策略组名（留空自动）" size="small" style="width: 190px" @blur="loadPreview" />
          <n-checkbox v-model:checked="inlineMode" @update:checked="loadPreview">内联模式</n-checkbox>
          <n-button size="small" @click="loadPreview">重新生成</n-button>
        </div>
      </div>
    </div>

    <div class="grid grid-cols-1 xl:grid-cols-3 gap-4">
      <!-- URL + QR + Instructions -->
      <div class="tm-card flex flex-col gap-4">
        <div>
          <div class="flex items-center justify-between mb-2">
            <div class="font-semibold text-sm">订阅地址</div>
            <n-tag size="tiny" :type="tlsEnabled ? 'success' : 'warning'" :bordered="false">
              {{ tlsEnabled ? 'TLS 加密传输' : '明文 SOCKS5' }}
            </n-tag>
          </div>
          <div class="flex gap-2">
            <n-input :value="subURL" readonly class="mono text-xs" />
            <n-button type="primary" @click="doCopy(subURL, '订阅地址')">复制</n-button>
          </div>
          <div class="text-xs mt-1.5" style="color: var(--tm-text-secondary)">
            当前发布地址：<span class="mono">{{ serverHost }}</span> · 独立订阅 Token 认证
          </div>
          <div v-if="tlsEnabled && tlsFingerprint" class="text-xs mt-1 break-all" style="color: var(--tm-text-secondary)">
            TLS 指纹：<span class="mono">{{ tlsFingerprint }}</span>
          </div>
        </div>

        <div class="flex flex-col items-center p-3 rounded-lg border" style="background: #ffffff; border-color: var(--tm-border)">
          <img v-if="qrUrl" :src="qrUrl" alt="订阅二维码" class="w-[184px] h-[184px] object-contain" />
          <div v-else class="w-[184px] h-[184px] flex items-center justify-center text-xs text-slate-500">
            {{ qrLoading ? '二维码生成中...' : '暂无二维码' }}
          </div>
          <span class="text-xs mt-2 text-slate-600">手机或扫码客户端扫描导入</span>
        </div>

        <n-alert v-if="mode === 'lan' && !tlsEnabled" type="warning" title="局域网安全提示" :show-icon="true">
          当前未启用 TLS，局域网 SOCKS5 传输段未加密，仅限可信内网使用。建议在「代理用户 / 设备」为每台设备创建独立密钥。
        </n-alert>
        <n-alert v-if="mode === 'public'" :type="tlsEnabled ? 'info' : 'error'" title="公网桥接模式提示" :show-icon="true">
          <template v-if="tlsEnabled">
            已启用 TLS。公网导出必须绑定至少一个启用的代理用户，请选择上方用户以生成含认证凭据的订阅；使用全局 Token 不会泄露用户密码。
          </template>
          <template v-else>
            公网模式强烈建议在「系统设置」中启用 TLS，并务必选择上方已启用的代理用户。
          </template>
        </n-alert>

        <div class="text-xs leading-relaxed flex flex-col gap-1.5" style="color: var(--tm-text-secondary)">
          <div class="font-semibold text-sm" style="color: var(--tm-text)">接入说明</div>
          <template v-if="client === 'verge-client'">
            <div>1. 无其他机场订阅：选择「完整订阅 YAML」，复制订阅 URL 导入 Clash Verge Rev。</div>
            <div>2. 已有机场订阅：选择「Clash Verge 扩展脚本」，复制脚本粘贴到原订阅的扩展脚本中，保留全部原有规则。</div>
            <div>3. 若启用 TUN 模式：脚本已自动将服务器 IP 写入 <code>tun.route-exclude-address</code> 防止路由回环。</div>
          </template>
          <template v-else-if="client === 'mihomo-client' || client === 'openclash-client'">
            <div>1. 在 Mihomo / OpenClash 中使用完整订阅 URL，或将 Proxy Provider 片段合并到现有配置。</div>
            <div>2. 已包含服务器 IP 直连规则与 <code>tun.route-exclude-address</code>，避免隧道嵌套回环。</div>
          </template>
          <template v-else-if="client === 'v2ray'">
            <div>1. v2rayNG 可直接导入本订阅（Base64 编码的标准 <code>socks://</code> 链接，已与官方 SocksFmt 对齐）。</div>
            <div>2. 手机上必须使用局域网或公网模式（<code>127.0.0.1</code> 在手机端指向手机自身）。</div>
          </template>
          <template v-else>
            <div>1. 导出格式遵循 sing-box v1.14 现代语法（<code>socks</code> v5 出站与 <code>ip_is_private</code> 规则）。</div>
            <div>2. 可使用 <code>sing-box check -c config.json</code> 校验。</div>
          </template>
        </div>
      </div>

      <!-- Code Preview -->
      <div class="tm-card xl:col-span-2 flex flex-col gap-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="font-semibold text-sm">
            {{ previewTitle }}
          </div>
          <div class="flex gap-2">
            <n-button size="small" @click="loadPreview">刷新预览</n-button>
            <n-button size="small" type="primary" @click="doCopy(previewContent, '配置内容')">一键复制配置</n-button>
          </div>
        </div>
        <n-alert v-if="previewError" type="warning">{{ previewError }}</n-alert>
        <pre v-else class="tm-code-block tm-scrollbar" style="max-height: 540px">{{ previewContent || '加载中...' }}</pre>

        <template v-if="isClashFamily && clashSubMode === 'provider'">
          <div class="flex items-center justify-between pt-2 border-t" style="border-color: var(--tm-border)">
            <span class="font-semibold text-sm">配套引用片段（粘贴到已有 Clash 配置）</span>
            <n-button size="tiny" @click="doCopy(snippetContent, '引用片段')">复制片段</n-button>
          </div>
          <pre class="tm-code-block tm-scrollbar" style="max-height: 280px">{{ snippetContent }}</pre>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useMessage } from 'naive-ui'
import { api, apiFetchBlob, copyText } from '@/api/client'
import { useAppStore } from '@/stores/app'
import type { DeviceItem, ExportPreviewResponse } from '@/types'

const store = useAppStore()
const message = useMessage()
const client = ref('verge-client')
const clashSubMode = ref<'full' | 'provider' | 'verge'>('full')
const mode = ref<'local' | 'lan' | 'public'>('local')
const devices = ref<DeviceItem[]>([])
const selectedDeviceId = ref<number | null>(null)
const targetGroup = ref('')
const inlineMode = ref(false)

const subURL = ref('')
const serverHost = ref('127.0.0.1')
const tlsEnabled = ref(false)
const tlsFingerprint = ref('')
const previewError = ref('')
const previewContent = ref('')
const snippetContent = ref('')
const qrUrl = ref('')
const qrLoading = ref(false)
let qrSeq = 0

const isClashFamily = computed(() => ['verge-client', 'mihomo-client', 'openclash-client'].includes(client.value))
const deviceOptions = computed(() => devices.value.filter((d) => d.enabled).map((d) => ({ label: d.name, value: d.id })))

const effectiveFormat = computed(() => {
  if (client.value === 'v2ray') return 'v2ray'
  if (client.value === 'singbox') return 'singbox'
  if (clashSubMode.value === 'provider') return 'provider'
  if (clashSubMode.value === 'verge') return 'verge'
  return client.value === 'mihomo-client' || client.value === 'openclash-client' ? 'mihomo' : 'clash'
})

const previewTitle = computed(() => {
  const map: Record<string, string> = {
    clash: 'Clash 完整订阅 YAML 预览',
    mihomo: 'Mihomo 完整配置 YAML 预览（含 TUN 排除）',
    provider: 'Proxy Provider YAML 预览',
    verge: 'Clash Verge Rev 幂等扩展脚本预览',
    v2ray: 'v2rayNG Base64 订阅预览',
    singbox: 'sing-box v1.14 JSON 配置预览',
  }
  return map[effectiveFormat.value] || '配置预览'
})

function revokeQr() {
  if (qrUrl.value) {
    URL.revokeObjectURL(qrUrl.value)
    qrUrl.value = ''
  }
}

async function fetchQr(url: string, seq: number) {
  if (!url) {
    revokeQr()
    return
  }
  qrLoading.value = true
  try {
    const blob = await apiFetchBlob(`/export/qr?url=${encodeURIComponent(url)}`)
    if (seq !== qrSeq) return
    revokeQr()
    qrUrl.value = URL.createObjectURL(blob)
  } catch {
    if (seq === qrSeq) revokeQr()
  } finally {
    if (seq === qrSeq) qrLoading.value = false
  }
}

function onClientChange() {
  if (client.value === 'v2ray' && mode.value === 'local') mode.value = 'lan'
  loadPreview()
}

async function loadPreview() {
  const seq = ++qrSeq
  previewError.value = ''
  subURL.value = previewContent.value = snippetContent.value = ''
  qrLoading.value = false
  revokeQr()
  try {
    const params = new URLSearchParams({
      format: effectiveFormat.value,
      mode: mode.value,
    })
    if (selectedDeviceId.value && (mode.value === 'lan' || mode.value === 'public')) {
      params.set('device_id', String(selectedDeviceId.value))
    }
    if (targetGroup.value.trim()) params.set('group', targetGroup.value.trim())
    if (inlineMode.value) params.set('inline', '1')

    const res = await api.get<ExportPreviewResponse>(`/export/preview?${params.toString()}`)
    if (seq !== qrSeq) return
    subURL.value = res.sub_url
    serverHost.value = res.server_host
    tlsEnabled.value = Boolean(res.tls_enabled)
    tlsFingerprint.value = res.tls_fingerprint || ''
    previewContent.value = res.content
    snippetContent.value = res.snippet
    await fetchQr(res.sub_url, seq)
  } catch (e: any) {
    if (seq === qrSeq) previewError.value = e?.message || '加载订阅预览失败'
  }
}

async function doCopy(txt: string, label: string) {
  if (!txt) return
  if (await copyText(txt)) message.success(`已复制${label}`)
}

onMounted(async () => {
  if (store.meta?.exposure_mode) {
    mode.value = store.meta.exposure_mode
  }
  tlsEnabled.value = Boolean(store.meta?.tls_enabled)
  tlsFingerprint.value = store.meta?.tls_fingerprint || ''
  try {
    devices.value = await api.get<DeviceItem[]>('/devices')
  } catch {
    // ignore
  }
  await loadPreview()
})

onBeforeUnmount(() => {
  qrSeq++
  revokeQr()
})
</script>
