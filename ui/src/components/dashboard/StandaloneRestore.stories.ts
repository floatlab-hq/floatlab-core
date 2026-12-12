import type { Meta, StoryObj } from '@storybook/vue3-vite'
import type { BackupRestoreApi } from '@floatlab/client'
import { failoverTarget, node, stack } from '../../dashboard/live-fixtures'
import StandaloneRestore from './StandaloneRestore.vue'

const api: BackupRestoreApi = {
  getBackupConfig: async () => 'name: plex\nservices:\n  app:\n    image: alpine\n    volumes: ["./data:/data", "./cache:/cache"]\n',
  listBackups: async ({ node_id, dataset }) => [
    { name: 'fl-0J8F40', node_id, dataset, used_bytes: 1024, created_at: '2026-11-01T00:00:00Z' },
  ],
  restoreBackup: async () => ({ operation_id: 'example', stack_id: 'restored' }),
}
const meta: Meta<typeof StandaloneRestore> = {
  title: '2. Pattern/Standalone Restore',
  component: StandaloneRestore,
  args: { api, nodes: [node, failoverTarget] },
}
export default meta
export const RemovedApp: StoryObj<typeof meta> = {}
export const KnownApp: StoryObj<typeof meta> = { args: { stack } }
export const SelectedBackup: StoryObj<typeof meta> = {
  args: { stack, prefill: { nodeId: failoverTarget.id, dataset: 'floatlab/plex/data', snapshot: 'fl-0J8F40' } },
}
export const IncompleteBackup: StoryObj<typeof meta> = {
  args: { ...SelectedBackup.args, api: { ...api, listBackups: async query => query.dataset.endsWith('cache') ? [] : api.listBackups(query) } },
}
