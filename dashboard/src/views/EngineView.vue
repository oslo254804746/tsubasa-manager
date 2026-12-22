<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">引擎管理</h1>
        <p class="tm-page-sub">管理官方 Yamabiko 独立可执行文件：自动校验 SHA-256 下载、版本切换回滚与离线导入</p>
      </div>
      <n-button size="small" :loading="checking" @click="checkReleases">检查官方更新</n-button>
    </div>

    <div class="grid grid-cols-1 lg:grid-cols-2 gap-4 mb-4">
      <div class="tm-card">
        <div class="font-semibold text-sm mb-2">当前激活引擎</div>
        <div class="text-2xl font-bold mb-1">{{ status?.active_version || '未安装 / 未激活' }}</div>
        <div class="mono text-xs break-all mb-2" style="color: var(--tm-text-secondary)">
          {{ status?.active_path || '请在下方安装官方版本或手动指定本地可执行文件' }}
        </div>
        <div class="flex flex-wrap gap-2 text-xs">
          <n-tag size="small">平台 {{ status?.os }}/{{ status?.arch }}</n-tag>
          <n-tag size="small" type="info">许可证：PolyForm Noncommercial 1.0.0</n-tag>
        </div>
        <div v-if="status?.detected_path && !status?.active_path" class="mt-3 pt-3 border-t" style="border-color: var(--tm-border)">
          <div class="text-xs mb-2">检测到系统已有 Yamabiko：<span class="mono">{{ status.detected_path }}</span></div>
          <n-button size="tiny" type="primary" @click="importLocal(status.detected_path)">直接导入并激活</n-button>
        </div>
      </div>

      <div class="tm-card">
        <div class="font-semibold text-sm mb-2">离线手动导入本地引擎</div>
        <p class="text-xs mb-3" style="color: var(--tm-text-secondary)">
          输入已下载的 <code>yamabiko</code> / <code>yamabiko.exe</code> 绝对路径。Manager 会执行 <code>-version</code> 校验后再登记。
        </p>
        <div class="flex gap-2">
          <n-input v-model:value="localPath" placeholder="/path/to/yamabiko 或 C:\...\yamabiko.exe" size="small" />
          <n-button size="small" type="primary" :loading="importing" @click="importLocal(localPath)">校验并导入</n-button>
        </div>
      </div>
    </div>

    <!-- Installed Versions -->
    <div class="tm-card mb-4 overflow-x-auto">
      <div class="font-semibold text-sm mb-3">已安装版本（支持一键切换与失败回滚）</div>
      <n-empty v-if="!status?.versions?.length" description="暂无已登记的 Yamabiko 版本" />
      <table v-else class="w-full text-sm border-collapse min-w-[680px]">
        <thead>
          <tr class="text-left text-xs border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
            <th class="py-2 pr-3">版本</th>
            <th class="py-2 pr-3">协议 / FEC</th>
            <th class="py-2 pr-3">来源</th>
            <th class="py-2 pr-3">SHA-256</th>
            <th class="py-2 pr-3">状态</th>
            <th class="py-2 text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="v in status.versions" :key="v.version" class="border-b" style="border-color: var(--tm-border)">
            <td class="py-2 pr-3 font-semibold">{{ v.version }}</td>
            <td class="py-2 pr-3 text-xs">v{{ v.wire_protocol }} · {{ v.fec_kernel || '-' }}</td>
            <td class="py-2 pr-3 text-xs">{{ v.source === 'official' ? '官方 Release' : '本地导入' }}</td>
            <td class="py-2 pr-3 mono text-xs">{{ v.sha256 ? `${v.sha256.slice(0, 12)}…` : '-' }}</td>
            <td class="py-2 pr-3">
              <n-tag size="small" :type="v.active ? 'success' : 'default'">{{ v.active ? '当前使用' : '备选' }}</n-tag>
            </td>
            <td class="py-2 text-right">
              <n-space justify="end" size="small">
                <n-button v-if="!v.active" size="tiny" type="primary" @click="activate(v.version)">切换激活</n-button>
                <n-button v-if="!v.active" size="tiny" type="error" @click="deleteVer(v.version)">移除记录</n-button>
              </n-space>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Official GitHub Releases -->
    <div class="tm-card">
      <div class="flex items-center justify-between mb-3">
        <div class="font-semibold text-sm">官方 Yamabiko GitHub Releases (AFK-in-RL/yamabiko)</div>
      </div>
      <n-empty v-if="releases.length === 0" description="点击右上角「检查官方更新」获取最新版本列表" />
      <div v-else class="flex flex-col gap-2">
        <div
          v-for="r in releases"
          :key="r.tag_name"
          class="p-3 rounded-lg border flex flex-wrap items-center justify-between gap-3"
          style="background: var(--tm-surface-muted); border-color: var(--tm-border)"
        >
          <div>
            <div class="font-semibold text-sm flex items-center gap-2">
              <span>{{ r.name || r.tag_name }}</span>
              <n-tag size="tiny" :type="r.compatible ? 'success' : 'warning'">
                {{ r.compatible ? `匹配 ${r.asset?.name}` : '无当前平台资产' }}
              </n-tag>
            </div>
            <div class="text-xs mt-0.5" style="color: var(--tm-text-secondary)">
              发布于 {{ formatTime(r.published_at) }} · {{ r.checksums ? '含 SHA256SUMS 校验' : '无校验文件' }}
            </div>
          </div>
          <n-button
            size="small"
            type="primary"
            :disabled="!r.compatible"
            :loading="installingTag === r.tag_name"
            @click="install(r.tag_name)"
          >
            下载校验并激活
          </n-button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useMessage } from 'naive-ui'
