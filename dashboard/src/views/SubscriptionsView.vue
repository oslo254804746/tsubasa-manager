<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">订阅管理</h1>
        <p class="tm-page-sub">管理上游 Tsubasa 订阅源，支持增量更新、保留自定义名称/端口及失败回滚</p>
      </div>
      <div class="flex gap-2">
        <n-button size="small" :loading="refreshingAll" @click="refreshAll">全部刷新</n-button>
        <n-button size="small" type="primary" @click="openAdd">添加订阅</n-button>
      </div>
    </div>

    <div class="tm-card overflow-x-auto">
      <n-empty v-if="subs.length === 0" description="暂无上游订阅源，点击右上角添加" />
      <table v-else class="w-full text-sm border-collapse min-w-[780px]">
        <thead>
          <tr class="text-left text-xs border-b" style="color: var(--tm-text-secondary); border-color: var(--tm-border)">
            <th class="py-2 pr-3">名称</th>
            <th class="py-2 pr-3">订阅地址</th>
            <th class="py-2 pr-3">节点数</th>
            <th class="py-2 pr-3">更新间隔</th>
            <th class="py-2 pr-3">最近状态</th>
            <th class="py-2 pr-3">更新时间</th>
            <th class="py-2 text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="s in subs" :key="s.id" class="border-b" style="border-color: var(--tm-border)">
            <td class="py-2.5 pr-3 font-medium">
              {{ s.name }}
              <n-tag v-if="!s.enabled" size="tiny" class="ml-1">已停用</n-tag>
            </td>
            <td class="py-2.5 pr-3 mono text-xs max-w-xs truncate">{{ s.url }}</td>
            <td class="py-2.5 pr-3 tabular-nums">{{ s.node_count }}</td>
            <td class="py-2.5 pr-3 tabular-nums">{{ s.interval_minutes }} 分钟</td>
            <td class="py-2.5 pr-3">
              <n-tooltip v-if="s.last_error">
                <template #trigger>
                  <n-tag size="small" type="error">失败</n-tag>
                </template>
                {{ s.last_error }}
              </n-tooltip>
              <n-tag v-else-if="s.last_status === 'ok'" size="small" type="success">正常</n-tag>
              <n-tag v-else size="small">待更新</n-tag>
            </td>
            <td class="py-2.5 pr-3 text-xs">{{ formatTime(s.last_updated) }}</td>
            <td class="py-2.5 text-right whitespace-nowrap">
              <n-space justify="end" size="small">
                <n-button size="tiny" type="primary" :loading="refreshingId === s.id" @click="refreshOne(s.id)">刷新</n-button>
                <n-button size="tiny" @click="openHistory(s)">历史</n-button>
                <n-button size="tiny" @click="openEdit(s)">编辑</n-button>
                <n-button size="tiny" type="error" @click="removeSub(s)">删除</n-button>
              </n-space>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <n-modal v-model:show="modalVisible" preset="card" :title="editingId ? '编辑订阅' : '添加订阅'" style="max-width: 520px">
      <n-form>
        <n-form-item label="订阅名称"><n-input v-model:value="form.name" placeholder="例如：主力节点源" /></n-form-item>
        <n-form-item label="订阅地址（HTTP/HTTPS）"><n-input v-model:value="form.url" placeholder="https://example.com/tsubasa-sub" /></n-form-item>
        <n-form-item label="自动更新间隔（分钟）"><n-input-number v-model:value="form.interval_minutes" :min="15" :max="10080" class="w-full" /></n-form-item>
        <n-checkbox v-model:checked="form.enabled">启用自动更新</n-checkbox>
      </n-form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button @click="modalVisible = false">取消</n-button>
          <n-button type="primary" @click="saveSub">保存</n-button>
        </div>
      </template>
    </n-modal>

    <n-drawer v-model:show="historyVisible" :width="460">
      <n-drawer-content :title="`更新历史 · ${historyTitle}`">
        <n-empty v-if="historyList.length === 0" description="暂无更新记录" />
        <div v-else class="flex flex-col gap-2">
          <div v-for="h in historyList" :key="h.id" class="p-3 rounded-lg border text-xs" style="background: var(--tm-surface-muted); border-color: var(--tm-border)">
            <div class="flex items-center justify-between mb-1">
              <n-tag size="tiny" :type="h.status === 'ok' ? 'success' : 'error'">{{ h.status === 'ok' ? '成功' : '失败（已回滚）' }}</n-tag>
              <span style="color: var(--tm-text-secondary)">{{ formatTime(h.created_at) }}</span>
            </div>
            <div>{{ h.message }}</div>
          </div>
        </div>
      </n-drawer-content>
    </n-drawer>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useDialog, useMessage } from 'naive-ui'
import { api, formatTime } from '@/api/client'
import { useAppStore } from '@/stores/app'
import type { SubscriptionHistory, SubscriptionItem } from '@/types'

const store = useAppStore()
const message = useMessage()
const dialog = useDialog()
const subs = ref<SubscriptionItem[]>([])
const refreshingId = ref<number | null>(null)
const refreshingAll = ref(false)

const modalVisible = ref(false)
const editingId = ref<number | null>(null)
const form = ref({ name: '', url: '', interval_minutes: 360, enabled: true })

const historyVisible = ref(false)
const historyTitle = ref('')
const historyList = ref<SubscriptionHistory[]>([])

async function load() {
  subs.value = await api.get<SubscriptionItem[]>('/subscriptions')
}

function openAdd() {
  editingId.value = null
  form.value = { name: '', url: '', interval_minutes: 360, enabled: true }
  modalVisible.value = true
}

function openEdit(s: SubscriptionItem) {
  editingId.value = s.id
  form.value = { name: s.name, url: s.url, interval_minutes: s.interval_minutes, enabled: s.enabled }
  modalVisible.value = true
}

async function saveSub() {
  try {
    if (editingId.value) await api.put(`/subscriptions/${editingId.value}`, form.value)
    else await api.post('/subscriptions', form.value)
    message.success('保存成功')
    modalVisible.value = false
    await load()
  } catch (e: any) {
    message.error(e.message || '保存失败')
  }
}

async function refreshOne(id: number) {
  refreshingId.value = id
  try {
    const res = await api.post<{ status: string; added: number; updated: number; removed: number; error?: string }>(`/subscriptions/${id}/refresh`)
    if (res.status === 'ok') message.success(`更新成功：新增 ${res.added}，更新 ${res.updated}，移除 ${res.removed}`)
    else message.error(res.error || '更新失败，已保留原配置')
    await Promise.all([load(), store.refreshNodes()])
  } catch (e: any) {
    message.error(e.message || '刷新失败')
  } finally {
    refreshingId.value = null
  }
}

async function refreshAll() {
  refreshingAll.value = true
  try {
    await api.post('/subscriptions/refresh-all')
    message.success('全部订阅已触发刷新')
    await Promise.all([load(), store.refreshNodes()])
  } catch (e: any) {
    message.error(e.message || '刷新失败')
  } finally {
    refreshingAll.value = false
  }
}

async function openHistory(s: SubscriptionItem) {
  historyTitle.value = s.name
  historyList.value = await api.get<SubscriptionHistory[]>(`/subscriptions/${s.id}/history`)
  historyVisible.value = true
}

function removeSub(s: SubscriptionItem) {
  dialog.warning({
    title: '删除订阅',
    content: `确定删除订阅「${s.name}」吗？（已有节点不会被删除，仅解除关联）`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      await api.del(`/subscriptions/${s.id}`)
      message.success('订阅已删除')
      await load()
    },
  })
}

onMounted(() => load().catch(() => {}))
</script>
