<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Modal from './Modal.vue'
import PasswordField from './PasswordField.vue'
import Icon from './Icon.vue'
import type { LockMode } from '../lib/api'

const props = defineProps<{
  open: boolean
  currentMode: LockMode
  isProtected: boolean
  isNew: boolean
  minLength: number
  busy: boolean
  error: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'submit', payload: { lockMode: LockMode; currentPassword: string; newPassword: string }): void
}>()

const target = ref<LockMode>('none')
const currentPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const localError = ref('')

watch(
  () => props.open,
  (open) => {
    if (open) {
      target.value = props.currentMode
      currentPassword.value = ''
      newPassword.value = ''
      confirmPassword.value = ''
      localError.value = ''
    }
  },
)

const needsCurrent = computed(() => props.isProtected)
const needsNew = computed(() => target.value !== 'none' && (!props.isProtected || newPassword.value !== '' || confirmPassword.value !== ''))

const message = computed(() => localError.value || props.error)

function choose(mode: LockMode): void {
  target.value = mode
  localError.value = ''
}

function submit(): void {
  localError.value = ''
  if (needsCurrent.value && !currentPassword.value) {
    localError.value = '请输入当前密码'
    return
  }
  if (target.value !== 'none') {
    const keepExisting = props.isProtected && newPassword.value === '' && confirmPassword.value === ''
    if (!keepExisting) {
      if (newPassword.value.length < props.minLength) {
        localError.value = `新密码至少需要 ${props.minLength} 位`
        return
      }
      if (newPassword.value !== confirmPassword.value) {
        localError.value = '两次输入的密码不一致'
        return
      }
    }
  }
  emit('submit', {
    lockMode: target.value,
    currentPassword: currentPassword.value,
    newPassword: newPassword.value,
  })
}
</script>

<template>
  <Modal
    :open="open"
    :title="isProtected ? '修改保护设置' : '设置保护'"
    :subtitle="isNew ? '保护设置会在首次保存时生效，避免正文先被公开。' : undefined"
    :dismissible="!busy"
    @close="emit('close')"
  >
    <div class="radio-list" role="radiogroup" aria-label="保护模式">
      <label class="radio-card" :class="{ 'is-active': target === 'none' }">
        <input type="radio" name="lock-mode" value="none" :checked="target === 'none'" @change="choose('none')" />
        <span class="radio-dot" aria-hidden="true"></span>
        <span>
          <span class="radio-title">不保护</span>
          <span class="radio-desc">持链接者可查看和修改</span>
        </span>
      </label>
      <label class="radio-card" :class="{ 'is-active': target === 'edit' }">
        <input type="radio" name="lock-mode" value="edit" :checked="target === 'edit'" @change="choose('edit')" />
        <span class="radio-dot" aria-hidden="true"></span>
        <span>
          <span class="radio-title">仅编辑加锁</span>
          <span class="radio-desc">持链接者可查看、复制、下载，输入密码后才能编辑</span>
        </span>
      </label>
      <label class="radio-card" :class="{ 'is-active': target === 'view' }">
        <input type="radio" name="lock-mode" value="view" :checked="target === 'view'" @change="choose('view')" />
        <span class="radio-dot" aria-hidden="true"></span>
        <span>
          <span class="radio-title">查看和编辑加锁</span>
          <span class="radio-desc">持链接者需输入密码才能查看和编辑</span>
        </span>
      </label>
    </div>

    <div v-if="needsCurrent" class="field">
      <label class="field-label" for="protect-current">当前密码</label>
      <PasswordField
        id="protect-current"
        v-model="currentPassword"
        placeholder="输入当前密码以确认修改"
        autocomplete="current-password"
        aria-label="当前密码"
      />
    </div>

    <template v-if="target !== 'none'">
      <div class="field">
        <label class="field-label" for="protect-new">
          {{ isProtected ? '新密码（留空表示不修改）' : '密码' }}
        </label>
        <PasswordField
          id="protect-new"
          v-model="newPassword"
          :placeholder="isProtected ? '不修改请留空' : `至少 ${minLength} 位，支持中文和符号`"
          autocomplete="new-password"
          aria-label="新密码"
        />
      </div>
      <div v-if="needsNew" class="field">
        <label class="field-label" for="protect-confirm">确认密码</label>
        <PasswordField
          id="protect-confirm"
          v-model="confirmPassword"
          placeholder="再次输入密码"
          autocomplete="new-password"
          aria-label="确认密码"
        />
      </div>
    </template>

    <p v-if="message" class="form-error" role="alert">
      <Icon name="alert" :size="16" />
      <span>{{ message }}</span>
    </p>

    <p class="form-note">
      <template v-if="target !== 'none'">
        密码只保存在服务器，不会写入链接或浏览器本地存储；忘记密码无法直接找回。清除浏览器数据或更换设备可能丢失管理权，首次设置保护时会生成一次性恢复码，请妥善保管。
      </template>
      <template v-else>
        取消保护后，持链接者可直接查看和修改。切换保护会立即撤销其他设备的解锁状态。
      </template>
    </p>

    <template #footer>
      <button type="button" class="btn btn-ghost" :disabled="busy" @click="emit('close')">取消</button>
      <button type="button" class="btn btn-primary" :disabled="busy" data-testid="protect-submit" @click="submit">
        {{ busy ? '保存中…' : '保存设置' }}
      </button>
    </template>
  </Modal>
</template>
