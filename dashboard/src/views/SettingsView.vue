<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">系统设置</h1>
        <p class="tm-page-sub">暴露模式、TLS 安全传输、Controller API、引擎配置、静态导出与开源许可证说明</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <n-button size="small" :loading="loadingYaml" @click="openConfigYaml">查看 config.yaml</n-button>
        <n-button size="small" :loading="runningExports" @click="runExports">立即执行静态导出</n-button>
        <n-button size="small" type="primary" :loading="saving" @click="save">保存设置</n-button>
      </div>
    </div>

    <div v-if="settings" class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <!-- Exposure Mode & Network Listeners -->
      <div class="tm-card lg:col-span-2">
        <div class="flex items-center justify-between gap-2 mb-3">
          <div class="font-semibold text-sm">暴露模式与网络监听</div>
          <n-tag size="small" :type="settings.exposure_mode === 'public' ? 'error' : settings.exposure_mode === 'lan' ? 'warning' : 'default'" round>
            {{ (settings.exposure_mode || 'local').toUpperCase() }}
          </n-tag>
        </div>

        <n-form label-placement="top">
          <n-form-item label="暴露模式 (exposure_mode)">
            <n-radio-group v-model:value="settings.exposure_mode">
              <n-radio value="local">local（仅本机回环 127.0.0.1）</n-radio>
              <n-radio value="lan">lan（局域网共享）</n-radio>
              <n-radio value="public">public（公网桥接，须启用至少 1 个代理用户）</n-radio>
            </n-radio-group>
          </n-form-item>

          <n-alert v-if="settings.exposure_mode === 'public'" type="warning" class="mb-3" :show-icon="true">
            公网模式要求在「代理用户 / 设备」中至少启用一个认证用户，且非回环 Controller API 监听必须配置 <code>api.secret</code>。建议同时启用下方 TLS。
          </n-alert>

          <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
            <n-form-item label="LAN / 公网绑定地址 (lan_bind_addr)">
              <n-input v-model:value="settings.lan_bind_addr" placeholder="0.0.0.0" class="mono" />
            </n-form-item>
            <n-form-item label="对外发布主机 / 域名 (lan_publish_host)">
              <n-select
                v-model:value="settings.lan_publish_host"
                :options="nicOptions"
                filterable
                tag
                clearable
                placeholder="自动选择首选 IPv4 或填入公网域名/IP"
              />
            </n-form-item>
            <n-form-item label="外部订阅 Base URL (sub_base_url)">
              <n-input v-model:value="settings.sub_base_url" placeholder="如 https://sub.example.com（可留空）" class="mono" />
            </n-form-item>
            <n-form-item label="Controller API 监听地址 (web_listen)">
              <n-input v-model:value="settings.web_listen" placeholder="127.0.0.1:18080" class="mono" />
            </n-form-item>
            <n-form-item label="订阅服务监听地址 (sub_listen)">
              <n-input v-model:value="settings.sub_listen" placeholder="127.0.0.1:18081" class="mono" />
            </n-form-item>
            <n-form-item label="启用独立订阅服务 (sub_enabled)">
              <n-switch v-model:value="settings.sub_enabled" />
            </n-form-item>
          </div>
        </n-form>
      </div>

      <!-- TLS Section -->
      <div class="tm-card">
        <div class="flex items-center justify-between gap-2 mb-3">
          <div class="font-semibold text-sm">TLS 安全传输</div>
          <n-tag size="small" :type="settings.tls_enabled ? 'success' : 'default'" round>
            {{ settings.tls_enabled ? '已启用' : '未启用' }}
          </n-tag>
        </div>
        <n-form label-placement="top">
          <div class="grid grid-cols-2 gap-3 mb-1">
            <n-form-item label="启用 TLS (tls_enabled)">
              <n-switch v-model:value="settings.tls_enabled" />
            </n-form-item>
            <n-form-item label="自动自签证书 (tls_self_signed)">
              <n-switch v-model:value="settings.tls_self_signed" />
            </n-form-item>
          </div>
          <n-form-item label="TLS 证书文件路径 (tls_cert_file)">
            <n-input v-model:value="settings.tls_cert_file" placeholder="留空且开启自签时自动生成" class="mono" />
          </n-form-item>
          <n-form-item label="TLS 私钥文件路径 (tls_key_file)">
            <n-input v-model:value="settings.tls_key_file" placeholder="留空且开启自签时自动生成" class="mono" />
          </n-form-item>
          <n-form-item label="TLS SNI / 域名 (tls_sni)">
            <n-input v-model:value="settings.tls_sni" placeholder="如 bridge.example.com" class="mono" />
          </n-form-item>
          <n-form-item label="当前 TLS 证书指纹 (tls_fingerprint)">
            <div class="flex gap-2 w-full">
              <n-input :value="store.meta?.tls_fingerprint || '暂无'" readonly class="mono text-xs" />
              <n-button
                :disabled="!store.meta?.tls_fingerprint"
                @click="doCopy(store.meta?.tls_fingerprint || '', 'TLS 指纹')"
              >
                复制
              </n-button>
            </div>
          </n-form-item>
        </n-form>
      </div>

      <!-- Controller API & Engine Section -->
      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">Controller API 与引擎配置</div>
        <n-form label-placement="top">
          <div class="grid grid-cols-3 gap-3 mb-1">
            <n-form-item label="API 开关">
              <n-switch v-model:value="settings.api_enabled" />
            </n-form-item>
            <n-form-item label="实时监控">
              <n-switch v-model:value="settings.monitor_enabled" />
            </n-form-item>
            <n-form-item label="自动下载引擎">
              <n-switch v-model:value="settings.engine_auto_download" />
            </n-form-item>
          </div>
          <n-form-item label="API Secret（只写，用于 Bearer Token 认证）">
            <div class="w-full flex flex-col gap-1.5">
              <n-input
                v-model:value="newApiSecret"
                type="password"
                show-password-on="click"
                :disabled="clearApiSecret"
                placeholder="留空保持不变；输入新值则更新"
                class="mono"
              />
              <n-checkbox v-model:checked="clearApiSecret" @update:checked="onClearSecretToggle">
                清空 api.secret（仅限本机回环监听，非回环会被后端拒绝）
              </n-checkbox>
            </div>
          </n-form-item>
          <n-form-item label="CORS 允许来源（逗号分隔，* 仅在设置 Secret 后生效）">
            <n-input v-model:value="corsText" placeholder="如 * 或 https://dash.example.com" class="mono" />
          </n-form-item>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <n-form-item label="本地 External UI 目录 (api_external_ui)">
              <n-input v-model:value="settings.api_external_ui" placeholder="如 ./dashboard/dist" class="mono" />
            </n-form-item>
            <n-form-item label="目标引擎版本 (engine_version)">
              <n-input v-model:value="settings.engine_version" placeholder="留空使用最新" class="mono" />
            </n-form-item>
          </div>
          <n-form-item label="External UI 归档地址 (api_external_ui_url)">
            <n-input v-model:value="settings.api_external_ui_url" placeholder="https://.../dashboard.zip" class="mono" />
          </n-form-item>
          <n-form-item label="自定义引擎路径 (engine_path)">
            <n-input v-model:value="settings.engine_path" placeholder="留空自动检测或使用已安装版本" class="mono" />
          </n-form-item>
        </n-form>
      </div>

      <!-- Engine Runtime Mode -->
      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">引擎运行模式</div>
        <n-form label-placement="top">
          <n-form-item label="启动模式">
            <n-radio-group v-model:value="settings.startup_mode">
              <n-radio value="manual">手动启动</n-radio>
              <n-radio value="all">全部启动</n-radio>
              <n-radio value="on_demand">按需启动（含空闲回收与 UDP 转发）</n-radio>
            </n-radio-group>
          </n-form-item>
          <div class="grid grid-cols-2 gap-3">
            <n-form-item label="按需空闲回收（秒）">
              <n-input-number v-model:value="settings.idle_timeout_sec" :min="10" :max="86400" class="w-full" />
            </n-form-item>
            <n-form-item label="异常最大重试次数">
              <n-input-number v-model:value="settings.max_retries" :min="0" :max="50" class="w-full" />
            </n-form-item>
          </div>
        </n-form>
      </div>

      <!-- Port Ranges -->
      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">自动端口分配区间</div>
        <div class="grid grid-cols-2 gap-3">
          <n-form-item label="SOCKS 起始端口"><n-input-number v-model:value="settings.socks_port_start" :min="1024" :max="65534" class="w-full" /></n-form-item>
          <n-form-item label="SOCKS 结束端口"><n-input-number v-model:value="settings.socks_port_end" :min="1025" :max="65535" class="w-full" /></n-form-item>
          <n-form-item label="控制端口起始"><n-input-number v-model:value="settings.control_port_start" :min="1024" :max="65534" class="w-full" /></n-form-item>
          <n-form-item label="控制端口结束"><n-input-number v-model:value="settings.control_port_end" :min="1025" :max="65535" class="w-full" /></n-form-item>
        </div>
        <n-checkbox v-model:checked="settings.allow_private_sub_urls">允许拉取内网/回环地址的上游订阅（仅用于本地测试）</n-checkbox>
      </div>

      <!-- Probe & Speedtest -->
      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">测速与探测目标</div>
        <n-form-item label="TCP 连通性探测 URL"><n-input v-model:value="settings.probe_url" /></n-form-item>
        <n-form-item label="UDP 探测目标（host:port）"><n-input v-model:value="settings.udp_probe_target" /></n-form-item>
        <n-form-item label="下载测速 URL"><n-input v-model:value="settings.speedtest_url" /></n-form-item>
      </div>

      <!-- Global Subscription Token & Export Summary -->
      <div class="tm-card flex flex-col gap-3">
        <div class="font-semibold text-sm">订阅 Token 与静态导出</div>
        <div>
          <div class="text-xs mb-1" style="color: var(--tm-text-secondary)">全局订阅 Token（独立于 Controller API Secret）</div>
          <div class="flex gap-2">
            <n-input :value="settings.global_sub_token" readonly type="password" show-password-on="click" class="mono text-xs" />
            <n-button @click="rotateToken">轮换 Token</n-button>
          </div>
        </div>
        <div class="border-t pt-3 text-xs" style="border-color: var(--tm-border); color: var(--tm-text-secondary)">
          已配置声明式导出规则：<strong class="tabular-nums">{{ settings.exports?.length || 0 }}</strong> 条
          <div class="mt-1">可通过 <code>config.yaml</code> 编辑 <code>exports</code> 规则，或点击右上角「立即执行静态导出」。</div>
        </div>
      </div>

      <!-- Licenses -->
      <div class="tm-card lg:col-span-2">
        <div class="font-semibold text-sm mb-2">许可证与第三方声明</div>
        <div class="text-xs leading-relaxed" style="color: var(--tm-text-secondary)">
          <div>• <strong>Tsubasa Manager</strong>：MIT License，仅做配置编排、进程监督、订阅导出与可视化管理，不修改或重新授权上游代码。</div>
          <div>• <strong>Tsubasa / Yamabiko</strong>（AFK-in-RL）：使用 <strong>PolyForm Noncommercial 1.0.0</strong> 非商业许可证，作为独立外部进程运行，由用户自行下载或经 Manager 校验安装。商业用途与重新分发须单独向作者取得授权。</div>
          <div>• <strong>Mihomo</strong>（MetaCubeX）：GPL-3.0，仅作为独立代理内核读取本程序生成的标准 YAML / Proxy Provider / Verge 扩展脚本。</div>
        </div>
      </div>
    </div>

    <!-- config.yaml Modal -->
    <n-modal v-model:show="yamlVisible" preset="card" title="config.yaml 配置快照" style="max-width: 860px">
      <div class="flex flex-col gap-3">
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs" style="color: var(--tm-text-secondary)">
          <span class="mono break-all">{{ configYamlPath || '（内存导出视图）' }}</span>
          <n-button size="tiny" type="primary" @click="doCopy(configYamlText, 'config.yaml')">复制 YAML</n-button>
        </div>
        <pre class="tm-code-block tm-scrollbar" style="max-height: 65vh">{{ configYamlText }}</pre>
      </div>
    </n-modal>

    <!-- Export Run Result Modal -->
    <n-modal v-model:show="exportsVisible" preset="card" title="静态导出结果" style="max-width: 720px">
      <n-empty v-if="exportedFiles.length === 0" description="未配置任何 exports 规则，未生成文件" />
      <div v-else class="overflow-x-auto">
        <table class="w-full text-xs border-collapse">
          <thead>
            <tr class="text-left border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
              <th class="py-2 pr-3">格式</th>
              <th class="py-2 pr-3">模式</th>
              <th class="py-2 pr-3">用户</th>
              <th class="py-2 pr-3">输出路径</th>
              <th class="py-2 text-right">大小</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(f, idx) in exportedFiles" :key="idx" class="border-b" style="border-color: var(--tm-border)">
              <td class="py-2 pr-3 mono">{{ f.format }}</td>
              <td class="py-2 pr-3">{{ f.mode }}</td>
              <td class="py-2 pr-3">{{ f.user || '-' }}</td>
              <td class="py-2 pr-3 mono break-all">{{ f.output }}</td>
              <td class="py-2 text-right tabular-nums">{{ f.bytes }} B</td>
            </tr>
          </tbody>
        </table>
      </div>
    </n-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useMessage } from 'naive-ui'
