<script setup lang="ts">
import { ref } from 'vue'
import Icon from './Icon.vue'

const props = withDefaults(
  defineProps<{
    id?: string
    modelValue: string
    placeholder?: string
    autocomplete?: string
    autofocus?: boolean
    ariaLabel?: string
    invalid?: boolean
  }>(),
  { placeholder: '', autocomplete: 'current-password', autofocus: false, ariaLabel: '密码', invalid: false },
)
const emit = defineEmits<{ (e: 'update:modelValue', value: string): void; (e: 'enter'): void }>()
const visible = ref(false)

function onInput(event: Event): void {
  emit('update:modelValue', (event.target as HTMLInputElement).value)
}
</script>

<template>
  <div class="pw-field">
    <span class="pw-icon"><Icon name="lock" :size="17" /></span>
    <input
      :id="props.id"
      class="pw-input"
      :type="visible ? 'text' : 'password'"
      :value="props.modelValue"
      :placeholder="props.placeholder"
      :autocomplete="props.autocomplete"
      :aria-label="props.ariaLabel"
      :aria-invalid="props.invalid || undefined"
      :data-autofocus="props.autofocus ? '' : undefined"
      autocapitalize="off"
      autocorrect="off"
      spellcheck="false"
      @input="onInput"
      @keydown.enter.prevent="emit('enter')"
    />
    <button
      type="button"
      class="pw-toggle"
      :aria-label="visible ? '隐藏密码' : '显示密码'"
      :title="visible ? '隐藏密码' : '显示密码'"
      @click="visible = !visible"
    >
      <Icon :name="visible ? 'eye-off' : 'eye'" :size="18" />
    </button>
  </div>
</template>
