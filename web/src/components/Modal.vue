<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import Icon from './Icon.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    subtitle?: string
    dismissible?: boolean
    width?: string
  }>(),
  { dismissible: true, width: '440px' },
)
const emit = defineEmits<{ (e: 'close'): void }>()
const panel = ref<HTMLElement | null>(null)

function onKey(e: KeyboardEvent): void {
  if (e.key === 'Escape' && props.open && props.dismissible) {
    e.stopPropagation()
    emit('close')
  }
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      document.addEventListener('keydown', onKey)
      document.body.classList.add('modal-open')
      await nextTick()
      const target =
        panel.value?.querySelector<HTMLElement>('[data-autofocus]') ??
        panel.value?.querySelector<HTMLElement>('.modal-body input, .modal-foot .btn-primary, .modal-foot button')
      if (target) target.focus({ preventScroll: true })
      else panel.value?.focus({ preventScroll: true })
    } else {
      document.removeEventListener('keydown', onKey)
      document.body.classList.remove('modal-open')
    }
  },
)

onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKey)
  document.body.classList.remove('modal-open')
})
</script>

<template>
  <Teleport to="body">
    <Transition name="modal">
      <div
        v-if="open"
        class="modal-overlay"
        role="presentation"
        @mousedown.self="dismissible && emit('close')"
      >
        <div
          ref="panel"
          class="modal"
          role="dialog"
          aria-modal="true"
          :aria-label="title"
          tabindex="-1"
          :style="{ maxWidth: width }"
        >
          <header class="modal-head">
            <div>
              <h2 class="modal-title">{{ title }}</h2>
              <p v-if="subtitle" class="modal-sub">{{ subtitle }}</p>
            </div>
            <button
              v-if="dismissible"
              type="button"
              class="icon-btn modal-close"
              aria-label="关闭"
              title="关闭"
              @click="emit('close')"
            >
              <Icon name="x" :size="18" />
            </button>
          </header>
          <div class="modal-body">
            <slot />
          </div>
          <footer v-if="$slots.footer" class="modal-foot">
            <slot name="footer" />
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