import { api, configWriteFailed, copyText } from '@/api/client'
import { useAppStore } from '@/stores/app'
import type { ConfigYAMLResponse, ExportedFile, LANInterface, Settings, SettingsUpdatePayload } from '@/types'

const store = useAppStore()
const message = useMessage()
const settings = ref<Settings | null>(null)
const nics = ref<LANInterface[]>([])
const corsText = ref('')
const newApiSecret = ref('')
const clearApiSecret = ref(false)
const saving = ref(false)

const yamlVisible = ref(false)
const loadingYaml = ref(false)
const configYamlPath = ref('')
const configYamlText = ref('')

const runningExports = ref(false)
const exportsVisible = ref(false)
const exportedFiles = ref<ExportedFile[]>([])

const nicOptions = computed(() =>
  nics.value.map((n) => ({ label: `${n.ip} (${n.name}${n.private ? ' · 内网' : ''})`, value: n.ip }))
)

function onClearSecretToggle(checked: boolean) {
  if (checked) newApiSecret.value = ''
}

async function load() {
  const [st, ifs] = await Promise.all([
    api.get<Settings>('/settings'),
    api.get<LANInterface[]>('/network/interfaces').catch(() => [] as LANInterface[]),
  ])
  settings.value = st
  nics.value = ifs
  corsText.value = (st.api_cors_origins || []).join(', ')
  newApiSecret.value = ''
  clearApiSecret.value = false
}

