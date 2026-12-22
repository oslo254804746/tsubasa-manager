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
          <h1 class="m-0 text-xl font-bold">Tsubasa Manager</h1>
          <p class="m-0 text-xs mt-0.5" style="color: var(--tm-text-secondary)">登录本地节点管理控制台</p>
        </div>
      </div>

      <n-form @submit.prevent="submit">
        <n-form-item label="管理员密码">
          <n-input
            v-model:value="password"
            type="password"
            show-password-on="click"
            placeholder="请输入管理员密码"
            @keyup.enter="submit"
          />
        </n-form-item>
        <n-button type="primary" block :loading="loading" @click="submit">
          登录控制台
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
const loading = ref(false)

async function submit() {
  if (!password.value) {
    message.warning('请输入密码')
    return
  }
  loading.value = true
  try {
    await store.login(password.value)
    router.push({ name: 'overview' })
  } catch (e: any) {
    message.error(e.message || '登录失败')
  } finally {
    loading.value = false
  }
}
</script>
