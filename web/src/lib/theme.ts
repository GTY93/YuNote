import { computed, ref } from 'vue'

export type ThemePref = 'system' | 'light' | 'dark'
export type ResolvedTheme = 'light' | 'dark'

const STORAGE_KEY = 'yn_theme'

function readPref(): ThemePref {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (raw === 'light' || raw === 'dark' || raw === 'system') return raw
  } catch {
    /* storage may be unavailable in private mode */
  }
  return 'system'
}

const media = typeof window !== 'undefined' && window.matchMedia
  ? window.matchMedia('(prefers-color-scheme: dark)')
  : null

export const themePref = ref<ThemePref>(readPref())
export const systemDark = ref<boolean>(media ? media.matches : false)

export const resolvedTheme = computed<ResolvedTheme>(() => {
  if (themePref.value === 'system') return systemDark.value ? 'dark' : 'light'
  return themePref.value
})

export const themeLabel = computed(() => {
  switch (themePref.value) {
    case 'light':
      return '浅色'
    case 'dark':
      return '深色'
    default:
      return '跟随系统'
  }
})

export const nextThemeLabel = computed(() => {
  switch (themePref.value) {
    case 'light':
      return '深色'
    case 'dark':
      return '跟随系统'
    default:
      return '浅色'
  }
})

export function applyTheme(): void {
  const theme = resolvedTheme.value
  document.documentElement.dataset.theme = theme
  document.documentElement.style.colorScheme = theme
}

export function cycleTheme(): void {
  const order: ThemePref[] = ['system', 'light', 'dark']
  const idx = order.indexOf(themePref.value)
  themePref.value = order[(idx + 1) % order.length]
  try {
    localStorage.setItem(STORAGE_KEY, themePref.value)
  } catch {
    /* ignore */
  }
  applyTheme()
}

export function initTheme(): void {
  applyTheme()
  if (media) {
    const onChange = (e: MediaQueryListEvent) => {
      systemDark.value = e.matches
      applyTheme()
    }
    if (media.addEventListener) media.addEventListener('change', onChange)
    else if (media.addListener) media.addListener(onChange)
  }
}
