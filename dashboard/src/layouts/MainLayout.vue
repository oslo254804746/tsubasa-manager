<template>
  <n-layout has-sider style="height: 100vh">
    <n-layout-sider
      bordered
      collapse-mode="width"
      :collapsed-width="64"
      :width="224"
      :collapsed="collapsed"
      show-trigger
      class="hidden md:block"
      :style="{ background: 'var(--tm-sidebar)' }"
      @collapse="collapsed = true"
      @expand="collapsed = false"
    >
      <div class="flex items-center gap-2.5 px-4 h-16 border-b" style="border-color: var(--tm-border)">
        <div
          class="w-8 h-8 rounded-lg flex items-center justify-center font-bold text-white shrink-0"
          style="background: linear-gradient(135deg, #0e7490, #06b6d4)"
        >
          T
        </div>
        <div v-if="!collapsed" class="min-w-0">
          <div class="font-bold text-sm leading-tight truncate">Tsubasa Manager</div>
          <div class="text-xs truncate" style="color: var(--tm-text-secondary)">协议桥接与节点中心</div>
        </div>
      </div>
      <n-menu
        :value="activeKey"
        :collapsed="collapsed"
        :collapsed-width="64"
        :options="menuOptions"
        @update:value="handleNav"
      />
    </n-layout-sider>

    <n-drawer v-model:show="mobileDrawer" placement="left" :width="240">
      <n-drawer-content title="Tsubasa Manager" :body-content-style="{ padding: '8px 0' }">
        <n-menu :value="activeKey" :options="menuOptions" @update:value="handleMobileNav" />
      </n-drawer-content>
    </n-drawer>

    <n-layout>
      <n-layout-header
        bordered
        class="h-14 px-4 flex items-center justify-between gap-3"
        style="background: var(--tm-surface)"
      >
        <div class="flex items-center gap-2.5 min-w-0">
          <n-button quaternary circle class="md:hidden" @click="mobileDrawer = true">
            <template #icon><n-icon :component="MenuOutline" /></template>
          </n-button>
          <div class="font-semibold text-sm truncate">{{ currentTitle }}</div>
          <n-tag size="small" :type="store.engineReady ? 'success' : 'warning'" round class="hidden sm:inline-flex">
            {{ store.engineReady ? `Yamabiko ${store.engineVersion || '就绪'}` : '未配置引擎' }}
          </n-tag>
        </div>

        <div class="flex items-center gap-2 shrink-0">
          <!-- Connected Backend Badge -->
          <div
            class="hidden lg:flex items-center gap-1.5 px-2.5 py-1 rounded-full border text-xs"
            style="background: var(--tm-surface-muted); border-color: var(--tm-border)"
            :title="backendTooltip"
          >
            <span class="font-medium max-w-[140px] truncate">{{ backendName }}</span>
            <n-tag size="tiny" :type="exposureTagType" round>
              {{ exposureLabel }}
            </n-tag>
            <n-tag v-if="store.meta?.tls_enabled" size="tiny" type="success" round>
              TLS
            </n-tag>
          </div>

          <n-tag size="small" :type="store.sseConnected ? 'info' : 'default'" round :bordered="false">
            {{ store.sseConnected ? '实时同步' : '连接中' }}
          </n-tag>

          <n-button quaternary circle title="切换明暗主题" @click="store.toggleTheme()">
            <template #icon>
              <n-icon :component="store.darkMode ? SunnyOutline : MoonOutline" />
            </template>
          </n-button>

          <n-button quaternary size="small" @click="handleSwitchBackend">
            <template #icon><n-icon :component="SwapHorizontalOutline" /></template>
            <span class="hidden sm:inline">切换后端</span>
          </n-button>

          <n-button quaternary size="small" @click="handleDisconnect">
            <template #icon><n-icon :component="LogOutOutline" /></template>
            <span class="hidden sm:inline">断开连接</span>
          </n-button>
        </div>
      </n-layout-header>

      <n-layout-content
        class="tm-scrollbar"
        style="background: var(--tm-bg)"
        :content-style="{ padding: '20px 22px 36px', maxWidth: '1480px', margin: '0 auto' }"
      >
        <n-alert v-if="configWriteFailed" type="warning" class="mb-4" title="变更已应用，但未写入 config.yaml">
          重启后可能丢失本次变更。请检查配置目录的写入权限和挂载方式，再保存一次。
        </n-alert>
        <router-view />
      </n-layout-content>
    </n-layout>
  </n-layout>
</template>

<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, ref, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NIcon, type MenuOption } from 'naive-ui'
import {
  SpeedometerOutline,
  ServerOutline,
  CloudDownloadOutline,
  ShareSocialOutline,
  PulseOutline,
  PhonePortraitOutline,
  CubeOutline,
  TerminalOutline,
  SettingsOutline,
  SunnyOutline,
  MoonOutline,
  LogOutOutline,
  MenuOutline,
  SwapHorizontalOutline,
} from '@vicons/ionicons5'
import { configWriteFailed } from '@/api/client'
import { useAppStore } from '@/stores/app'

const store = useAppStore()
const route = useRoute()
const router = useRouter()
const collapsed = ref(false)
const mobileDrawer = ref(false)

const renderIcon = (icon: Component) => () => h(NIcon, null, { default: () => h(icon) })

const menuOptions: MenuOption[] = [
  { label: '概览', key: 'overview', icon: renderIcon(SpeedometerOutline) },
  { label: '节点管理', key: 'nodes', icon: renderIcon(ServerOutline) },
  { label: '订阅管理', key: 'subscriptions', icon: renderIcon(CloudDownloadOutline) },
  { label: '订阅分发', key: 'distribution', icon: renderIcon(ShareSocialOutline) },
  { label: '网络监控', key: 'monitor', icon: renderIcon(PulseOutline) },
  { label: '代理用户 / 设备', key: 'devices', icon: renderIcon(PhonePortraitOutline) },
  { label: '引擎管理', key: 'engine', icon: renderIcon(CubeOutline) },
  { label: '运行日志', key: 'logs', icon: renderIcon(TerminalOutline) },
  { label: '系统设置', key: 'settings', icon: renderIcon(SettingsOutline) },
]

const activeKey = computed(() => String(route.name || 'overview'))
const currentTitle = computed(() => String(route.meta.title || 'Tsubasa Manager'))

const backendName = computed(() => store.activeBackend?.name || '当前主机 (同源)')
const exposureMode = computed(() => store.meta?.exposure_mode || 'local')
const exposureLabel = computed(() => exposureMode.value.toUpperCase())
const exposureTagType = computed<'default' | 'warning' | 'error'>(() => {
  if (exposureMode.value === 'public') return 'error'
  if (exposureMode.value === 'lan') return 'warning'
  return 'default'
})
const backendTooltip = computed(() => {
  const url = store.activeBackend?.baseUrl || '同源 (/api/v1)'
  const tls = store.meta?.tls_enabled ? ' · TLS 已启用' : ''
  return `${backendName.value} (${url}) · ${exposureMode.value}${tls}`
})

function handleNav(key: string) {
  router.push({ name: key })
}

function handleMobileNav(key: string) {
  mobileDrawer.value = false
  router.push({ name: key })
}

function handleSwitchBackend() {
  router.push({ name: 'connect' })
}

function handleDisconnect() {
  store.disconnect()
  router.push({ name: 'connect' })
}

onMounted(async () => {
  store.connectSSE()
  await Promise.all([store.refreshOverview(), store.refreshNodes(), store.refreshMeta()]).catch(() => {})
})

onUnmounted(() => {
  store.disconnectSSE()
})
</script>
