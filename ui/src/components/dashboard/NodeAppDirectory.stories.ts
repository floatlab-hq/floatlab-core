import type { Meta, StoryObj } from '@storybook/vue3-vite'
import NodeAppDirectory from './NodeAppDirectory.vue'
import { designApps, designHosts } from '../../dashboard/node-dashboard-fixtures'
const meta: Meta<typeof NodeAppDirectory> = { title: '2. Pattern/Node App Directory', component: NodeAppDirectory, args: { hosts: designHosts, apps: designApps }, parameters: { layout: 'fullscreen' } }
export default meta
export const Default: StoryObj<typeof meta> = {}
export const Empty: StoryObj<typeof meta> = { args: { hosts: [], apps: [] } }
export const Loading: StoryObj<typeof meta> = { args: { hosts: [], apps: [], loading: true } }
export const Unavailable: StoryObj<typeof meta> = { args: { hosts: designHosts.map(host => ({ ...host, health: 'stopped', cpu: '—', memory: undefined, disk: undefined, networkRate: undefined, cpuHistory: undefined })), apps: designApps.map(app => ({ ...app, metrics: undefined })) } }
export const Unassigned: StoryObj<typeof meta> = { args: { hosts: [], apps: designApps.slice(0, 1) } }

export const Selection: StoryObj<typeof meta> = { parameters: { docs: { description: { story: 'Hover a row to select its checkbox for bulk start, stop, or restart. Drag numeric cells for count, sum, average, minimum and maximum; each metric is aggregated separately. Drag a running app handle onto a different ready host to review migration.' } } } }