import { api, formatTime } from '@/api/client'
import { useAppStore } from '@/stores/app'
import type { EngineVersion, ReleaseInfo } from '@/types'

const store = useAppStore()
const message = useMessage()

const status = ref<{
  active_path: string
  active_version: string
  os: string
  arch: string
  versions: EngineVersion[]
  detected_path: string
} | null>(null)
const releases = ref<ReleaseInfo[]>([])
const localPath = ref('')
const checking = ref(false)
const importing = ref(false)
const installingTag = ref('')

async function load() {
  status.value = await api.get('/engine/status')
  await store.refreshOverview()
}

async function checkReleases() {
  checking.value = true
  try {
    releases.value = await api.get<ReleaseInfo[]>('/engine/releases')
    message.success(`获取到 ${releases.value.length} 个官方版本`)
  } catch (e: any) {
    message.error(e.message || '检查更新失败')
  } finally {
    checking.value = false
  }
}

async function install(tag: string) {
  installingTag.value = tag
  try {
    await api.post('/engine/install', { tag_name: tag, activate: true })
    message.success(`已安装并激活 ${tag}`)
    await load()
  } catch (e: any) {
    message.error(e.message || '安装失败')
  } finally {
    installingTag.value = ''
  }
}

async function activate(version: string) {
  try {
    await api.post('/engine/activate', { version })
    message.success(`已切换至 ${version}`)
    await load()
  } catch (e: any) {
    message.error(e.message || '切换失败')
  }
}

async function importLocal(path: string) {
  if (!path.trim()) return
  importing.value = true
  try {
    await api.post('/engine/import-local', { path: path.trim(), activate: true })
    message.success('本地引擎校验通过并已激活')
    localPath.value = ''
    await load()
  } catch (e: any) {
    message.error(e.message || '导入失败')
  } finally {
    importing.value = false
  }
}

async function deleteVer(version: string) {
  await api.del(`/engine/versions/${encodeURIComponent(version)}`)
  message.success('已移除记录')
  await load()
}

onMounted(() => load().catch(() => {}))
</script>
