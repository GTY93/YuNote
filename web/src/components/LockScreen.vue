<script setup lang="ts">
import { ref } from 'vue'
import Icon from './Icon.vue'
import PasswordField from './PasswordField.vue'

const props = defineProps<{
  slug: string
  isOwner: boolean
  busy: boolean
  error: string
}>()

const emit = defineEmits<{
  (e: 'unlock', password: string): void
  (e: 'recover'): void
}>()

const password = ref('')

function submit(): void {
  if (props.busy || !password.value) return
  emit('unlock', password.value)
}
</script>

<template>
  <div class="center-state">
    <div class="state-card">
      <div class="state-icon"><Icon name="lock-view" :size="26" /></div>
      <h1 class="state-title">此便签已加锁</h1>
      <p class="state-text">输入查看密码后，才能查看、复制和编辑其中的内容。</p>
      <form class="state-form" @submit.prevent="submit">
        <PasswordField
          v-model="password"
          placeholder="查看密码"
          aria-label="查看密码"
          :invalid="!!error"
          autofocus
        />
        <p v-if="error" class="form-error" role="alert">
          <Icon name="alert" :size="16" />
          <span>{{ error }}</span>
        </p>
        <button class="btn btn-primary btn-block" type="submit" :disabled="busy || !password" data-testid="unlock-submit">
          {{ busy ? '验证中…' : '解锁' }}
        </button>
      </form>
      <p class="state-hint">密码由创建者设置，忘记后无法直接找回。</p>
      <button type="button" class="link-btn" data-testid="recover-link" @click="emit('recover')">
        <Icon name="key" :size="15" />恢复管理身份
      </button>
    </div>
  </div>
</template>
