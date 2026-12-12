import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { snapshotApi } from './stack-fixtures'
import { stack } from '../../dashboard/live-fixtures'
import StackSnapshots from './StackSnapshots.vue'

const meta: Meta<typeof StackSnapshots> = {
  title: '2. Pattern/Stack Snapshots', component: StackSnapshots,
  args: { stack, api: snapshotApi },
  argTypes: { onChanged: { action: 'changed' }, onUnauthorized: { action: 'unauthorized' } },
}
export default meta
export const Running: StoryObj<typeof meta> = {}
export const MissingSize: StoryObj<typeof meta> = { args: { api: { request: async path => path.endsWith('/snapshots') ? [{ name: 'snapshot-1', dataset: stack.dataset_path, created_at: stack.created_at }] : snapshotApi.request(path) } } }
export const Stopped: StoryObj<typeof meta> = { args: { stack: { ...stack, state: 'Idle' } } }
export const CachedPeer: StoryObj<typeof meta> = { args: { stack: { ...stack, replica: true } } }
export const Empty: StoryObj<typeof meta> = { args: { api: { request: async path => path.includes('snapshots') ? [] : snapshotApi.request(path) } } }
