import { ref } from 'vue'

export interface ToastItem {
  id: number
  text: string
  tone: 'info' | 'success' | 'error'
}

export const toasts = ref<ToastItem[]>([])
let seq = 0

export function toast(text: string, tone: ToastItem['tone'] = 'info', duration = 2800): void {
  const id = ++seq
  toasts.value.push({ id, text, tone })
  window.setTimeout(() => {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }, duration)
}
