export type LockMode = 'none' | 'edit' | 'view'

export interface ConfigResponse {
  version: string
  allowCreate: boolean
  maxBytes: number
  minPasswordLength: number
  maxPasswordBytes: number
  sessionTtlHours: number
  ticketTtlMinutes: number
}

export interface NotePayload {
  slug: string
  lockMode: LockMode
  locked: boolean
  isOwner: boolean
  canEdit: boolean
  unlocked: boolean
  body?: string
  revision?: number
  updatedAt?: number
  expiresAt?: number
}

export interface CreateResponse extends NotePayload {
  recoveryCode?: string
}

export interface UpdateResponse {
  slug: string
  revision: number
  updatedAt: number
  saved: boolean
}

export interface ProtectionResponse {
  lockMode: LockMode
  recoveryCode?: string
}

export interface RecoverResponse {
  isOwner: boolean
  recoveryCode: string
  lockMode: LockMode
}

export class ApiError extends Error {
  status: number
  code: string
  data: Record<string, unknown>

  constructor(status: number, code: string, message: string, data: Record<string, unknown> = {}) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.data = data
  }

  get isNetwork(): boolean {
    return this.status === 0
  }
}

export function csrfToken(): string {
  const match = document.cookie.match(/(?:^|;\s*)yn_csrf=([0-9a-f]{32})/)
  return match ? match[1] : ''
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  if (method !== 'GET' && method !== 'HEAD') {
    const token = csrfToken()
    if (token) headers['X-YN-CSRF'] = token
  }
  let response: Response
  try {
    response = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      cache: 'no-store',
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'network', '网络连接不可用')
  }
  const text = await response.text()
  let data: Record<string, unknown> | null = null
  if (text) {
    try {
      data = JSON.parse(text) as Record<string, unknown>
    } catch {
      data = null
    }
  }
  if (!response.ok) {
    const code = typeof data?.error === 'string' ? data.error : `http_${response.status}`
    const message = typeof data?.message === 'string' ? data.message : '请求失败，请稍后重试'
    throw new ApiError(response.status, code, message, data ?? {})
  }
  return data as T
}

export const api = {
  config: () => request<ConfigResponse>('GET', '/api/config'),
  customTicket: (slug: string) => request<{ slug: string; ticket: string }>('POST', '/api/new?slug=' + encodeURIComponent(slug)),
  newTicket: () => request<{ slug: string; ticket: string }>('POST', '/api/new'),
  getNote: (slug: string) => request<NotePayload>('GET', `/api/notes/${encodeURIComponent(slug)}`),
  createNote: (input: { slug: string; ticket: string; body: string; lockMode: LockMode; password: string }) =>
    request<CreateResponse>('POST', '/api/notes', input),
  updateNote: (slug: string, body: string, revision: number) =>
    request<UpdateResponse>('PUT', `/api/notes/${encodeURIComponent(slug)}`, { body, revision }),
  unlockNote: (slug: string, password: string) =>
    request<NotePayload>('POST', `/api/notes/${encodeURIComponent(slug)}/unlock`, { password }),
  lockNote: (slug: string) => request<{ locked: boolean }>('POST', `/api/notes/${encodeURIComponent(slug)}/lock`, {}),
  setProtection: (
    slug: string,
    input: { lockMode: LockMode; currentPassword: string; newPassword: string },
  ) => request<ProtectionResponse>('PUT', `/api/notes/${encodeURIComponent(slug)}/protection`, input),
  recoverOwner: (slug: string, recoveryCode: string) =>
    request<RecoverResponse>('POST', `/api/notes/${encodeURIComponent(slug)}/recover`, { recoveryCode }),
  deleteNote: (slug: string, password: string) =>
    request<{ deleted: boolean }>('DELETE', `/api/notes/${encodeURIComponent(slug)}`, { password }),
}
