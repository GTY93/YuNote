<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import TopBar from './components/TopBar.vue'
import LockScreen from './components/LockScreen.vue'
import ProtectionDialog from './components/ProtectionDialog.vue'
import RecoveryDialog from './components/RecoveryDialog.vue'
import ConflictDialog from './components/ConflictDialog.vue'
import Modal from './components/Modal.vue'
import PasswordField from './components/PasswordField.vue'
import Icon from './components/Icon.vue'
import { useNote } from './composables/useNote'
import { ApiError, type LockMode } from './lib/api'
import { copyText } from './lib/clipboard'
import { downloadText } from './lib/text'
import { toast, toasts } from './lib/toast'
import { cycleTheme, initTheme, nextThemeLabel, themeLabel, themePref } from './lib/theme'

const note = reactive(useNote())

const ta = ref<HTMLTextAreaElement | null>(null)
const clipInput = ref<HTMLInputElement | HTMLTextAreaElement | null>(null)
const menuOpen = ref(false)

const lockScreenBusy = ref(false)
const lockScreenError = ref('')

const protection = reactive({ open: false, busy: false, error: '' })
const recoveryDialog = reactive({ open: false, code: '', firstTime: true })
const conflictDlg = reactive({ open: false, busy: false })
const deleteDlg = reactive({ open: false, busy: false, error: '', password: '' })
const unlockDlg = reactive({ open: false, busy: false, error: '', password: '' })
const recoverDlg = reactive({ open: false, busy: false, error: '', code: '' })
const clipboardDlg = reactive({ open: false, mode: 'link' as 'link' | 'text', text: '' })
const saveFailedDlg = reactive({ open: false })

const showEditor = computed(
  () => note.loaded && !note.fatal && !note.notFound && !note.deleted && !note.locked,
)
const showLockScreen = computed(() => note.loaded && note.locked && !note.deleted && !note.notFound)
const placeholder = computed(() => {
  if (!note.canEdit) return note.lockMode === 'edit' ? '仅可查看，解锁后可编辑' : ''
  return '在这里写点什么…'
})

