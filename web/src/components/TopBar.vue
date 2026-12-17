<script setup lang="ts">
import { computed } from 'vue'
import Icon from './Icon.vue'
import logo from '../assets/logo.png'
import type { DisplayStatus } from '../composables/useNote'
import type { LockMode } from '../lib/api'
import type { ThemePref } from '../lib/theme'

const props = defineProps<{
  slug: string
  status: DisplayStatus
  statusLabel: string
  canShare: boolean
  lockMode: LockMode
  locked: boolean
  canEdit: boolean
  isOwner: boolean
  unlocked: boolean
  exists: boolean
  themePref: ThemePref
  themeLabel: string
  nextThemeLabel: string
  menuOpen: boolean
}>()

const emit = defineEmits<{
  (e: 'home'): void
  (e: 'copy-link'): void
  (e: 'lock'): void
  (e: 'theme'): void
  (e: 'toggle-menu'): void
  (e: 'status-click'): void
  (e: 'copy-all'): void
  (e: 'download'): void
  (e: 'delete'): void
  (e: 'relock'): void
  (e: 'unlock'): void
  (e: 'recover'): void
}>()

const lockIcon = computed(() => {
  if (props.lockMode === 'none') return 'lock-open'
  if (props.lockMode === 'edit') return 'lock-edit'
  return 'lock-view'
})

const lockBase = computed(() => {
  if (props.lockMode === 'none') return '未加保护'
  if (props.lockMode === 'edit') return '仅编辑加锁'
  return '查看和编辑加锁'
})

const lockTitle = computed(() => {
  const action = props.isOwner ? '点击修改保护' : '仅创建者可修改'
  return `${lockBase.value} · ${action}`
})

const themeIcon = computed(() => {
  if (props.themePref === 'light') return 'sun'
  if (props.themePref === 'dark') return 'moon'
  return 'auto'
})

const themeTitle = computed(() => `主题：${props.themeLabel}（切换为${props.nextThemeLabel}）`)

const statusTitle = computed(() => {
  switch (props.status) {
    case 'error':
      return '保存失败，点击重试'
    case 'conflict':
      return '版本冲突，点击处理'
    case 'too_large':
      return '内容超过大小上限，未保存'
    case 'offline':
      return '当前离线，修改会在恢复连接后保存'
    case 'saving':
      return '正在保存到服务器'
    case 'saved':
      return '已保存到服务器'
    case 'blank':
      return '空白便签，输入内容后自动保存'
    default:
      return '有尚未保存的修改'
  }
})

const linkTitle = computed(() => (props.canShare ? '复制链接' : '保存后可复制链接'))
const showRelock = computed(() => props.exists && props.unlocked && props.lockMode !== 'none')
const showUnlock = computed(() => props.exists && !props.canEdit && !props.locked && props.lockMode === 'edit')
const showRecover = computed(() => props.exists && !props.isOwner && props.lockMode !== 'none')
</script>

<template>
  <header class="topbar">
    <div class="topbar-inner">
      <a
        class="brand"
        href="/"
        :title="`新建便签（当前 ${slug}）`"
        aria-label="YuNote 宇见便签，返回新建"
        @click.prevent="emit('home')"
      >
        <img class="brand-logo" :src="logo" alt="" width="28" height="28" />
        <span class="brand-name">YuNote</span>
        <span class="brand-sub">宇见便签</span>
        <span v-if="slug" class="brand-slug" :title="slug">{{ slug }}</span>
      </a>

      <div class="actions">
        <button
          type="button"
          class="status-btn"
          :class="`status-${status}`"
          :title="statusTitle"
          :aria-label="statusTitle"
          data-testid="save-status"
          :data-status="status"
          @click="emit('status-click')"
        >
          <span class="status-dot" aria-hidden="true"></span>
          <span class="status-text">{{ statusLabel }}</span>
        </button>

        <button
          type="button"
          class="icon-btn"
          :title="linkTitle"
          :aria-label="linkTitle"
          data-testid="copy-link"
          @click="emit('copy-link')"
        >
          <Icon name="link" :size="19" />
        </button>

        <button
          type="button"
          class="icon-btn"
          :title="lockTitle"
          :aria-label="lockTitle"
          :data-lock-mode="lockMode"
          data-testid="lock-button"
          @click="emit('lock')"
        >
          <Icon :name="lockIcon" :size="19" />
        </button>

        <button
          type="button"
          class="icon-btn"
          :title="themeTitle"
          :aria-label="themeTitle"
          :data-theme-pref="themePref"
          data-testid="theme-toggle"
          @click="emit('theme')"
        >
          <Icon :name="themeIcon" :size="19" />
        </button>

        <div class="menu-anchor">
          <button
            type="button"
            class="icon-btn"
            title="更多操作"
            aria-label="更多操作"
            aria-haspopup="menu"
            :aria-expanded="menuOpen"
            data-testid="more-button"
            @click="emit('toggle-menu')"
          >
            <Icon name="more" :size="19" />
          </button>

          <div v-if="menuOpen" class="menu" role="menu" aria-label="更多操作" data-testid="more-menu">
            <button type="button" class="menu-item" role="menuitem" data-testid="menu-new" @click="emit('home')">
              <Icon name="plus" :size="17" />新建便签
            </button>
            <button v-if="!locked" type="button" class="menu-item" role="menuitem" data-testid="menu-copy-all" @click="emit('copy-all')">
              <Icon name="copy" :size="17" />复制全文
            </button>
            <button v-if="!locked" type="button" class="menu-item" role="menuitem" data-testid="menu-download" @click="emit('download')">
              <Icon name="download" :size="17" />下载 TXT
            </button>
            <button
              v-if="showUnlock"
              type="button"
              class="menu-item"
              role="menuitem"
              data-testid="menu-unlock"
              @click="emit('unlock')"
            >
              <Icon name="lock-open" :size="17" />解锁编辑
            </button>
            <button
              v-if="showRelock"
              type="button"
              class="menu-item"
              role="menuitem"
              data-testid="menu-relock"
              @click="emit('relock')"
            >
              <Icon name="lock" :size="17" />重新锁定
            </button>
            <button
              v-if="showRecover"
              type="button"
              class="menu-item"
              role="menuitem"
              data-testid="menu-recover"
              @click="emit('recover')"
            >
              <Icon name="key" :size="17" />恢复管理身份
            </button>
            <template v-if="isOwner && exists">
              <div class="menu-sep" role="separator"></div>
              <button
                type="button"
                class="menu-item is-danger"
                role="menuitem"
                data-testid="menu-delete"
                @click="emit('delete')"
              >
                <Icon name="trash" :size="17" />删除便签
              </button>
            </template>
          </div>
        </div>
      </div>
    </div>
  </header>
</template>
