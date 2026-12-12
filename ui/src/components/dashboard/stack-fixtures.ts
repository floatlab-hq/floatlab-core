import type { BackupRestoreApi, components, HttpApi } from '@floatlab/client'
import { failoverTarget, node, stack } from '../../dashboard/live-fixtures'

export const activityApi: HttpApi = { request: async path => {
  if (path.endsWith('/status')) return { stack_ip: '192.0.2.10', containers: [{}], active_operation: { operation_id: 'operation-1', state: 'running', actor: 'admin', action: 'snapshot' } }
  if (path.endsWith('/state')) return { state: 'RunningPrimary', NodeID: node.id, PreviousState: 'Starting' }
  if (path.endsWith('/events')) return { items: [{ id: 'event-1', type: 'Startup', actor: 'admin', outcome: 'succeeded', occurred_at: node.created_at, details: { service: 'web' } }] }
  if (path.endsWith('/alerts')) return { rows: [['rule', 'CPU', 'cpu', '', '>', 80, '5m', 'warning', 'High CPU usage', 1, 'resolved', 10, node.created_at]] }
  if (path.endsWith('/log')) return [{ step: 1, name: 'Check standby', state: 'running', started_at: node.created_at }]
} }


export const snapshotApi: HttpApi = { request: async (path, init) => {
  if (init?.method) return { operation_id: 'snapshot-1' }
  if (path.startsWith('/operations/')) return { state: 'succeeded' }
  if (path.endsWith(stack.id)) return { name: stack.dataset_path, used_bytes: 2048, avail_bytes: 4096 }
  return [
    { name: 'snapshot-1', dataset: stack.dataset_path, used: 1024, created_at: node.created_at },
    { name: 'snapshot-2', dataset: stack.dataset_path, used: 2048, created_at: node.created_at, hold_targets: ['lab-beta'] },
  ]
} }

export const storageNodes = [node, failoverTarget, { ...node, id: 'node-3', name: 'lab-gamma' }]
const gib = 2 ** 30
export const storageLocations: components['schemas']['StackStorageLocation'][] = storageNodes.map((host, index) => ({
  role: index ? 'backup' : 'primary', node_id: host.id, source_node_id: node.id, datasets: ['floatlab/plex/data'],
  current_bytes: 42 * gib, snapshot_bytes: [8, 12, 6][index]! * gib,
}))
export const storageApi: HttpApi & BackupRestoreApi = {
  request: async (path, init) => path.endsWith('/usage') ? storageLocations : snapshotApi.request(path, init),
  listBackups: async ({ node_id, dataset }) => [
    { name: 'fl-0J8F40', dataset, node_id, used_bytes: 2 * gib, created_at: node.created_at, purpose: 'replication' },
    { name: 'fl-0J8F41', dataset, node_id, used_bytes: gib, created_at: '2026-02-01T00:00:00Z' },
  ],
  getBackupConfig: async () => 'name: plex\nservices:\n  app:\n    image: alpine\n    volumes: ["./data:/data"]\n',
  restoreBackup: async () => ({ operation_id: 'restore-1' }),
}
