<template>
  <n-config-provider
    :theme="store.darkMode ? darkTheme : null"
    :theme-overrides="themeOverrides"
    :locale="zhCN"
    :date-locale="dateZhCN"
  >
    <n-message-provider>
      <n-dialog-provider>
        <router-view />
      </n-dialog-provider>
    </n-message-provider>
  </n-config-provider>
</template>

<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { darkTheme, zhCN, dateZhCN, type GlobalThemeOverrides } from 'naive-ui'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import { setUnauthorizedHandler } from '@/api/client'

const store = useAppStore()
const router = useRouter()

const themeOverrides = computed<GlobalThemeOverrides>(() => ({
  common: {
    primaryColor: store.darkMode ? '#06b6d4' : '#0e7490',
    primaryColorHover: store.darkMode ? '#22d3ee' : '#0891b2',
    primaryColorPressed: store.darkMode ? '#0891b2' : '#155e75',
    primaryColorSuppl: store.darkMode ? '#06b6d4' : '#0e7490',
    borderRadius: '8px',
  },
}))

onMounted(() => {
  setUnauthorizedHandler(() => {
    store.authenticated = false
    store.disconnectSSE()
    if (router.currentRoute.value.name !== 'login' && router.currentRoute.value.name !== 'setup') {
      router.push({ name: store.initialized ? 'login' : 'setup' })
    }
  })
})
</script>