async function save() {
  if (!settings.value) return
  saving.value = true
  try {
    const { api_secret: _omit, ...rest } = settings.value
    const trimmedSecret = newApiSecret.value.trim()
    const payload: SettingsUpdatePayload = {
      ...rest,
      api_cors_origins: corsText.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean),
    }
    if (clearApiSecret.value) {
      payload.clear_api_secret = true
    } else if (trimmedSecret) {
      payload.api_secret = trimmedSecret
    }

    const updated = await api.put<Settings>('/settings', payload)
    settings.value = updated
    corsText.value = (updated.api_cors_origins || []).join(', ')

    if (clearApiSecret.value) {
      store.updateActiveBackendSecret('')
    } else if (trimmedSecret) {
      store.updateActiveBackendSecret(trimmedSecret)
    }
    newApiSecret.value = ''
    clearApiSecret.value = false

    await store.refreshMeta().catch(() => {})
    if (configWriteFailed.value) message.warning('设置已应用，但未写入 config.yaml')
    else message.success('设置已保存')
  } catch (e: any) {
    message.error(e?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

async function rotateToken() {
  try {
    const res = await api.post<{ global_sub_token: string }>('/settings/rotate-sub-token')
    if (settings.value) settings.value.global_sub_token = res.global_sub_token
    message.success('全局订阅 Token 已轮换（旧订阅地址已失效）')
  } catch (e: any) {
    message.error(e?.message || '轮换失败')
  }
}

async function openConfigYaml() {
  loadingYaml.value = true
  try {
    const res = await api.get<ConfigYAMLResponse>('/config/yaml')
    configYamlPath.value = res.path || ''
    configYamlText.value = res.yaml || ''
    yamlVisible.value = true
  } catch (e: any) {
    message.error(e?.message || '读取 config.yaml 失败')
  } finally {
    loadingYaml.value = false
  }
}

async function runExports() {
  runningExports.value = true
  try {
    const res = await api.post<{ files: ExportedFile[] }>('/exports/run')
    exportedFiles.value = res.files || []
    exportsVisible.value = true
    if (exportedFiles.value.length > 0) {
      message.success(`静态导出完成，共生成 ${exportedFiles.value.length} 个文件`)
    } else {
      message.info('当前未配置 exports 规则')
    }
  } catch (e: any) {
    message.error(e?.message || '静态导出失败')
  } finally {
    runningExports.value = false
  }
}

async function doCopy(txt: string, label: string) {
  if (!txt) return
  if (await copyText(txt)) message.success(`已复制${label}`)
}

onMounted(() => load().catch(() => {}))
</script>
