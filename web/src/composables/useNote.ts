import { computed, ref } from 'vue'
import { api, ApiError, type ConfigResponse, type LockMode, type NotePayload } from '../lib/api'
import { countChars, utf8Bytes } from '../lib/text'

export const DEBOUNCE_MS = 700
export const MAX_WAIT_MS = 5000

export type DisplayStatus = 'blank' | 'dirty' | 'saving' | 'saved' | 'offline' | 'error' | 'conflict' | 'too_large'

export interface ConflictInfo {
  revision: number
  body: string
  updatedAt: number
}

export interface PendingProtection {
  lockMode: LockMode
  password: string
}

const defaultConfig: ConfigResponse = {
  version: '',
  allowCreate: true,
  maxBytes: 1024 * 1024,
  minPasswordLength: 8,
  maxPasswordBytes: 256,
  sessionTtlHours: 12,
  ticketTtlMinutes: 30,
}

export function useNote() {
  // --- reactive state -------------------------------------------------------
  const config = ref<ConfigResponse>({ ...defaultConfig })
  const slug = ref('')
  const body = ref('')
  const revision = ref(0)
  const exists = ref(false)
  const lockMode = ref<LockMode>('none')
  const locked = ref(false)
  const canEdit = ref(false)
  const isOwner = ref(false)
  const unlocked = ref(false)
  const loaded = ref(false)
  const notFound = ref(false)
  const deleted = ref(false)
  const fatal = ref('')
  const failure = ref('')
  const conflict = ref<ConflictInfo | null>(null)
  const tooLarge = ref(false)
  const ticket = ref('')
  const ticketExpired = ref(false)
  const pendingProtection = ref<PendingProtection | null>(null)
  const recoveryCode = ref('')
  const online = ref(typeof navigator === 'undefined' ? true : navigator.onLine)
  const updatedAt = ref(0)
  const expiresAt = ref(0)

  // --- non-reactive bookkeeping --------------------------------------------
  const localVersion = ref(0)
  const savedVersion = ref(0)
  const saving = ref(false)
  let inflight: Promise<boolean> | null = null
  let saveQueued = false
  let composing = false
  let debounceTimer: number | null = null
  let maxWaitTimer: number | null = null
  let listenersBound = false

  const dirty = computed(() => localVersion.value !== savedVersion.value)
  const charCount = computed(() => countChars(body.value))

  const status = computed<DisplayStatus>(() => {
    if (conflict.value) return 'conflict'
    if (tooLarge.value) return 'too_large'
    if (saving.value) return 'saving'
    if (dirty.value) {
      if (!online.value) return 'offline'
      if (failure.value) return 'error'
      return 'dirty'
    }
    if (failure.value) return 'error'
    if (exists.value || savedVersion.value > 0) return 'saved'
    return 'blank'
  })

  const statusLabel = computed(() => {
    switch (status.value) {
      case 'saving':
        return '保存中'
      case 'saved':
        return '已保存'
      case 'offline':
        return '离线·未同步'
      case 'error':
        return '保存失败·重试'
      case 'conflict':
        return '版本冲突'
      case 'too_large':
        return '超出大小上限'
      default:
        return '未保存'
    }
  })

  const shareUrl = computed(() => `${window.location.origin}/${slug.value}`)
  const canShare = computed(() => exists.value && !dirty.value && !saving.value && status.value === 'saved')

  // --- timers ---------------------------------------------------------------
  function clearTimers(): void {
    if (debounceTimer !== null) {
      window.clearTimeout(debounceTimer)
      debounceTimer = null
    }
    if (maxWaitTimer !== null) {
      window.clearTimeout(maxWaitTimer)
      maxWaitTimer = null
    }
  }

  function scheduleSave(): void {
    if (!canEdit.value || locked.value || conflict.value || tooLarge.value) return
    if (debounceTimer !== null) window.clearTimeout(debounceTimer)
    debounceTimer = window.setTimeout(() => {
      debounceTimer = null
      void saveNow()
    }, DEBOUNCE_MS)
    if (maxWaitTimer === null) {
      // Continuous typing still persists roughly every five seconds.
      maxWaitTimer = window.setTimeout(() => {
        maxWaitTimer = null
        void saveNow()
      }, MAX_WAIT_MS)
    }
  }

  // --- input ----------------------------------------------------------------
  function onInput(value: string): void {
    if (!canEdit.value || locked.value) return
    body.value = value
    localVersion.value++
    failure.value = ''
    if (value.length > config.value.maxBytes / 3) {
      tooLarge.value = utf8Bytes(value) > config.value.maxBytes
    } else {
      tooLarge.value = false
    }
    if (tooLarge.value) {
      clearTimers()
      return
    }
    if (composing) return
    scheduleSave()
  }

  function setComposing(value: boolean): void {
    composing = value
    if (!value && dirty.value && !tooLarge.value) scheduleSave()
  }

  // --- save engine ----------------------------------------------------------
  function handleSaveError(err: unknown): void {
    if (!(err instanceof ApiError)) {
      failure.value = '保存失败，请重试'
      return
    }
    switch (err.code) {
      case 'network':
        failure.value = '网络连接不可用'
        break
      case 'conflict':
        conflict.value = {
          revision: Number(err.data.revision ?? 0),
          body: String(err.data.body ?? ''),
          updatedAt: Number(err.data.updatedAt ?? 0),
        }
        failure.value = ''
        break
      case 'locked':
        failure.value = '便签已重新加锁，请解锁后继续编辑'
        canEdit.value = false
        void refreshState()
        break
      case 'not_found':
        notFound.value = true
        break
      case 'too_large':
        tooLarge.value = true
        failure.value = ''
        break
      case 'invalid_ticket':
      case 'slug_taken':
        ticketExpired.value = true
        failure.value = err.message
        break
      case 'create_disabled':
        fatal.value = err.message
        break
      default:
        failure.value = err.message
    }
  }

  async function doSave(): Promise<boolean> {
    saving.value = true
    const text = body.value
    const seq = localVersion.value
    const rev = revision.value
    try {
      if (!exists.value) {
        const pp = pendingProtection.value
        const res = await api.createNote({
          slug: slug.value,
          ticket: ticket.value,
          body: text,
          lockMode: pp?.lockMode ?? 'none',
          password: pp?.password ?? '',
        })
        exists.value = true
        revision.value = res.revision ?? 1
        updatedAt.value = res.updatedAt ?? 0
        lockMode.value = res.lockMode
        canEdit.value = res.canEdit
        isOwner.value = res.isOwner
        unlocked.value = res.unlocked
        pendingProtection.value = null
        if (res.recoveryCode) recoveryCode.value = res.recoveryCode
      } else {
        const res = await api.updateNote(slug.value, text, rev)
        revision.value = res.revision
        updatedAt.value = res.updatedAt
      }
      savedVersion.value = seq
      failure.value = ''
      ticketExpired.value = false
    } catch (err) {
      handleSaveError(err)
    } finally {
      saving.value = false
    }
    return !dirty.value
  }

  async function saveNow(): Promise<boolean> {
    clearTimers()
    if (inflight) {
      saveQueued = true
      return inflight
    }
    if (conflict.value || tooLarge.value || locked.value || !canEdit.value) return !dirty.value
    if (!dirty.value) return true
    if (!exists.value && body.value === '' && !pendingProtection.value) return false
    if (!online.value) return false
    inflight = doSave()
    const ok = await inflight
    inflight = null
    if (saveQueued) {
      saveQueued = false
      if (dirty.value && !conflict.value && !tooLarge.value && canEdit.value && !locked.value && online.value) {
        return saveNow()
      }
    }
    return ok
  }

  // Flush waits for any in-flight save, then persists the latest text.
  async function flush(): Promise<boolean> {
    clearTimers()
    if (inflight) {
      await inflight
    }
    if (dirty.value) {
      if (conflict.value || tooLarge.value) return false
      return saveNow()
    }
    return true
  }

  // --- loading / syncing ----------------------------------------------------
  function applyPayload(res: NotePayload, opts: { adoptBody?: boolean } = {}): void {
    const adoptBody = opts.adoptBody !== false
    lockMode.value = res.lockMode
    isOwner.value = res.isOwner
    unlocked.value = res.unlocked
    if (res.locked) {
      locked.value = true
      canEdit.value = false
      body.value = ''
      localVersion.value = 0
      savedVersion.value = 0
      conflict.value = null
      tooLarge.value = false
      failure.value = ''
      return
    }
    locked.value = false
    canEdit.value = res.canEdit
    if (adoptBody && res.body !== undefined && res.revision !== undefined) {
      body.value = res.body
      revision.value = res.revision
      updatedAt.value = res.updatedAt ?? 0
      expiresAt.value = res.expiresAt ?? 0
      localVersion.value++
      savedVersion.value = localVersion.value
      failure.value = ''
      tooLarge.value = false
      conflict.value = null
    }
  }

  async function load(): Promise<void> {
    try {
      const res = await api.getNote(slug.value)
      exists.value = true
      notFound.value = false
      applyPayload(res)
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        if (!ticket.value && config.value.allowCreate) {
          try {
            const fresh = await api.customTicket(slug.value)
            if (fresh.slug !== slug.value) throw new Error('address mismatch')
            ticket.value = fresh.ticket
          } catch (e) {
            if (e instanceof ApiError && e.code === 'slug_taken') {
              notFound.value = true
            } else {
              fatal.value = e instanceof ApiError ? e.message : '无法创建自定义地址，请刷新重试'
            }
            return
          }
        }
        if (ticket.value) {
          // Fresh note that has not been written yet.
          exists.value = false
          notFound.value = false
          lockMode.value = pendingProtection.value?.lockMode ?? 'none'
          canEdit.value = true
        } else {
          notFound.value = true
        }
      } else if (err instanceof ApiError && err.code === 'rate_limited') {
        fatal.value = err.message
      } else {
        fatal.value = '加载失败，请检查网络后重试'
      }
    } finally {
      loaded.value = true
    }
  }

  // Re-checks permissions and revision when the page regains focus.
  async function refreshState(): Promise<void> {
    if (!exists.value || !slug.value || saving.value || inflight) return
    try {
      const res = await api.getNote(slug.value)
      lockMode.value = res.lockMode
      isOwner.value = res.isOwner
      unlocked.value = res.unlocked
      if (res.locked) {
        locked.value = true
        canEdit.value = false
        body.value = ''
        localVersion.value = 0
        savedVersion.value = 0
        conflict.value = null
        return
      }
      if (!dirty.value) {
        canEdit.value = res.canEdit
        if (res.revision !== undefined && res.revision !== revision.value && res.body !== undefined) {
          const el = document.querySelector<HTMLTextAreaElement>('textarea.editor')
          const start = el?.selectionStart ?? null
          const end = el?.selectionEnd ?? null
          body.value = res.body
          revision.value = res.revision
          updatedAt.value = res.updatedAt ?? 0
          localVersion.value++
          savedVersion.value = localVersion.value
          if (el && start !== null && end !== null) {
            window.requestAnimationFrame(() => {
              try {
                el.setSelectionRange(Math.min(start, body.value.length), Math.min(end, body.value.length))
              } catch {
                /* ignore */
              }
            })
          }
        }
      } else {
        canEdit.value = res.canEdit
        if (res.revision !== undefined && res.revision !== revision.value) {
          conflict.value = {
            revision: res.revision,
            body: res.body ?? '',
            updatedAt: res.updatedAt ?? 0,
          }
        }
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        notFound.value = true
      }
    }
  }

  // --- conflict resolution --------------------------------------------------
  function resolveLoadCloud(): void {
    if (!conflict.value) return
    body.value = conflict.value.body
    revision.value = conflict.value.revision
    updatedAt.value = conflict.value.updatedAt
    localVersion.value++
    savedVersion.value = localVersion.value
    conflict.value = null
    failure.value = ''
    tooLarge.value = false
  }

  async function resolveOverwrite(): Promise<boolean> {
    if (!conflict.value) return false
    const cloudRev = conflict.value.revision
    saving.value = true
    try {
      const res = await api.updateNote(slug.value, body.value, cloudRev)
      revision.value = res.revision
      updatedAt.value = res.updatedAt
      localVersion.value++
      savedVersion.value = localVersion.value
      conflict.value = null
      failure.value = ''
      return true
    } catch (err) {
      if (err instanceof ApiError && err.code === 'conflict') {
        conflict.value = {
          revision: Number(err.data.revision ?? 0),
          body: String(err.data.body ?? ''),
          updatedAt: Number(err.data.updatedAt ?? 0),
        }
        return false
      }
      handleSaveError(err)
      return false
    } finally {
      saving.value = false
    }
  }

  // --- permissions ----------------------------------------------------------
  async function unlock(password: string): Promise<void> {
    const hadLocal = dirty.value && !locked.value
    const res = await api.unlockNote(slug.value, password)
    if (res.locked) throw new ApiError(500, 'unexpected', '解锁失败，请重试')
    lockMode.value = res.lockMode
    isOwner.value = res.isOwner
    unlocked.value = res.unlocked
    locked.value = false
    if (hadLocal) {
      canEdit.value = res.canEdit
      if (res.revision !== undefined && res.revision !== revision.value) {
        conflict.value = {
          revision: res.revision,
          body: res.body ?? '',
          updatedAt: res.updatedAt ?? 0,
        }
      } else {
        scheduleSave()
      }
      failure.value = ''
      return
    }
    applyPayload(res)
  }

  async function relock(): Promise<boolean> {
    const ok = await flush()
    if (!ok) return false
    await api.lockNote(slug.value)
    unlocked.value = false
    await refreshState()
    return true
  }

  async function setProtection(input: {
    lockMode: LockMode
    currentPassword: string
    newPassword: string
  }): Promise<{ deferred: boolean; recoveryCode?: string }> {
    if (!exists.value) {
      if (input.lockMode === 'none') {
        pendingProtection.value = null
        lockMode.value = 'none'
        return { deferred: true }
      }
      pendingProtection.value = { lockMode: input.lockMode, password: input.newPassword }
      lockMode.value = input.lockMode
      return { deferred: true }
    }
    const ok = await flush()
    if (!ok) throw new ApiError(0, 'unsaved', '请先等待当前修改保存完成')
    const res = await api.setProtection(slug.value, input)
    if (res.recoveryCode) recoveryCode.value = res.recoveryCode
    await refreshState()
    return { deferred: false, recoveryCode: res.recoveryCode }
  }

  async function recover(code: string): Promise<void> {
    const res = await api.recoverOwner(slug.value, code)
    recoveryCode.value = res.recoveryCode
    isOwner.value = true
    unlocked.value = false
    await refreshState()
  }

  async function remove(password: string): Promise<void> {
    await api.deleteNote(slug.value, password)
    deleted.value = true
    exists.value = false
    clearTimers()
    body.value = ''
    localVersion.value++
    savedVersion.value = localVersion.value
    conflict.value = null
    locked.value = false
    canEdit.value = false
    isOwner.value = false
  }

  async function startNew(): Promise<boolean> {
    const ok = await flush()
    if (!ok) return false
    window.location.href = '/'
    return true
  }

  // --- boot -----------------------------------------------------------------
  function parseTicketFromHash(): void {
    const hash = window.location.hash
    if (hash.startsWith('#new=')) {
      ticket.value = decodeURIComponent(hash.slice(5))
      try {
        sessionStorage.setItem(`yn_ticket:${slug.value}`, ticket.value)
      } catch {
        /* ignore */
      }
      window.history.replaceState(null, '', `/${slug.value}`)
    } else {
      try {
        ticket.value = sessionStorage.getItem(`yn_ticket:${slug.value}`) || ''
      } catch {
        ticket.value = ''
      }
    }
  }

  async function boot(): Promise<void> {
    try {
      config.value = await api.config()
    } catch {
      fatal.value = '无法连接到服务，请稍后重试'
      loaded.value = true
      return
    }
    const path = window.location.pathname
    if (path === '/' || path === '') {
      if (!config.value.allowCreate) {
        fatal.value = '本站暂未开放新建便签'
        loaded.value = true
        return
      }
      try {
        const res = await api.newTicket()
        slug.value = res.slug
        ticket.value = res.ticket
        window.history.replaceState(null, '', `/${res.slug}`)
        exists.value = false
        canEdit.value = true
        loaded.value = true
      } catch (err) {
        fatal.value = err instanceof ApiError ? err.message : '暂时无法新建便签，请稍后再试'
        loaded.value = true
      }
      return
    }
    const match = path.match(/^\/([a-z0-9]{2,32})\/?$/)
    if (!match) {
      notFound.value = true
      loaded.value = true
      return
    }
    slug.value = match[1]
    parseTicketFromHash()
    await load()
  }

  function bindListeners(): void {
    if (listenersBound) return
    listenersBound = true
    window.addEventListener('online', () => {
      online.value = true
      if (dirty.value && !conflict.value && !tooLarge.value) void saveNow()
    })
    window.addEventListener('offline', () => {
      online.value = false
    })
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'hidden') {
        if (dirty.value) void flush()
      } else {
        void refreshState()
      }
    })
    window.addEventListener('focus', () => {
      if (loaded.value && exists.value) void refreshState()
    })
    window.addEventListener('beforeunload', (e) => {
      if (dirty.value || saving.value || conflict.value) {
        e.preventDefault()
        e.returnValue = ''
      }
    })
  }

  return {
    // state
    config,
    slug,
    body,
    revision,
    exists,
    lockMode,
    locked,
    canEdit,
    isOwner,
    unlocked,
    loaded,
    notFound,
    deleted,
    fatal,
    failure,
    conflict,
    tooLarge,
    ticket,
    ticketExpired,
    pendingProtection,
    recoveryCode,
    online,
    updatedAt,
    expiresAt,
    // derived
    dirty,
    charCount,
    status,
    statusLabel,
    shareUrl,
    canShare,
    // actions
    boot,
    bindListeners,
    onInput,
    setComposing,
    saveNow,
    flush,
    refreshState,
    resolveLoadCloud,
    resolveOverwrite,
    unlock,
    relock,
    setProtection,
    recover,
    remove,
    startNew,
  }
}

export type NoteSession = ReturnType<typeof useNote>
