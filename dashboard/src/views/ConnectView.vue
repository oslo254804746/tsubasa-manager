<template>
  <div class="min-h-screen flex flex-col" style="background: var(--tm-bg)">
    <!-- Top bar -->
    <header
      class="h-14 px-5 flex items-center justify-between border-b shrink-0"
      style="background: var(--tm-surface); border-color: var(--tm-border)"
    >
      <div class="flex items-center gap-2.5 min-w-0">
        <div
          class="w-8 h-8 rounded-lg flex items-center justify-center font-bold text-white shrink-0"
          style="background: linear-gradient(135deg, #0e7490, #06b6d4)"
        >
          T
        </div>
        <div class="min-w-0">
          <div class="font-bold text-sm leading-tight truncate">Tsubasa Manager</div>
          <div class="text-xs truncate" style="color: var(--tm-text-secondary)">标准解耦控制台 · Controller API</div>
        </div>
      </div>

      <div class="flex items-center gap-2 shrink-0">
        <n-button v-if="store.connected" size="small" type="primary" ghost @click="router.push({ name: 'overview' })">
          返回控制台
        </n-button>
        <n-button quaternary circle title="切换明暗主题" @click="store.toggleTheme()">
          <template #icon>
            <n-icon :component="store.darkMode ? SunnyOutline : MoonOutline" />
          </template>
        </n-button>
      </div>
    </header>

    <!-- Main content -->
    <main class="flex-1 w-full max-w-5xl mx-auto px-4 py-8">
      <div class="mb-6">
        <h1 class="tm-page-title">连接 Tsubasa Manager 后端</h1>
        <p class="tm-page-sub">
          采用 Clash / Mihomo 风格无状态 Bearer Token 认证（无 Cookie），可管理多台本地、局域网或公网桥接实例。
        </p>
      </div>

      <n-alert v-if="store.lastConnectError" type="error" class="mb-5" closable @close="store.lastConnectError = ''">
        {{ store.lastConnectError }}
      </n-alert>

      <div class="grid grid-cols-1 lg:grid-cols-12 gap-5">
        <!-- Saved Backends -->
        <section class="tm-card lg:col-span-6 flex flex-col gap-3">
          <div class="flex items-center justify-between">
            <div class="font-semibold text-sm">已保存的后端</div>
            <span class="text-xs tabular-nums" style="color: var(--tm-text-secondary)">
              {{ store.backends.length }} 个配置
            </span>
          </div>

          <n-empty
            v-if="store.backends.length === 0"
            description="暂无已保存的后端，请在右侧添加并连接"
            class="py-8"
          />

          <div v-else class="flex flex-col gap-2.5">
            <div
              v-for="b in store.backends"
              :key="b.id"
              class="p-3 rounded-lg border flex flex-col gap-2 transition-colors"
              :style="{
                borderColor: isCurrent(b) ? 'var(--tm-accent)' : 'var(--tm-border)',
                background: isCurrent(b) ? 'var(--tm-accent-soft)' : 'var(--tm-surface-muted)',
              }"
            >
              <div class="flex items-start justify-between gap-2">
                <div class="min-w-0">
                  <div class="flex items-center gap-2 flex-wrap">
                    <span class="font-semibold text-sm truncate">{{ b.name }}</span>
                    <n-tag v-if="isCurrent(b)" size="tiny" type="success" round>当前已连接</n-tag>
                    <n-tag size="tiny" :bordered="false" :type="b.secret ? 'info' : 'default'">
                      {{ b.secret ? 'Bearer Secret' : '无 Secret' }}
                    </n-tag>
                  </div>
                  <div class="mono text-xs mt-1 truncate" style="color: var(--tm-text-secondary)">
                    {{ b.baseUrl || '同源 (/api/v1)' }}
                  </div>
                </div>
              </div>

              <div class="flex items-center justify-end gap-2">
                <n-button size="tiny" @click="editProfile(b)">编辑</n-button>
                <n-button size="tiny" type="error" ghost @click="confirmDelete(b)">删除</n-button>
                <n-button
                  v-if="isCurrent(b)"
                  size="tiny"
                  type="primary"
                  @click="router.push({ name: 'overview' })"
                >
                  进入控制台
                </n-button>
                <n-button
                  v-else
                  size="tiny"
                  type="primary"
                  :loading="connectingId === b.id"
                  @click="connectSaved(b)"
                >
                  连接
                </n-button>
              </div>
            </div>
          </div>

          <div
            class="mt-auto pt-3 border-t text-xs leading-relaxed"
            style="border-color: var(--tm-border); color: var(--tm-text-secondary)"
          >
            支持通过 URL 快速直连并自动保存：
            <div class="mono mt-1 break-all">?api=https://bridge.example.com&amp;secret=YOUR_SECRET</div>
          </div>
        </section>

        <!-- Add / Edit & Test Form -->
        <section class="tm-card lg:col-span-6 flex flex-col gap-3">
          <div class="flex items-center justify-between">
            <div class="font-semibold text-sm">{{ editingId ? '编辑后端连接' : '添加 / 测试连接' }}</div>
            <n-button v-if="editingId" size="tiny" quaternary @click="resetForm">取消编辑</n-button>
          </div>

          <n-form label-placement="top" @submit.prevent="submitConnect">
            <n-form-item label="后端名称">
              <n-input v-model:value="form.name" placeholder="例如：本机开发机 / 公网桥接节点" />
            </n-form-item>

            <n-form-item label="API 地址 (baseUrl)">
              <div class="w-full">
                <n-input
                  v-model:value="form.baseUrl"
                  placeholder="http://127.0.0.1:18080 或 https://bridge.example.com"
                  class="mono"
                />
                <div class="text-xs mt-1" style="color: var(--tm-text-secondary)">
                  提示：同源可留空（当通过后端 <code>api.external_ui</code> 托管在 <code>/ui/</code> 时）。
                </div>
              </div>
            </n-form-item>

            <n-form-item label="API Secret">
              <div class="w-full">
                <n-input
                  v-model:value="form.secret"
                  type="password"
                  show-password-on="click"
                  placeholder="输入后端配置的 api.secret"
                  class="mono"
                  @keyup.enter="submitConnect"
                />
                <div class="text-xs mt-1" style="color: var(--tm-text-secondary)">
                  本机同源面板可免密。跨域连接请设置 <code>api.secret</code>，或在本机后端的 <code>api.cors_origins</code> 中明确允许此面板来源。
                </div>
              </div>
            </n-form-item>

            <div class="flex flex-wrap gap-2 mt-2">
              <n-button :loading="testing" @click="testConnection">测试连接</n-button>
              <n-button type="primary" class="flex-1" :loading="submitting" @click="submitConnect">
                {{ editingId ? '保存并连接' : '添加并连接' }}
              </n-button>
            </div>
          </n-form>

          <!-- Test result preview -->
          <div
            v-if="probeResult"
            class="p-3 rounded-lg border text-xs flex flex-col gap-1.5 mt-1"
            style="background: var(--tm-surface-muted); border-color: var(--tm-border)"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="font-semibold text-teal-600 dark:text-cyan-400">连接验证成功</span>
              <div class="flex items-center gap-1.5">
                <n-tag size="tiny" :type="exposureTagType(probeResult.exposure_mode)">
                  {{ probeResult.exposure_mode.toUpperCase() }}
                </n-tag>
                <n-tag size="tiny" :type="probeResult.tls_enabled ? 'success' : 'default'">
                  {{ probeResult.tls_enabled ? 'TLS ON' : 'TLS OFF' }}
                </n-tag>
                <n-tag size="tiny" :bordered="false">
                  认证: {{ probeResult.auth_mode }}
                </n-tag>
              </div>
            </div>
            <div>版本：<span class="mono">{{ probeResult.version || '-' }}</span> · API v{{ probeResult.api_version }}</div>
            <div>
              引擎：{{ probeResult.engine_ready ? `Yamabiko ${probeResult.engine_version || '就绪'}` : '未就绪' }}
              · {{ probeResult.os }}/{{ probeResult.arch }}
            </div>
            <div v-if="probeResult.config_path" class="truncate">
              配置：<span class="mono">{{ probeResult.config_path }}</span>
            </div>
            <div v-if="probeResult.tls_fingerprint" class="truncate">
              TLS 指纹：<span class="mono">{{ probeResult.tls_fingerprint }}</span>
            </div>
          </div>

          <div class="text-xs leading-relaxed mt-1" style="color: var(--tm-text-secondary)">
            若当前页面为 HTTPS 而目标后端为 HTTP，浏览器会拦截混合内容请求；请为后端启用 HTTPS 或改用本地托管的 <code>/ui/</code>。
          </div>
        </section>
      </div>
    </main>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useDialog, useMessage } from 'naive-ui'
