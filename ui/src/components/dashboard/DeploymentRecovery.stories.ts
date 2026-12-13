import type { Meta, StoryObj } from '@storybook/vue3-vite'
import type { components, HttpApi } from '@floatlab/client'
import { stack } from '../../dashboard/live-fixtures'
import DeploymentRecovery from './DeploymentRecovery.vue'

function api(blockers: string[]): HttpApi {
  const preview: components['schemas']['DeploymentRecoveryPreview'] = {
    name: stack.name, stack_id: stack.id, node_id: stack.primary_node, token: 'a'.repeat(64),
    failed_during: 'Provisioning', blockers,
    datasets: [
      { name: 'floatlab/plex', mountpoint: '/floatlab/plex', action: 'reuse' },
      { name: 'floatlab/plex/data', mountpoint: '/floatlab/plex/data', action: 'reuse' },
      { name: 'floatlab/plex/cache', mountpoint: '/floatlab/plex/cache', action: 'create' },
    ],
  }
  return { request: async (_, init) => init?.method === 'POST' ? { operation_id: 'op-1', snapshot: 'recovery-op-1', state: 'Adding' } : preview }
}

const meta: Meta<typeof DeploymentRecovery> = {
  title: '2. Pattern/Deployment Recovery', component: DeploymentRecovery,
  args: { stack: { ...stack, state: 'Failed' }, api: api([]) },
  argTypes: { onUpdated: { action: 'updated' }, onUnauthorized: { action: 'unauthorized' } },
}
export default meta
export const RetainedBinds: StoryObj<typeof meta> = {}
export const MissingNetwork: StoryObj<typeof meta> = { args: { api: api(['Choose a default network pool on the primary host.']) } }
export const Unavailable: StoryObj<typeof meta> = { args: { api: { request: async () => { throw new Error('Cannot inspect primary datasets.') } } } }
