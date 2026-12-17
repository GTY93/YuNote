<script setup lang="ts">
import { ref, watch } from 'vue'
import Modal from './Modal.vue'
import Icon from './Icon.vue'
import { copyText } from '../lib/clipboard'

const props = defineProps<{
  open: boolean
  code: string
  firstTime: boolean
}>()

const emit = defineEmits<{ (e: 'close'): void }>()
const copied = ref(false)

watch(
  () => props.open,
  (open) => {
    if (open) copied.value = false
  },
)

async function copy(): Promise<void> {
  const ok = await copyText(props.code)
  if (ok) {
    copied.value = true
    window.setTimeout(() => (copied.value = false), 2000)
  }
}
</script>

<template>
  <Modal
    :open="open"
    :title="firstTime ? '请保存恢复码' : '新的恢复码'"
    subtitle="恢复码只显示这一次，关闭后无法再次查看。"
    :dismissible="false"
    width="460px"
    @close="emit('close')"
  >
    <div class="code-box">
      <span class="code-text" data-testid="recovery-code">{{ code }}</span>
      <button type="button" class="icon-btn" :title="copied ? '已复制' : '复制恢复码'" :aria-label="copied ? '已复制' : '复制恢复码'" @click="copy">
        <Icon :name="copied ? 'check' : 'copy'" :size="18" />
      </button>
    </div>

    <p class="form-note">
      恢复码用于在丢失浏览器数据或更换设备后恢复创建者管理身份（修改保护、删除便签）。
    </p>
    <p class="form-note">
      恢复码不能绕过查看密码，也无法恢复便签正文；每次使用后会轮换，旧恢复码立即失效。
    </p>
    <p class="form-note">
      请离线保存（例如密码管理器或纸质记录），不要与便签链接放在一起。
    </p>

    <template #footer>
      <button type="button" class="btn btn-primary btn-block" data-testid="recovery-confirm" @click="emit('close')">
        我已保存，关闭
      </button>
    </template>
  </Modal>
</template>
