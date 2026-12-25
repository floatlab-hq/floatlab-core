import { snapshotApi, activityApi, storageApi, storageNodes } from './stack-fixtures'
import type { Meta, StoryObj } from '@storybook/vue3-vite'
import WorkloadDetail from './WorkloadDetail.vue'
import { interactiveFixtureApi, node, stack } from '../../dashboard/live-fixtures'
const meta: Meta<typeof WorkloadDetail> = {
  title: '2. Pattern/Workload Detail', component: WorkloadDetail,
  args: { stack, nodes: [node], api: interactiveFixtureApi([stack]) },
  parameters: { docs: { description: { component: 'App detail tabs contain live logs, metrics, Compose, inspection, validated Compose editing and image upgrade forms. Container logs and inspection open in these tabs. Cached peer views omit mutation tabs.' } } },
  argTypes: { onRemove: { action: 'remove' }, onAction: { action: 'action' }, onCommand: { action: 'command' }, onClose: { action: 'close' } },
}
export default meta
export const Running: StoryObj<typeof meta> = {}
const caller = { ...stack, name: 'reports', id: '8e3e1425-c55e-46fc-b120-a9c23797d099' }
export const PrivateAccess: StoryObj<typeof meta> = { args: { initialTab: 'edit', api: interactiveFixtureApi([{ ...stack, compose_file: 'name: plex\nservices: {web: {image: nginx, expose: [80]}}\nx-fl-stack:\n  nodes: {lab-alpha: {type: primary}}\n  network:\n    allow_from: [' + caller.id + ']\n' }, caller]) } }
export const PrivateEndpoint: StoryObj<typeof meta> = { args: { api: { ...interactiveFixtureApi([stack]), getStackStatus: async () => ({
  stack_id: stack.id, state: stack.state, stack_ip: '', private_network_status: 'ready', private_prefix: 'fd12:3456:789a:7c02:1::/80', private_ipv6: 'fd12:3456:789a:7c02:1::1',
  private_ports: [{ service: 'web', protocol: 'tcp', target: 80, port: 8080 }],
}) } } }
export const Stopped: StoryObj<typeof meta> = { args: { stack: { ...stack, state: 'Idle' }, api: interactiveFixtureApi([{ ...stack, state: 'Idle' }]) } }
export const Provisioning: StoryObj<typeof meta> = { args: { stack: { ...stack, state: 'Provisioning' } } }
export const Failed: StoryObj<typeof meta> = { args: { stack: { ...stack, state: 'Failed' } } }
const failedDatabase = { ...stack, name: 'mysql', state: 'Failed' as const, compose_file: "name: mysql\nservices: {db: {image: mysql, ports: ['3306:3306']}}\nx-fl-stack: {nodes: {lab-alpha: {type: primary}}}\n" }
export const RepairDatabase: StoryObj<typeof meta> = {
  args: { initialTab: 'edit', stack: failedDatabase, api: { ...interactiveFixtureApi([failedDatabase]), listNetworkPools: async () => [
    { id: 'db', name: 'database', cidr: '192.0.2.0/24', start_ip: '192.0.2.2', end_ip: '192.0.2.5', node_ids: [node.id], membership_resolved: true },
  ] } },
}
export const CachedPeer: StoryObj<typeof meta> = { args: { stack: { ...stack, replica: true } } }
export const Unavailable: StoryObj<typeof meta> = { args: { api: { ...interactiveFixtureApi(), listContainers: async () => { throw new Error('Containers unavailable') } } } }

export const Logs: StoryObj<typeof meta> = { args: { initialTab: 'logs' } }
export const Metrics: StoryObj<typeof meta> = { args: { initialTab: 'metrics', api: { ...interactiveFixtureApi([stack]), getStackStats: async () => [{ label: 'CPU usage', unit: '%', points: [{ timestamp: 1793750400, value: 12.4 }] }, { label: 'Memory', unit: 'bytes', points: [{ timestamp: 1793750400, value: 134217728 }] }] } } }
export const LegacyPlacement: StoryObj<typeof meta> = {
  args: {
    initialTab: 'compose',
    api: {
      ...interactiveFixtureApi([{ ...stack, compose_file: 'x-fl-stack: {schema_version: 1, primary_node: node-1}\nservices: {web: {image: nginx}}' }]),
      request: async (_, init) => init?.method === 'POST' ? { backup_path: '.floatlab/compose-before-placement.yml' }
        : { stack_id: stack.id, node_id: node.id, required: true, revision: 'preview', changes: [{ field: 'x-fl-stack.primary_node', node_id: node.id, node_name: node.name, role: 'primary' }] },
    },
  },
}
export const Compose: StoryObj<typeof meta> = { args: { initialTab: 'compose' } }
export const Inspect: StoryObj<typeof meta> = { args: { initialTab: 'inspect' } }
export const EditCompose: StoryObj<typeof meta> = { args: { initialTab: 'edit', api: interactiveFixtureApi([{ ...stack, compose_file: 'name: plex\nservices:\n  web:\n    image: nginx:alpine\n    ports: ["8080:80"]\nx-fl-stack:\n  nodes:\n    lab-alpha: {type: primary}\n' }]) } }
export const UpgradeImages: StoryObj<typeof meta> = { args: { initialTab: 'upgrade', api: interactiveFixtureApi([{ ...stack, compose_file: 'services:\n  web:\n    image: nginx:1.29.0\n  database:\n    image: postgres:18.1\n    x-fl-auto-upgrade: disabled\n' }]) } }

export const Activity: StoryObj<typeof meta> = { args: { initialTab: 'activity', api: { ...interactiveFixtureApi([stack]), ...activityApi } } }
export const Snapshots: StoryObj<typeof meta> = { args: { initialTab: 'snapshots', api: { ...interactiveFixtureApi([stack]), ...snapshotApi } } }
export const Storage: StoryObj<typeof meta> = { args: { initialTab: 'storage', nodes: storageNodes, api: { ...interactiveFixtureApi([stack]), ...storageApi } } }
export const Terminate: StoryObj<typeof meta> = { args: { initialTab: 'delete' } }
export const Purge: StoryObj<typeof meta> = { args: { initialTab: 'purge', stack: { ...stack, state: 'Terminated' } } }
export const Published: StoryObj<typeof meta> = {
  args: { stack: { ...stack, compose_file: 'services: { web: { ports: ["8080:80"] } }' } },
}
