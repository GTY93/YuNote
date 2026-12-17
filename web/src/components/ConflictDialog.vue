<script setup lang="ts">
import Modal from './Modal.vue'
import Icon from './Icon.vue'
import type { ConflictInfo } from '../composables/useNote'
import { formatTime } from '../lib/text'

defineProps<{
  open: boolean
  conflict: ConflictInfo | null
  busy: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'download'): void
  (e: 'load-cloud'): void
  (e: 'overwrite'): void
}>()
</script>

<template>
  <Modal
    :open="open && !!conflict"
    title="版本冲突"
    subtitle="便签已在其他设备更新。两份内容都不会被自动丢弃，请选择处理方式。"
    :dismissible="!busy"
    width="460px"
    @close="emit('close')"
  >
    <p v-if="conflict" class="conflict-meta">
      云端版本：第 {{ conflict.revision }} 次保存<template v-if="conflict.updatedAt">，更新于 {{ formatTime(conflict.updatedAt) }}</template>
    </p>

    <div class="conflict-actions">
      <button type="button" class="btn btn-ghost" data-testid="conflict-download" :disabled="busy" @click="emit('download')">
        <Icon name="download" :size="18" />
        <span>保留我的副本<small>下载当前编辑内容为 TXT，稍后可手动合并</small></span>
      </button>
      <button type="button" class="btn btn-ghost" data-testid="conflict-load" :disabled="busy" @click="emit('load-cloud')">
        <Icon name="cloud-off" :size="18" />
        <span>加载云端版本<small>采用云端内容，放弃这台设备上未保存的修改</small></span>
      </button>
      <button type="button" class="btn btn-primary" data-testid="conflict-overwrite" :disabled="busy" @click="emit('overwrite')">
        <Icon name="pen" :size="18" />
        <span>确认以本地覆盖<small>用这台设备上的内容替换云端版本</small></span>
      </button>
    </div>

    <p class="form-note">覆盖前会再次校验云端版本和编辑权限；如果云端又被修改，会继续提示冲突。</p>
  </Modal>
</template>