import { SunnyOutline, MoonOutline } from '@vicons/ionicons5'
import { useAppStore } from '@/stores/app'
import type { BackendMeta, BackendProfile } from '@/types'

const store = useAppStore()
const router = useRouter()
const message = useMessage()
const dialog = useDialog()

const editingId = ref<string>('')
const form = ref({
  name: '',
  baseUrl: '',
  secret: '',
})

const testing = ref(false)
const submitting = ref(false)
const connectingId = ref('')
const probeResult = ref<BackendMeta | null>(null)

function isCurrent(b: BackendProfile): boolean {
  return store.connected && store.activeBackendId === b.id
}

function exposureTagType(mode: string): 'default' | 'warning' | 'error' {
  if (mode === 'public') return 'error'
  if (mode === 'lan') return 'warning'
  return 'default'
}

function resetForm() {
  editingId.value = ''
  form.value = { name: '', baseUrl: '', secret: '' }
  probeResult.value = null
}

function editProfile(b: BackendProfile) {
  editingId.value = b.id
  form.value = { name: b.name, baseUrl: b.baseUrl, secret: b.secret }
  probeResult.value = null
}

function confirmDelete(b: BackendProfile) {
  dialog.warning({
    title: '删除后端配置',
    content: `确定从本地列表移除「${b.name}」吗？（不会影响远端服务本身）`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      store.removeBackend(b.id)
      if (editingId.value === b.id) resetForm()
      message.success('已移除后端配置')
    },
  })
}

async function connectSaved(b: BackendProfile) {
  connectingId.value = b.id
  try {
    await store.connectSavedBackend(b.id)
    message.success(`已连接到 ${b.name}`)
    router.push({ name: 'overview' })
  } catch (e: any) {
    message.error(e?.message || '连接失败')
  } finally {
    connectingId.value = ''
  }
}

async function testConnection() {
  testing.value = true
  probeResult.value = null
  try {
    const res = await store.probeBackend(form.value.baseUrl, form.value.secret)
    probeResult.value = res.meta
    message.success('连接测试通过')
  } catch (e: any) {
    message.error(e?.message || '测试连接失败')
  } finally {
    testing.value = false
  }
}

async function submitConnect() {
  submitting.value = true
  try {
    const saved = await store.connectWithProfile({
      id: editingId.value || undefined,
      name: form.value.name,
      baseUrl: form.value.baseUrl,
      secret: form.value.secret,
    })
    message.success(`已连接到 ${saved.name}`)
    resetForm()
    router.push({ name: 'overview' })
  } catch (e: any) {
    message.error(e?.message || '连接失败')
  } finally {
    submitting.value = false
  }
}
</script>
