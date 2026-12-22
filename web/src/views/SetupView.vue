<template>
  <div class="min-h-screen flex items-center justify-center p-4" style="background: var(--tm-bg)">
    <div class="tm-card w-full max-w-md" style="padding: 32px 28px">
      <div class="flex items-center gap-3 mb-6">
        <div
          class="w-10 h-10 rounded-xl flex items-center justify-center font-bold text-white text-lg"
          style="background: linear-gradient(135deg, #0e7490, #06b6d4)"
        >
          T
        </div>
        <div>
          <h1 class="m-0 text-xl font-bold">初始化 Tsubasa Manager</h1>
          <p class="m-0 text-xs mt-0.5" style="color: var(--tm-text-secondary)">请设置管理面板登录密码（至少 6 位）</p>
        </div>
      </div>

      <n-alert type="info" class="mb-5" :show-icon="true">
        管理面板与订阅服务采用独立认证：本密码仅用于管理界面登录，节点密码将加密存储并通过环境变量传给 Yamabiko。
      </n-alert>

      <n-form @submit.prevent="submit">
        <n-form-item label="管理员密码">
          <n-input v-model:value="password" type="password" show-password-on="click" placeholder="请输入至少 6 位密码" />
        </n-form-item>
        <n-form-item label="确认密码">
          <n-input v-model:value="confirm" type="password" show-password-on="click" placeholder="再次输入密码" @keyup.enter="submit" />
        </n-form-item>
        <n-button type="primary" block :loading="loading" @click="submit">
          完成初始化并进入控制台
        </n-button>
      </n-form>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useMessage } from 'naive-ui'
import { useAppStore } from '@/stores/app'

const store = useAppStore()
const router = useRouter()
const message = useMessage()
const password = ref('')
const confirm = ref('')
const loading = ref(false)

async function submit() {
  if (password.value.length < 6) {
    message.warning('密码长度至少为 6 位')
    return
  }
  if (password.value !== confirm.value) {
    message.warning('两次输入的密码不一致')
    return
  }
  loading.value = true
  try {
    await store.setup(password.value)
    message.success('初始化成功')
    router.push({ name: 'overview' })
  } catch (e: any) {
    message.error(e.message || '初始化失败')
  } finally {
    loading.value = false
  }
}
</script>
