<script setup lang="ts">
const props = withDefaults(defineProps<{ name: string; size?: number }>(), { size: 20 })

// Hand-drawn linear icon set (24px grid, 1.75 stroke) so the UI stays
// consistent without shipping an icon font or external requests.
const icons: Record<string, string> = {
  copy: '<rect x="9" y="9" width="11" height="11" rx="2.2"/><path d="M5 15V5.5A2.5 2.5 0 0 1 7.5 3H17"/>',
  link: '<path d="M10.2 13.8a4 4 0 0 0 5.66 0l2.8-2.8a4 4 0 0 0-5.66-5.66l-1.4 1.4"/><path d="M13.8 10.2a4 4 0 0 0-5.66 0l-2.8 2.8a4 4 0 0 0 5.66 5.66l1.4-1.4"/>',
  lock: '<rect x="4.5" y="10.5" width="15" height="10" rx="2.6"/><path d="M8 10.5V7.6a4 4 0 0 1 8 0v2.9"/><circle cx="12" cy="15.6" r="1.15" fill="currentColor" stroke="none"/>',
  'lock-open': '<rect x="4.5" y="10.5" width="15" height="10" rx="2.6"/><path d="M8 10.5V7.6a4 4 0 0 1 7.6-1.7"/><circle cx="12" cy="15.6" r="1.15" fill="currentColor" stroke="none"/>',
  'lock-edit': '<rect x="3.6" y="10.5" width="12.4" height="10" rx="2.4"/><path d="M6.8 10.5V7.6a3.9 3.9 0 0 1 7.8 0v2.9"/><path d="M15.2 19.4l4.2-4.2 1.6 1.6-4.2 4.2-2.1.5z"/><circle cx="9.8" cy="15.5" r="1.1" fill="currentColor" stroke="none"/>',
  'lock-view': '<rect x="4.5" y="10.5" width="15" height="10" rx="2.6"/><path d="M8 10.5V7.6a4 4 0 0 1 8 0v2.9"/><path d="M8.4 15.6s1.5-2.1 3.6-2.1 3.6 2.1 3.6 2.1-1.5 2.1-3.6 2.1-3.6-2.1-3.6-2.1z"/><circle cx="12" cy="15.6" r=".85" fill="currentColor" stroke="none"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2.8v2.2M12 19v2.2M2.8 12H5M19 12h2.2M5.5 5.5L7 7M17 17l1.5 1.5M18.5 5.5L17 7M7 17l-1.5 1.5"/>',
  moon: '<path d="M20 14.4A8.4 8.4 0 0 1 9.6 4 7 7 0 1 0 20 14.4z"/>',
  auto: '<rect x="3" y="4.5" width="18" height="12" rx="2.2"/><path d="M8.5 20h7M12 16.5V20"/>',
  more: '<circle cx="12" cy="5.4" r="1.35" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.35" fill="currentColor" stroke="none"/><circle cx="12" cy="18.6" r="1.35" fill="currentColor" stroke="none"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  download: '<path d="M12 4v11.2M7.8 11.2L12 15.4l4.2-4.2"/><path d="M5 19.6h14"/>',
  trash: '<path d="M4.5 7h15M9.5 7V4.8h5V7M6.6 7l.8 12a1.6 1.6 0 0 0 1.6 1.5h6a1.6 1.6 0 0 0 1.6-1.5l.8-12"/>',
  check: '<path d="M5 12.6l4.6 4.6L19 7.4"/>',
  'cloud-off': '<path d="M4 4l16 16"/><path d="M8.2 18.5h9.3a3.6 3.6 0 0 0 .8-7.1A5.6 5.6 0 0 0 8.7 8.3"/><path d="M5.8 10.5A4.1 4.1 0 0 0 7.2 18.5"/>',
  alert: '<path d="M12 4.6l8.4 14.4H3.6z"/><path d="M12 10v4.1"/><circle cx="12" cy="16.9" r=".9" fill="currentColor" stroke="none"/>',
  refresh: '<path d="M19.2 12a7.2 7.2 0 1 1-2.1-5.1"/><path d="M19.4 4.6V9.2H14.8"/>',
  eye: '<path d="M2.6 12S6.2 5.6 12 5.6 21.4 12 21.4 12 17.8 18.4 12 18.4 2.6 12 2.6 12z"/><circle cx="12" cy="12" r="2.7"/>',
  'eye-off': '<path d="M2.6 12S6.2 5.6 12 5.6 21.4 12 21.4 12 17.8 18.4 12 18.4 2.6 12 2.6 12z"/><circle cx="12" cy="12" r="2.7"/><path d="M4.5 4.5l15 15"/>',
  x: '<path d="M6.2 6.2l11.6 11.6M17.8 6.2L6.2 17.8"/>',
  key: '<circle cx="8.2" cy="15.4" r="3.6"/><path d="M10.8 12.8L19 4.6M15.6 7.8l2.5 2.5M13 10.4l1.9 1.9"/>',
  file: '<path d="M6.6 3.6h6.8l4.6 4.6v12.2H6.6z"/><path d="M13.4 3.6v4.6H18"/>',
  info: '<circle cx="12" cy="12" r="8.4"/><path d="M12 11v5.2"/><circle cx="12" cy="7.9" r=".95" fill="currentColor" stroke="none"/>',
  pen: '<path d="M4 20l4.4-1 10-10-3.4-3.4-10 10z"/><path d="M13.6 6.6L17 10"/>',
  arrow: '<path d="M19 12H5M11 6l-6 6 6 6"/>',
  clock: '<circle cx="12" cy="12" r="8.4"/><path d="M12 7.4V12l3.2 2"/>',
  shield: '<path d="M12 3.6l7 3v5.4c0 4.2-2.8 7.4-7 8.6-4.2-1.2-7-4.4-7-8.6V6.6z"/>',
}
</script>

<template>
  <svg
    :width="props.size"
    :height="props.size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.75"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    focusable="false"
    v-html="icons[props.name] || ''"
  />
</template>
