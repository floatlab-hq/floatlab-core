export type Health = 'ready' | 'stopped' | 'standby' | 'degraded' | 'unknown'
export type AppState = 'Running' | 'Stopped' | 'Paused' | import('@floatlab/client').Stack['state']
export interface HostItem {
  id: string
  name: string
  health: Health
  replicaStorageBytes?: number
  replicaPercent?: number
  role?: string
  network?: string
  address?: string
  apps: number
  standby?: number
  backupAttention?: boolean
  cpu: string
  memory?: number
  disk?: number
  networkRate?: number
  networkUtilization?: number
  cpuHistory?: number[]
}
export interface TransferStatus {
  label: string
  host?: string
  hostHealth?: string
  busy?: boolean
  tone?: 'default' | 'warning' | 'error'
  completedAt?: string
  progress?: number
  detail?: string
  count?: number
}
export interface DirectoryApp {
  id: string
  name: string
  logo: string
  state: AppState
  address: string
  dataset?: string
  storageUsedBytes?: number
  host: string
  replicaHosts?: string[]
  standby: string
  backup: string
  group: string
  metrics?: { cpu?: number; memory?: number; disk?: number; network?: number }
  actionPending?: boolean
  moveAvailable?: boolean
  runtimeMotion?: 'restart'
  hostId?: string
  hostHealth?: string
  ports?: string[]
  replication?: TransferStatus
  backups?: TransferStatus
  protectionAvailable?: boolean
  replica?: boolean
  archiveAvailable?: boolean
  hostSwitch?: 'triggerFailover' | 'restoreStack'
  tls?: boolean
}
export interface LabEvent {
  id: string
  tone: 'error' | 'info' | 'warning'
  time: string
  host: string
  source: string
  message: string
}

export type PoolSummary = Pick<import('@floatlab/client').components['schemas']['ZfsPool'],
  'name' | 'state' | 'size_bytes' | 'alloc_bytes' | 'free_bytes'>

export type StorageDataset = import('@floatlab/client').components['schemas']['ZfsDataset']
