<template>
  <div>
    <div class="tm-page-header">
      <div>
        <h1 class="tm-page-title">系统设置</h1>
        <p class="tm-page-sub">运行模式、端口区间、测速目标、认证安全与开源许可证说明</p>
      </div>
      <n-button size="small" type="primary" :loading="saving" @click="save">保存设置</n-button>
    </div>

    <div v-if="settings" class="grid grid-cols-1 lg:grid-cols-2 gap-4">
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
            <n-form-item label="按需空闲回收（秒）"><n-input-number v-model:value="settings.idle_timeout_sec" :min="10" :max="86400" class="w-full" /></n-form-item>
            <n-form-item label="异常最大重试次数"><n-input-number v-model:value="settings.max_retries" :min="0" :max="50" class="w-full" /></n-form-item>
          </div>
          <div class="grid grid-cols-2 gap-3">
            <n-form-item label="Web 监听地址"><n-input v-model:value="settings.web_listen" /></n-form-item>
            <n-form-item label="订阅服务监听地址"><n-input v-model:value="settings.sub_listen" /></n-form-item>
          </div>
        </n-form>
      </div>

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

      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">测速与探测目标</div>
        <n-form-item label="TCP 连通性探测 URL"><n-input v-model:value="settings.probe_url" /></n-form-item>
        <n-form-item label="UDP 探测目标（host:port）"><n-input v-model:value="settings.udp_probe_target" /></n-form-item>
        <n-form-item label="下载测速 URL"><n-input v-model:value="settings.speedtest_url" /></n-form-item>
      </div>

      <div class="tm-card">
        <div class="font-semibold text-sm mb-3">安全与认证</div>
        <div class="mb-4">
          <div class="text-xs mb-1" style="color: var(--tm-text-secondary)">全局订阅 Token（独立于管理员会话）</div>
          <div class="flex gap-2">
            <n-input :value="settings.global_sub_token" readonly type="password" show-password-on="click" class="mono text-xs" />
            <n-button @click="rotateToken">轮换 Token</n-button>
          </div>
        </div>
        <div class="border-t pt-3" style="border-color: var(--tm-border)">
          <div class="text-xs font-semibold mb-2">修改管理员密码</div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2 mb-2">
            <n-input v-model:value="curPwd" type="password" show-password-on="click" placeholder="当前密码" size="small" />
            <n-input v-model:value="newPwd" type="password" show-password-on="click" placeholder="新密码（至少 6 位）" size="small" />
          </div>
          <n-button size="small" @click="changePassword">更新密码</n-button>
        </div>
      </div>

      <div class="tm-card lg:col-span-2">
        <div class="font-semibold text-sm mb-2">许可证与第三方声明</div>
        <div class="text-xs leading-relaxed" style="color: var(--tm-text-secondary)">
          <div>• <strong>Tsubasa Manager</strong>：MIT License，仅做配置编排、进程监督、订阅导出与可视化管理，不修改或重新授权上游代码。</div>
          <div>• <strong>Tsubasa / Yamabiko</strong>（AFK-in-RL）：使用 <strong>PolyForm Noncommercial 1.0.0</strong> 非商业许可证，作为独立外部进程运行，由用户自行下载或经 Manager 校验安装。商业用途与重新分发须单独向作者取得授权。</div>
          <div>• <strong>Mihomo</strong>（MetaCubeX）：GPL-3.0，仅作为独立代理内核读取本程序生成的标准 YAML / Proxy Provider / Verge 扩展脚本。</div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useMessage } from 'naive-ui'
import { api } from '@/api/client'
import type { Settings } from '@/types'

const message = useMessage()
const settings = ref<Settings | null>(null)
const saving = ref(false)
const curPwd = ref('')
const newPwd = ref('')

async function load() {
  settings.value = await api.get<Settings>('/settings')
}

async function save() {
  if (!settings.value) return
  saving.value = true
  try {
    await api.put('/settings', settings.value)
    message.success('设置已保存并应用')
  } catch (e: any) {
    message.error(e.message || '保存失败')
  } finally {
    saving.value = false
  }
}

async function rotateToken() {
  const res = await api.post<{ global_sub_token: string }>('/settings/rotate-sub-token')
  if (settings.value) settings.value.global_sub_token = res.global_sub_token
  message.success('全局订阅 Token 已轮换（旧订阅地址已失效）')
}

async function changePassword() {
  try {
    await api.put('/auth/password', { current_password: curPwd.value, new_password: newPwd.value })
    message.success('管理员密码已修改')
    curPwd.value = ''
    newPwd.value = ''
  } catch (e: any) {
    message.error(e.message || '修改失败')
  }
}

onMounted(() => load().catch(() => {}))
</script>
