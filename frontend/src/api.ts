// Mirrors the Go model in backend/internal/service/service.go.
export type Source = 'podman' | 'quadlet' | 'incus' | 'nixos' | 'systemd'
export type Status = 'running' | 'stopped' | 'failed' | 'unknown'
export type Action = 'start' | 'stop' | 'restart'

export interface Metrics {
  cpuPercent?: number
  memoryBytes?: number
}

export interface Service {
  id: string
  source: Source
  name: string
  status: Status
  metrics?: Metrics
  unit?: string
  url?: string
  address?: string
  // Published TCP host ports, linked on the dashboard's own host when there is no url.
  ports?: number[]
  startedAt?: string // RFC 3339; only while running
  restarts?: number
  updateAvailable?: boolean
  // An upgrade to the newer image is queued or running.
  upgrading?: boolean
  // Why the last upgrade failed (podman rolled back to the old image).
  upgradeError?: string
}

export interface ProviderError {
  source: Source
  error: string
}

// The image update check; absent when no source can check for updates.
export interface UpdateStatus {
  checking: boolean
  checkedAt?: string // RFC 3339, last finished check
  error?: string
}

export interface ServiceList {
  services: Service[]
  errors: ProviderError[]
  updates?: UpdateStatus
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init)
  if (!res.ok) {
    const body = await res.json().catch(() => null)
    throw new Error(body?.error ?? `${res.status} ${res.statusText}`)
  }
  // 204, and 202 for queued work, may have no body.
  const text = await res.text()
  return (text ? JSON.parse(text) : undefined) as T
}

const servicePath = (s: Service) =>
  `/api/services/${encodeURIComponent(s.source)}/${encodeURIComponent(s.id)}`

export const listServices = () => request<ServiceList>('/api/services')

export const runAction = (s: Service, action: Action) =>
  request<void>(`${servicePath(s)}/${action}`, { method: 'POST' })

// Queues an upgrade; follow it with Service.upgrading / upgradeError.
export const upgradeService = (s: Service) => request<void>(`${servicePath(s)}/upgrade`, { method: 'POST' })

// Starts a check in the background; a no-op if one ran moments ago.
export const checkUpdates = () => request<UpdateStatus>('/api/updates/check', { method: 'POST' })

// Something whose logs can be shown: a service or a host-level unit.
// `path` is the logs endpoint; `${path}/follow` streams it (SSE).
export interface LogTarget {
  title: string
  subtitle: string
  path: string
  // incus console logs can't be followed.
  canFollow: boolean
}

export const serviceLogs = (s: Service): LogTarget => ({
  title: s.name,
  subtitle: `${s.source} logs`,
  path: `${servicePath(s)}/logs`,
  canFollow: s.source !== 'incus',
})

export const unitLogs = (unit: string): LogTarget => ({
  title: unit,
  subtitle: 'journal',
  path: `/api/units/${encodeURIComponent(unit)}/logs`,
  canFollow: true,
})

export const fetchLogs = (t: LogTarget, lines = 200) =>
  request<{ lines: string[] }>(`${t.path}?lines=${lines}`).then((r) => r.lines)

export const followUrl = (t: LogTarget, lines = 200) => `${t.path}/follow?lines=${lines}`

// Mirrors backend/internal/host.
export interface HistoryPoint {
  t: number // unix seconds
  cpu: number | null
  mem: number
}

export interface HostStats {
  hostname: string
  uptimeSeconds: number
  reboot?: {
    required: boolean
    changed: string[]
    bootedKernel: string
    currentKernel: string
  }
  history?: { intervalSeconds: number; windowSeconds: number; points: HistoryPoint[] }
  cpu: { percent: number | null; cores: number; load: number[] | null }
  memory: { totalBytes: number; usedBytes: number; swapTotalBytes: number; swapUsedBytes: number }
  filesystems: {
    mountpoint: string
    source: string
    fsType: string
    totalBytes: number
    usedBytes: number
    availBytes: number
    error?: string
  }[]
}

export const fetchHost = () => request<HostStats>('/api/host')

// Mirrors backend/internal/units.
export interface FailedUnit {
  unit: string
  description: string
}

export interface Timer {
  name: string
  unit: string
  description?: string
  service?: string
  found: boolean
  active: boolean
  lastRun?: string
  nextRun?: string
  running: boolean
  result?: string
  exitStatus?: number
}

export interface UnitsOverview {
  failed: FailedUnit[]
  timers: Timer[]
}

export const fetchUnits = () => request<UnitsOverview>('/api/units')

// Mirrors backend/internal/wol. Hosts are woken by name only.
export interface WolHost {
  name: string
  mac: string
  target: string
}

export const fetchWolHosts = () => request<{ hosts: WolHost[] }>('/api/wol')

export const wakeHost = (name: string) =>
  request<void>(`/api/wol/${encodeURIComponent(name)}`, { method: 'POST' })

// Only failed units can be restarted.
export const restartUnit = (unit: string) =>
  request<void>(`/api/units/${encodeURIComponent(unit)}/restart`, { method: 'POST' })

// Mirrors backend/internal/commands. Commands are run by id only.
export interface HostCommand {
  id: string
  label: string
  description: string
  confirm: boolean
}

export const fetchCommands = () => request<{ commands: HostCommand[] }>('/api/commands')

export const runCommand = (id: string) =>
  request<void>(`/api/commands/${encodeURIComponent(id)}`, { method: 'POST' })
