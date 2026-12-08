export const apiDocsUrl = 'https://github.com/cwebb612/we-up/blob/main/API.md'

export type Status = 'up' | 'down' | 'pending'
export type MonitorStatus = Status | 'paused'
export type MonitorType = 'http' | 'tcp' | 'ping'

export interface Monitor {
  id: number
  name: string
  type: MonitorType
  target: string
  interval_s: number
  timeout_s: number
  retries: number
  keyword: string
  ignore_tls: boolean
  active: boolean
  cert_expires_at: string | null
  created_at: string
  updated_at: string
  status: MonitorStatus
  last_check_at: string | null
  latency_ms: number | null
  message: string
  uptime_24h: number | null
}

export type MonitorInput = Pick<
  Monitor,
  'name' | 'type' | 'target' | 'interval_s' | 'timeout_s' | 'retries' | 'keyword' | 'ignore_tls' | 'active'
>

export interface Heartbeat {
  time: string
  status: Status
  latency_ms: number | null
  message: string
}

export type Window = '24h' | '7d' | '30d' | '90d'

export interface Stats {
  monitor_id: number
  status: MonitorStatus
  uptime: Record<Window, number | null>
  latency_ms: Record<Window, number | null>
  cert_expires_at: string | null
}

export interface LatencyPoint {
  time: string
  latency_ms: number
}

export interface Outage {
  start: string
  end: string | null
  duration_s: number
  message: string
}

export interface Webhook {
  id: number
  name: string
  url: string
  has_secret: boolean
  active: boolean
  created_at: string
}

export interface WebhookInput {
  name?: string
  url?: string
  secret?: string
  active?: boolean
}

export interface APIKey {
  id: number
  name: string
  prefix: string
  read_only: boolean
  created_at: string
  last_used_at: string | null
  key?: string
}

export interface AuthStatus {
  setup_required: boolean
  logged_in: boolean
  username?: string
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
  }
}

let onUnauthorized = () => {}
export function setUnauthorizedHandler(handler: () => void) {
  onUnauthorized = handler
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch('/api/v1' + path, {
      method,
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'The server is not reachable.')
  }

  if (res.status === 204) {
    return undefined as T
  }
  const json = await res.json().catch(() => ({}))
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/auth/')) {
      onUnauthorized()
    }
    throw new ApiError(res.status, json.error ?? `${res.status} ${res.statusText}`)
  }
  return json.data as T
}

const get = <T>(path: string) => request<T>('GET', path)

export const api = {
  authStatus: () => get<AuthStatus>('/auth/status'),
  setup: (username: string, password: string) => request<void>('POST', '/auth/setup', { username, password }),
  login: (username: string, password: string) => request<void>('POST', '/auth/login', { username, password }),
  logout: () => request<void>('POST', '/auth/logout'),

  monitors: () => get<Monitor[]>('/monitors'),
  monitor: (id: number) => get<Monitor>(`/monitors/${id}`),
  createMonitor: (m: MonitorInput) => request<Monitor>('POST', '/monitors', m),
  updateMonitor: (id: number, m: Partial<MonitorInput>) => request<Monitor>('PATCH', `/monitors/${id}`, m),
  deleteMonitor: (id: number) => request<void>('DELETE', `/monitors/${id}`),

  recentHeartbeats: (since?: string) =>
    get<Record<string, Heartbeat[]>>('/heartbeats/recent' + (since ? `?since=${encodeURIComponent(since)}` : '')),
  stats: (id: number) => get<Stats>(`/monitors/${id}/stats`),
  latency: (id: number, window: Window) => get<LatencyPoint[]>(`/monitors/${id}/latency?window=${window}`),
  outages: (id: number, limit: number) => get<Outage[]>(`/monitors/${id}/outages?limit=${limit}`),

  webhooks: () => get<Webhook[]>('/webhooks'),
  createWebhook: (w: WebhookInput) => request<Webhook>('POST', '/webhooks', w),
  updateWebhook: (id: number, w: WebhookInput) => request<Webhook>('PATCH', `/webhooks/${id}`, w),
  deleteWebhook: (id: number) => request<void>('DELETE', `/webhooks/${id}`),
  testWebhook: (id: number) => request<void>('POST', `/webhooks/${id}/test`),

  apiKeys: () => get<APIKey[]>('/api-keys'),
  createAPIKey: (name: string, readOnly: boolean) =>
    request<APIKey>('POST', '/api-keys', { name, read_only: readOnly }),
  deleteAPIKey: (id: number) => request<void>('DELETE', `/api-keys/${id}`),
}

export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}