// --- editor sizing ---------------------------------------------------------
function resize(): void {
  const el = ta.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${el.scrollHeight}px`
}

function maybeFocus(): void {
  if (!showEditor.value || !note.canEdit) return
  const desktop = window.matchMedia('(min-width: 721px) and (pointer: fine)').matches
  if (!desktop) return
  void nextTick(() => {
    const el = ta.value
    if (!el) return
    el.focus({ preventScroll: true })
    try {
      const end = el.value.length
      el.setSelectionRange(end, end)
    } catch {
      /* ignore */
    }
  })
}

function onInput(event: Event): void {
  const el = event.target as HTMLTextAreaElement
  note.onInput(el.value)
  resize()
}

function onKeydown(event: KeyboardEvent): void {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault()
    void manualSave()
  }
}

async function manualSave(): Promise<void> {
  if (!note.canEdit || note.locked) return
  if (note.tooLarge) {
    toast('内容超过 1 MiB 上限，请精简后再保存', 'error')
    return
  }
  const ok = await note.flush()
  if (ok && note.exists) toast('已保存', 'success', 1600)
}

// --- top bar actions -------------------------------------------------------
async function onHome(): Promise<void> {
  menuOpen.value = false
  const ok = await note.startNew()
  if (!ok) saveFailedDlg.open = true
}

async function copyLink(): Promise<void> {
  menuOpen.value = false
  if (!note.exists) {
    toast('请先输入内容，保存成功后再复制链接')
    return
  }
  if (note.dirty || note.status === 'saving') {
    toast('正在保存，请稍候再复制链接')
    return
  }
  const ok = await copyText(note.shareUrl)
  if (ok) {
    if (note.lockMode === 'none') toast('链接已复制 · 持链接者可查看和修改', 'success', 3200)
    else toast('链接已复制', 'success', 1800)
  } else {
    clipboardDlg.mode = 'link'
    clipboardDlg.text = note.shareUrl
    clipboardDlg.open = true
  }
}

async function copyAll(): Promise<void> {
  menuOpen.value = false
  if (!note.exists && note.body === '') {
    toast('还没有可复制的内容')
    return
  }
  const ok = await copyText(note.body)
  if (ok) toast('全文已复制', 'success', 1800)
  else {
    clipboardDlg.mode = 'text'
    clipboardDlg.text = note.body
    clipboardDlg.open = true
  }
}

function downloadTxt(): void {
  menuOpen.value = false
  downloadText(`YuNote-${note.slug || 'note'}.txt`, note.body)
}

function onLockClick(): void {
  menuOpen.value = false
  if (note.exists && !note.isOwner) {
    toast('仅创建者可修改保护设置')
    return
  }
  if (note.exists && (note.dirty || note.status === 'saving')) {
    toast('请等待当前修改保存完成后再修改保护')
    return
  }
  protection.error = ''
  protection.open = true
}

function onStatusClick(): void {
  switch (note.status) {
    case 'conflict':
      conflictDlg.open = true
      break
    case 'error':
    case 'offline':
      void note.saveNow()
      break
    case 'too_large':
      toast('内容超过 1 MiB 上限，请精简后再保存', 'error')
      break
    default:
      break
  }
}

// --- protection / recovery -------------------------------------------------
async function submitProtection(payload: { lockMode: LockMode; currentPassword: string; newPassword: string }): Promise<void> {
  protection.busy = true
  protection.error = ''
  try {
    const res = await note.setProtection(payload)
    protection.open = false
    if (res.deferred) {
      toast(payload.lockMode === 'none' ? '已取消保护' : '保护设置将在首次保存时生效')
    } else {
      toast('保护设置已更新', 'success')
    }
    maybeFocus()
  } catch (err) {
    protection.error = err instanceof ApiError ? err.message : '保存失败，请重试'
  } finally {
    protection.busy = false
  }
}

function openRecover(): void {
  recoverDlg.code = ''
  recoverDlg.error = ''
  recoverDlg.open = true
}

async function submitRecover(): Promise<void> {
  if (!recoverDlg.code.trim()) {
    recoverDlg.error = '请输入恢复码'
    return
  }
  recoverDlg.busy = true
  recoverDlg.error = ''
  try {
    await note.recover(recoverDlg.code)
    recoverDlg.open = false
    recoverDlg.code = ''
    toast('已恢复管理身份', 'success')
  } catch (err) {
    recoverDlg.error = err instanceof ApiError ? err.message : '恢复失败，请重试'
  } finally {
    recoverDlg.busy = false
  }
}

// --- unlock / relock -------------------------------------------------------
function openUnlock(): void {
  menuOpen.value = false
  unlockDlg.password = ''
  unlockDlg.error = ''
  unlockDlg.open = true
}

async function submitLockUnlock(password: string): Promise<void> {
  if (!password) return
  lockScreenBusy.value = true
  lockScreenError.value = ''
  try {
    await note.unlock(password)
    maybeFocus()
  } catch (err) {
    lockScreenError.value = err instanceof ApiError ? err.message : '解锁失败，请重试'
  } finally {
    lockScreenBusy.value = false
  }
}

async function submitUnlockDialog(): Promise<void> {
  if (!unlockDlg.password) return
  unlockDlg.busy = true
  unlockDlg.error = ''
  try {
    await note.unlock(unlockDlg.password)
    unlockDlg.open = false
    unlockDlg.password = ''
    toast('已解锁，可以编辑', 'success', 1800)
    maybeFocus()
  } catch (err) {
    unlockDlg.error = err instanceof ApiError ? err.message : '解锁失败，请重试'
  } finally {
    unlockDlg.busy = false
  }
}

async function onRelock(): Promise<void> {
  menuOpen.value = false
  const ok = await note.relock()
  if (ok) toast('已重新锁定')
  else toast('当前修改尚未保存，无法锁定', 'error')
}

// --- delete ----------------------------------------------------------------
function openDelete(): void {
  menuOpen.value = false
  deleteDlg.password = ''
  deleteDlg.error = ''
  deleteDlg.open = true
}

async function submitDelete(): Promise<void> {
  if (note.lockMode !== 'none' && !deleteDlg.password) {
    deleteDlg.error = '请输入当前密码'
    return
  }
  deleteDlg.busy = true
  deleteDlg.error = ''
  try {
    await note.remove(deleteDlg.password)
    deleteDlg.open = false
    toast('便签已删除', 'success')
  } catch (err) {
    deleteDlg.error = err instanceof ApiError ? err.message : '删除失败，请重试'
  } finally {
    deleteDlg.busy = false
  }
}

// --- conflict --------------------------------------------------------------
function downloadLocalCopy(): void {
  downloadText(`YuNote-${note.slug}-本地副本.txt`, note.body)
  toast('本地副本已下载', 'success', 1800)
}

function loadCloudVersion(): void {
  note.resolveLoadCloud()
  conflictDlg.open = false
  void nextTick(resize)
  toast('已加载云端版本', 'success', 1800)
}

async function overwriteCloud(): Promise<void> {
  conflictDlg.busy = true
  const ok = await note.resolveOverwrite()
  conflictDlg.busy = false
  if (ok) {
    conflictDlg.open = false
    toast('已用本地内容覆盖云端', 'success', 1800)
  } else if (note.conflict) {
    toast('云端又有更新，请重新选择', 'error')
  }
}

// --- clipboard fallback ----------------------------------------------------
function selectClip(): void {
  const el = clipInput.value
  if (!el) return
  el.focus()
  el.select()
}

// --- new note while save failed --------------------------------------------
function retryFromFailedDialog(): void {
  void (async () => {
    const ok = await note.flush()
    if (ok) {
      saveFailedDlg.open = false
      window.location.href = '/'
    } else {
      toast('仍然保存失败，请检查网络连接', 'error')
    }
  })()
}

// --- watchers / lifecycle --------------------------------------------------
watch(
  () => note.recoveryCode,
  (code) => {
    if (code) {
      recoveryDialog.code = code
      recoveryDialog.firstTime = true
      recoveryDialog.open = true
      note.recoveryCode = ''
    }
  },
)

watch(
  () => note.conflict,
  (value) => {
    if (value) conflictDlg.open = true
  },
)

watch(
  () => note.body,
  () => {
    void nextTick(resize)
  },
)

watch(
  () => note.loaded,
  (loaded) => {
    if (loaded) {
      void nextTick(() => {
        resize()
        maybeFocus()
      })
    }
  },
)

watch(
  () => clipboardDlg.open,
  (open) => {
    if (open) void nextTick(selectClip)
  },
)

function reloadPage(): void {
  window.location.reload()
}

function onDocClick(event: MouseEvent): void {
  if (!menuOpen.value) return
  const target = event.target as HTMLElement | null
  if (target && target.closest('.menu-anchor')) return
  menuOpen.value = false
}

function onDocKey(event: KeyboardEvent): void {
  if (event.key === 'Escape' && menuOpen.value) menuOpen.value = false
}

onMounted(async () => {
  initTheme()
  note.bindListeners()
  document.addEventListener('click', onDocClick, true)
  document.addEventListener('keydown', onDocKey)
  await note.boot()
  await nextTick()
  resize()
  maybeFocus()
})

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocClick, true)
  document.removeEventListener('keydown', onDocKey)
})
</script>

<template>
  <div class="app">
    <TopBar
      :slug="note.slug"
      :status="note.status"
      :status-label="note.statusLabel"
      :can-share="note.canShare"
      :lock-mode="note.lockMode"
      :locked="note.locked"
      :can-edit="note.canEdit"
      :is-owner="note.isOwner"
      :unlocked="note.unlocked"
      :exists="note.exists"
      :theme-pref="themePref"
      :theme-label="themeLabel"
      :next-theme-label="nextThemeLabel"
      :menu-open="menuOpen"
      @home="onHome"
      @copy-link="copyLink"
      @lock="onLockClick"
      @theme="cycleTheme"
      @toggle-menu="menuOpen = !menuOpen"
      @status-click="onStatusClick"
      @copy-all="copyAll"
      @download="downloadTxt"
      @delete="openDelete"
      @relock="onRelock"
      @unlock="openUnlock"
      @recover="openRecover"
    />

    <main class="main">
      <!-- Editor -->
      <div v-if="showEditor" class="editor-wrap">
        <textarea
          ref="ta"
          class="editor"
          data-testid="editor"
          :value="note.body"
          :readonly="!note.canEdit"
          :placeholder="placeholder"
          aria-label="便签正文"
          autocomplete="off"
          autocapitalize="off"
          autocorrect="off"
          spellcheck="false"
          wrap="soft"
          @input="onInput"
          @keydown="onKeydown"
          @compositionstart="note.setComposing(true)"
          @compositionend="note.setComposing(false)"
        ></textarea>
        <div class="editor-foot">
          <button
            v-if="!note.canEdit && note.lockMode === 'edit' && note.exists"
            type="button"
            class="unlock-inline"
            data-testid="unlock-inline"
            @click="openUnlock"
          >
            <Icon name="lock-open" :size="15" />解锁编辑
          </button>
          <span class="spacer"></span>
          <span class="count" :class="{ 'is-over': note.tooLarge }" data-testid="char-count">{{ note.charCount }} 字</span>
        </div>
      </div>

      <!-- View-locked -->
      <LockScreen
        v-else-if="showLockScreen"
        :slug="note.slug"
        :is-owner="note.isOwner"
        :busy="lockScreenBusy"
        :error="lockScreenError"
        @unlock="submitLockUnlock"
        @recover="openRecover"
      />

      <!-- Deleted / unknown -->
      <div v-else-if="note.loaded && (note.notFound || note.deleted)" class="center-state">
        <div class="state-card">
          <div class="state-icon">
            <Icon :name="note.deleted ? 'trash' : 'file'" :size="26" />
          </div>
          <h1 class="state-title">{{ note.deleted ? '便签已删除' : '便签不存在' }}</h1>
          <p class="state-text">
            {{
              note.deleted
                ? '这张便签已删除，旧链接不再返回任何内容。'
                : '这个链接可能从未保存过内容、已过期，或已经被删除。'
            }}
          </p>
          <a class="btn btn-primary btn-block" href="/" data-testid="notfound-new">新建一张便签</a>
        </div>
      </div>

      <!-- Fatal -->
      <div v-else-if="note.fatal" class="center-state">
        <div class="state-card">
          <div class="state-icon"><Icon name="alert" :size="26" /></div>
          <h1 class="state-title">暂时无法打开</h1>
          <p class="state-text">{{ note.fatal }}</p>
          <button type="button" class="btn btn-primary btn-block" @click="reloadPage">重试</button>
        </div>
      </div>

      <!-- Loading -->
      <div v-else-if="!note.loaded" class="center-state">
        <p class="state-hint">载入中…</p>
      </div>
    </main>

    <!-- Protection dialog -->
    <ProtectionDialog
      :open="protection.open"
      :current-mode="note.lockMode"
      :is-protected="note.exists ? note.lockMode !== 'none' : !!note.pendingProtection"
      :is-new="!note.exists"
      :min-length="note.config.minPasswordLength"
      :busy="protection.busy"
      :error="protection.error"
      @close="protection.open = false"
      @submit="submitProtection"
    />

    <!-- Recovery code (shown once) -->
    <RecoveryDialog
      :open="recoveryDialog.open"
      :code="recoveryDialog.code"
      :first-time="recoveryDialog.firstTime"
      @close="recoveryDialog.open = false"
    />

    <!-- Conflict -->
    <ConflictDialog
      :open="conflictDlg.open"
      :conflict="note.conflict"
      :busy="conflictDlg.busy"
      @close="conflictDlg.open = false"
      @download="downloadLocalCopy"
      @load-cloud="loadCloudVersion"
      @overwrite="overwriteCloud"
    />

    <!-- Delete -->
    <Modal
      :open="deleteDlg.open"
      title="删除便签"
      subtitle="删除后旧链接立即失效，正文会被清除且无法恢复。"
      :dismissible="!deleteDlg.busy"
      width="420px"
      @close="deleteDlg.open = false"
    >
      <p class="form-note">删除会同时撤销所有已解锁的会话；已被他人复制的内容无法收回。</p>
      <div v-if="note.lockMode !== 'none'" class="field">
        <label class="field-label" for="delete-password">当前密码</label>
        <PasswordField
          id="delete-password"
          v-model="deleteDlg.password"
          placeholder="输入密码以确认删除"
          aria-label="当前密码"
          autofocus
        />
      </div>
      <p v-if="deleteDlg.error" class="form-error" role="alert">
        <Icon name="alert" :size="16" /><span>{{ deleteDlg.error }}</span>
      </p>
      <template #footer>
        <button type="button" class="btn btn-ghost" :disabled="deleteDlg.busy" @click="deleteDlg.open = false">取消</button>
        <button type="button" class="btn btn-danger" :disabled="deleteDlg.busy" data-testid="delete-confirm" @click="submitDelete">
          {{ deleteDlg.busy ? '删除中…' : '确认删除' }}
        </button>
      </template>
    </Modal>

    <!-- Unlock edit -->
    <Modal
      :open="unlockDlg.open"
      title="解锁编辑"
      subtitle="此便签设置了编辑密码，验证后即可修改内容。"
      :dismissible="!unlockDlg.busy"
      width="400px"
      @close="unlockDlg.open = false"
    >
      <PasswordField
        v-model="unlockDlg.password"
        placeholder="编辑密码"
        aria-label="编辑密码"
        :invalid="!!unlockDlg.error"
        autofocus
        @enter="submitUnlockDialog"
      />
      <p v-if="unlockDlg.error" class="form-error" role="alert">
        <Icon name="alert" :size="16" /><span>{{ unlockDlg.error }}</span>
      </p>
      <p class="form-note">解锁状态仅在当前浏览器保持约 {{ note.config.sessionTtlHours }} 小时。</p>
      <template #footer>
        <button type="button" class="btn btn-ghost" :disabled="unlockDlg.busy" @click="unlockDlg.open = false">取消</button>
        <button type="button" class="btn btn-primary" :disabled="unlockDlg.busy || !unlockDlg.password" data-testid="unlock-dialog-submit" @click="submitUnlockDialog">
          {{ unlockDlg.busy ? '验证中…' : '解锁' }}
        </button>
      </template>
    </Modal>

    <!-- Recover owner -->
    <Modal
      :open="recoverDlg.open"
      title="恢复管理身份"
      subtitle="输入首次设置保护时保存的一次性恢复码。"
      :dismissible="!recoverDlg.busy"
      width="440px"
      @close="recoverDlg.open = false"
    >
      <input
        v-model="recoverDlg.code"
        class="input mono-input"
        type="text"
        inputmode="text"
        placeholder="XXXX-XXXX-XXXX-XXXX-XXXX"
        aria-label="恢复码"
        autocomplete="off"
        autocapitalize="characters"
        spellcheck="false"
        data-autofocus
        @keydown.enter.prevent="submitRecover"
      />
      <p v-if="recoverDlg.error" class="form-error" role="alert">
        <Icon name="alert" :size="16" /><span>{{ recoverDlg.error }}</span>
      </p>
      <p class="form-note">恢复后会生成新的恢复码，旧恢复码立即失效；恢复管理身份不会绕过查看密码。</p>
      <template #footer>
        <button type="button" class="btn btn-ghost" :disabled="recoverDlg.busy" @click="recoverDlg.open = false">取消</button>
        <button type="button" class="btn btn-primary" :disabled="recoverDlg.busy" data-testid="recover-submit" @click="submitRecover">
          {{ recoverDlg.busy ? '验证中…' : '恢复管理身份' }}
        </button>
      </template>
    </Modal>

    <!-- Clipboard fallback -->
    <Modal
      :open="clipboardDlg.open"
      :title="clipboardDlg.mode === 'link' ? '手动复制链接' : '手动复制全文'"
      subtitle="浏览器未允许自动写入剪贴板，请手动复制下面的内容。"
      width="440px"
      @close="clipboardDlg.open = false"
    >
      <input
        v-if="clipboardDlg.mode === 'link'"
        ref="clipInput"
        class="input mono-input"
        type="text"
        readonly
        :value="clipboardDlg.text"
        aria-label="便签链接"
        @focus="selectClip"
      />
      <textarea
        v-else
        ref="clipInput"
        class="input clip-area"
        readonly
        rows="6"
        :value="clipboardDlg.text"
        aria-label="便签全文"
        @focus="selectClip"
      ></textarea>
      <template #footer>
        <button type="button" class="btn btn-ghost" @click="selectClip">全选</button>
        <button type="button" class="btn btn-primary" @click="clipboardDlg.open = false">完成</button>
      </template>
    </Modal>

    <!-- Save failed before creating a new note -->
    <Modal :open="saveFailedDlg.open" title="尚未保存成功" width="420px" @close="saveFailedDlg.open = false">
      <p class="form-note">
        当前修改还没有写入服务器。直接新建会离开本页并丢失这些内容，请先重试保存或下载副本。
      </p>
      <template #footer>
        <button type="button" class="btn btn-ghost" @click="downloadTxt">下载副本</button>
        <button type="button" class="btn btn-primary" data-testid="retry-save" @click="retryFromFailedDialog">重试保存</button>
      </template>
    </Modal>

    <!-- Toasts -->
    <div class="toasts" aria-live="polite">
      <TransitionGroup name="toast">
        <div v-for="item in toasts" :key="item.id" class="toast" :class="`toast-${item.tone}`">{{ item.text }}</div>
      </TransitionGroup>
    </div>
  </div>
</template>
