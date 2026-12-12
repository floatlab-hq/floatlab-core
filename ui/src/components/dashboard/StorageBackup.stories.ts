import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import type { BackupRestoreApi, HttpApi } from '@floatlab/client'
import { node, stack, failoverTarget } from '../../dashboard/live-fixtures'
import StorageBackup from './StorageBackup.vue'

const api: HttpApi & BackupRestoreApi = {
  request: async () => { throw new Error('Unavailable') },
  listBackups: async ({ node_id, dataset }) => [
    { name: 'fl-0J8F40', dataset, node_id, used_bytes: 1048576, created_at: node.created_at, holds: ['retained'], hold_targets: [node.id] },
    { name: 'fl-0J8F41', dataset, node_id, used_bytes: 0, created_at: '2026-02-01T00:00:00Z', transfer_targets: [node.id] },
  ],
  getBackupConfig: async () => 'name: plex\nservices:\n  app:\n    image: alpine\n    volumes: ["./data:/data", "./cache:/cache"]\n',
  restoreBackup: async () => ({ operation_id: 'example' }),
}
const meta: Meta<typeof StorageBackup> = {
  title: '2. Pattern/Storage Backup', component: StorageBackup,
  args: { api, nodeId: failoverTarget.id, stack, nodes: [node, failoverTarget], datasets: ['floatlab/plex/data', 'floatlab/plex/cache'] },
  argTypes: { onRestored: { action: 'restored' }, onUnauthorized: { action: 'unauthorized' } },
}
export default meta
type Story = StoryObj<typeof meta>
export const Snapshots: Story = {}
export const CachedReplica: Story = { args: { stack: { ...stack, replica: true } } }
export const Empty: Story = { args: { api: { ...api, listBackups: async () => [] } } }
export const Partial: Story = {
  args: { api: { ...api, listBackups: async query => {
    if (query.dataset.endsWith('/cache')) throw new Error('Backup mount unavailable')
    return api.listBackups(query)
  } } },
}
export const RestoreAsNewApp: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Restore floatlab/plex/data@fl-0J8F41 as new app' }))
  },
}
