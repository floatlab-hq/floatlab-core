import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import LiveHostDetail from './LiveHostDetail.vue'
import { hosts, apps } from '../../dashboard/fixtures'
import { node } from '../../dashboard/live-fixtures'
const args = { node, apps: [], api: { request: async (path: string) => path.endsWith('/health') ? { status: 'reachable', latency_ms: 4 } : path.endsWith('/stacks') ? [] : node } }
const meta: Meta<typeof LiveHostDetail> = { title: '2. Pattern/Live Host Detail', component: LiveHostDetail, args, render: args => ({ components: { LiveHostDetail }, setup: () => ({ args }), template: '<LiveHostDetail v-bind="args" />' }) }
export default meta
export const Default: StoryObj<typeof meta> = {}

export const Settings: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('tab', { name: 'Settings' }))
  },
}
export const Storage: StoryObj<typeof meta> = {
  args: {
    loadPool: async () => ({ name: node.zfs_pool, state: 'ONLINE', size_bytes: 32 * 2 ** 30, alloc_bytes: 2 * 2 ** 30, free_bytes: 30 * 2 ** 30 }),
    loadDatasets: async () => ['data', 'config'].map((name, index) => ({
      name: `floatlab/plex/${name}`, pool: node.zfs_pool, node_id: node.id, created_at: node.created_at,
      used_bytes: index ? 2 ** 20 : 2 ** 30, avail_bytes: 4 * 2 ** 30, mountpoint: `/floatlab/plex/${name}`,
    })),
  },
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('tab', { name: 'Storage' }))
  },
}

const metricSeries = (values: number[]) => ({
  name: 'example', labels: {}, points: values.map((value, index) => ({ ts: 1_783_000_000_000 + index * 600_000, value })),
})

export const Metrics: StoryObj<typeof meta> = {
  args: { stats: { node_id: node.id, range: '1h', series: {
    cpu_usage_percent: metricSeries([12, 22, 18, 35, 26, 19]),
    memory_used_bytes: metricSeries([1, 1.5, 1.6, 1.7, 2.1, 2.2].map(value => value * 2 ** 30)),
    memory_total_bytes: metricSeries([4, 4, 4, 4, 4, 4].map(value => value * 2 ** 30)),
  } } },
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('tab', { name: 'Metrics' }))
  },
}

export const Diagnostics: StoryObj<typeof meta> = {
  args: { api: { request: async path => path.endsWith('/diagnostics') ? {
    services: [{ name: 'floatlab-hostd.service', state: 'active' }, { name: 'floatlab-control', state: 'running' }],
    network: { config: { ipv4: { mode: 'dhcp' }, dns_servers: [] }, live: { addresses: ['192.0.2.1/24'], gateways: ['192.0.2.254'], dns_servers: ['192.0.2.2'] } },
    control_logs: [{ time: '2026-01-01T00:00:00Z', service: 'floatlab-control', event: 'HTTP 503' }], journal: [],
  } : args.api.request(path) } },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(canvas.getByRole('tab', { name: 'Diagnostics' }))
    await userEvent.click(canvas.getByRole('button', { name: 'Check services' }))
    await userEvent.click(await canvas.findByText('Docker control logs'))
  },
}
export const WithReadings: StoryObj<typeof meta> = { args: { host: { ...hosts[0]!, cpu: '18.1%' }, apps } }
