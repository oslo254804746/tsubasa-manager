import { createRouter, createWebHistory } from 'vue-router'
import { useAppStore } from '@/stores/app'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/setup', name: 'setup', component: () => import('@/views/SetupView.vue'), meta: { public: true } },
    { path: '/login', name: 'login', component: () => import('@/views/LoginView.vue'), meta: { public: true } },
    {
      path: '/',
      component: () => import('@/layouts/MainLayout.vue'),
      children: [
        { path: '', name: 'overview', component: () => import('@/views/OverviewView.vue'), meta: { title: '概览' } },
        { path: 'nodes', name: 'nodes', component: () => import('@/views/NodesView.vue'), meta: { title: '节点管理' } },
        { path: 'subscriptions', name: 'subscriptions', component: () => import('@/views/SubscriptionsView.vue'), meta: { title: '订阅管理' } },
        { path: 'distribution', name: 'distribution', component: () => import('@/views/DistributionView.vue'), meta: { title: '订阅分发' } },
        { path: 'monitor', name: 'monitor', component: () => import('@/views/MonitorView.vue'), meta: { title: '网络监控' } },
        { path: 'devices', name: 'devices', component: () => import('@/views/DevicesView.vue'), meta: { title: '设备管理' } },
        { path: 'engine', name: 'engine', component: () => import('@/views/EngineView.vue'), meta: { title: '引擎管理' } },
        { path: 'logs', name: 'logs', component: () => import('@/views/LogsView.vue'), meta: { title: '运行日志' } },
        { path: 'settings', name: 'settings', component: () => import('@/views/SettingsView.vue'), meta: { title: '系统设置' } },
      ],
    },
  ],
})

router.beforeEach(async (to) => {
  const store = useAppStore()
  if (!store.authChecked) {
    await store.checkAuth()
  }
  if (!store.initialized && to.name !== 'setup') {
    return { name: 'setup' }
  }
  if (store.initialized && !store.authenticated && !to.meta.public) {
    return { name: 'login' }
  }
  if (store.initialized && store.authenticated && (to.name === 'login' || to.name === 'setup')) {
    return { name: 'overview' }
  }
  return true
})

export default router
