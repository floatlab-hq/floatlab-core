import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import { ApiError } from '@floatlab/client'
import { node, stack, fixtureData, fixtureApi } from '../../dashboard/live-fixtures'
import SystemSettings from './SystemSettings.vue'

const data: Record<string, unknown> = {
  '/health': { status: 'ok', version: '1.2.3', uptime_seconds: 3600 },
  '/health/raft': fixtureData['/api/v1/health/raft'],
  '/health/ready': { ready: true, checks: { raft: { ok: true }, hostd: { ok: true }, rqlite: { ok: true } } },
  '/settings/workload-upgrades': { window: '02:00-03:00' },
  '/storage/pools': [{ node_id: node.id, name: 'tank', state: 'ONLINE', alloc_bytes: 2 ** 30, free_bytes: 2 ** 30, size_bytes: 2 ** 31 }],
  '/storage/pools/node-1/tank': { vdevs: [{ name: 'sda', type: 'disk', state: 'ONLINE' }] },
  '/storage/faults?include_cleared=false': [], '/storage/faults?include_cleared=true': [],
  '/failover/status': [{ stack_id: stack.id, state: 'idle', triggered_by: 'manual' }],
}
const request = async (path: string) => data[path] ?? { operation_id: 'example', action: 'move', actor: 'admin', state: 'running', checkpoint: 'seeding', updated_at: node.created_at }
const meta: Meta<typeof SystemSettings> = {
  title: '2. Pattern/System Settings', component: SystemSettings,
  args: { nodes: [node], stacks: [stack], api: { request } },
}
export default meta
export const Health: StoryObj<typeof meta> = {}
export const NotReady: StoryObj<typeof meta> = {
  args: { api: { request: async path => {
    if (path === '/health/ready') throw new ApiError('Not ready', 503, undefined, { ready: false, checks: { hostd: { ok: false } } })
    return request(path)
  } } },
}
export const Upgrades: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('tab', { name: 'App upgrades' }))
  },
}
export const Storage: StoryObj<typeof meta> = {
  args: { restoreApi: fixtureApi() },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('tab', { name: 'Storage' }))
  },
}
