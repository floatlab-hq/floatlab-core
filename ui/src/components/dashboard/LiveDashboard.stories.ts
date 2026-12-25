import type { Meta, StoryObj } from '@storybook/vue3-vite'
import LiveDashboard from './LiveDashboard.vue'
import { fixtureApi, interactiveFixtureApi, stack, node, failoverTarget, failoverPoint } from '../../dashboard/live-fixtures'
import { expect, userEvent, waitFor, within } from 'storybook/test'
import type { Operation } from '@floatlab/client'
const args = { api: interactiveFixtureApi() }
const meta: Meta<typeof LiveDashboard> = { title: '2. Pattern/Live Dashboard', component: LiveDashboard, args, parameters: { layout: 'fullscreen', docs: { description: { component: 'Routine lifecycle, sync, snapshot, and backup actions execute directly from their controls. Requests disable duplicate actions while pending, errors appear inline, and the command palette draft is preserved.' } } }, render: args => ({ components: { LiveDashboard }, setup: () => ({ args }), template: '<LiveDashboard v-bind="args" />' }) }
export default meta
export const Default: StoryObj<typeof meta> = {}
export const InitialSetup: StoryObj<typeof meta> = {
  args: { api: {
    ...interactiveFixtureApi([]),
    listAlerts: async () => [
      { id: 'dns', rule_id: 'setup.dns', kind: 'setup', severity: 'info', state: 'active', message: 'Connect DNS for management HTTPS.', created_at: node.created_at },
      { id: 'host', rule_id: 'setup.second_host', kind: 'setup', severity: 'info', state: 'active', message: 'Add a second host for backups.', created_at: node.created_at },
      { id: 'quorum', rule_id: 'setup.third_host', kind: 'setup', severity: 'info', state: 'active', message: 'Add a third host for failover quorum.', created_at: node.created_at },
    ],
    getLabDNS: async () => ({ state: 'unconfigured', message: 'Connect DNS for management HTTPS.' }),
    configureLabDNS: async () => ({ state: 'checking', message: 'Waiting for the first DNS check.' }),
  } },
}
export const Activity: StoryObj<typeof meta> = {
  args: { api: { ...interactiveFixtureApi(), listNotifications: async () => [], listAuditLog: async () => [
    { id: 'audit-1', actor: 'admin', action: 'StartStack', resource_type: 'stack', resource_id: stack.id, ts: '2026-11-02T05:00:00Z', outcome: 'failed' },
    { id: 'audit-2', actor: 'admin', action: 'CreateStack', resource_type: 'stack', resource_id: stack.id, ts: '2026-11-02T04:59:00Z', outcome: 'succeeded' },
  ] } },
}
export const PaletteInContext: StoryObj<typeof meta> = {
  args: { api: interactiveFixtureApi() },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Open command palette' }))
  },
}
export const Empty: StoryObj<typeof meta> = { args: { api: interactiveFixtureApi([]) } }
export const Running: StoryObj<typeof meta> = { args: { api: interactiveFixtureApi([stack]) } }
export const Installing: StoryObj<typeof meta> = { args: { api: interactiveFixtureApi([
  { ...stack, id: 'adding', name: 'files', state: 'Adding' },
  { ...stack, id: 'provisioning', name: 'photos', state: 'Provisioning' },
  { ...stack, id: 'starting', name: 'media', state: 'Starting' },
]) } }
export const NodeDetailOpen: StoryObj<typeof meta> = {
  args: { api: interactiveFixtureApi([stack]) },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(await canvas.findByRole('button', { name: 'Inspect lab-alpha' }))
    await canvas.findByRole('tab', { name: 'Overview' })
    const main = canvasElement.querySelector<HTMLElement>('.split-main')!
    if (main.getClientRects().length) {
      await waitFor(() => expect(main.scrollWidth).toBeLessThanOrEqual(main.clientWidth))
    }
  },
}
export const AddHost: StoryObj<typeof meta> = {
  args: { api: { ...interactiveFixtureApi(), createLabInvitation: async () => ({ lab_id: 'lab', bootstrap_url: 'https://lab.example', expires_at: '2026-12-15T10:00:00Z', token: 'demo', fingerprint: 'demo' }) } },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Add host' }))
  },
}
export const AddApp: StoryObj<typeof meta> = {
  args: { api: interactiveFixtureApi([]) },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Add app' }))
  },
}
export const CreateApp: StoryObj<typeof meta> = {
  args: AddApp.args,
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(await canvas.findByRole('button', { name: 'Add app' }))
    await userEvent.click(await canvas.findByRole('button', { name: 'Create app' }))
  },
}
export const InstallApp: StoryObj<typeof meta> = {
  args: { api: { ...interactiveFixtureApi([]), request: async path => path === '/app-catalog' ? [{ id: 'pingvin-share' }] : path.endsWith('/network') ? { requires_network: true, pools: [{ name: 'LAN', start_ip: '192.0.2.20', end_ip: '192.0.2.30' }] } : { operation_id: 'install', stack_id: 'share' } } },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(await canvas.findByRole('button', { name: 'Add app' }))
    await userEvent.click(await canvas.findByRole('button', { name: 'Install app' }))
  },
}
export const RestoreApp: StoryObj<typeof meta> = {
  args:{api:{...interactiveFixtureApi(),exportStackArchive:async () => new Response('archive'),importStackArchive:async () => ({operation_id:'import-example',stack_id:'imported',status:'pending'})}},
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(await canvas.findByRole('button', { name: 'Add app' }))
    await userEvent.click(await canvas.findByRole('button', { name: 'Restore app' }))
  },
}
export const AppLibrary: StoryObj<typeof meta> = {
  args: { api: { ...interactiveFixtureApi([]), request: async path => path === '/app-catalog' ? [{ id: 'mariadb', title: 'MariaDB' }] : path.endsWith('/network') ? { requires_network: true, pools: [{ name: 'LAB', start_ip: '192.0.2.10', end_ip: '192.0.2.20' }] } : { operation_id: 'install', stack_id: 'db' }, getOperation: async () => ({ operation_id: 'install', state: 'succeeded' as const, checkpoint: 'succeeded', actor: 'admin', action: 'start', created_at: node.created_at, updated_at: node.updated_at }) } },
  play: async ({ canvasElement }) => { await userEvent.click(await within(canvasElement).findByRole('button', { name: 'App library' })) },
}
export const ImportArchive: StoryObj<typeof meta> = {
  args:{api:{...interactiveFixtureApi(),exportStackArchive:async () => new Response('archive'),importStackArchive:async () => ({operation_id:'import-example',stack_id:'imported',status:'pending'})}},
  play:async ({canvasElement}) => {await userEvent.click(await within(canvasElement).findByRole('button',{name:'Import archive'}))},
}
export const WorkloadActions: StoryObj<typeof meta> = {
  args: { api: interactiveFixtureApi([stack]) },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Open plex' }))
  },
}
const moveHost = { ...node, id: 'node-2', name: 'lab-beta' }
function moveFixtureApi() {
  const published = { ...stack, compose_file: 'services: { web: { ports: ["8080:80"] } }' }
  const api = interactiveFixtureApi([published])
  let moved = false
  let polls = 0
  return {
    ...api,
    listNodes: async () => [node, moveHost],
    listStacks: async () => [moved ? { ...published, primary_node: moveHost.id, secondary_node: node.id } : published],
    listNetworkPools: async () => [],
    getNodeStats: async (id: string) => ({ node_id: id, range: '1h' as const, series: {} }),
    getStorageStats: async (id: string) => ({ node_id: id, range: '1h' as const, series: {} }),
    request: async (...args: Parameters<typeof api.request>) => args[0] === '/stacks/stack-1/status' ? { stack_ip: '192.168.1.50' } : api.request(...args),
    moveStack: async () => { polls = 0; return { operation_id: 'move-example' } },
    getOperation: async (): Promise<Operation> => {
      polls++
      moved = polls >= 4
      const checkpoint = ['seeding', 'reserving-destination', 'final-sync'][polls - 1] ?? 'succeeded'
      return { operation_id: 'move-example', action: 'move', actor: 'admin', state: moved ? 'succeeded' : 'running', checkpoint, created_at: node.created_at, updated_at: node.updated_at }
    },
  }
}
export const MoveApp: StoryObj<typeof meta> = {
  args: { api: moveFixtureApi() },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(await canvas.findByRole('button', { name: /^plex runtime:/ }))
    await userEvent.click(await within(canvasElement.ownerDocument.body).findByRole('menuitem', { name: 'Move app…' }))
    await userEvent.selectOptions(await canvas.findByLabelText('Destination host'), moveHost.id)
  },
}
export const FailoverPreview: StoryObj<typeof meta> = {
  args: { api: {
    ...interactiveFixtureApi([{ ...stack, secondary_node: failoverTarget.id, replica: true, stale: true }]),
    listNodes: async () => [{ ...node, status: 'offline' }, failoverTarget],
    getNodeStats: async id => ({ node_id: id, range: '1h', series: {} }),
    getStorageStats: async id => ({ node_id: id, range: '1h', series: {} }),
    listNetworkPools: async () => [],
    previewFailover: async () => ({ ...failoverPoint, mode: 'clone', requires_network: true }),
    triggerFailover: async () => ({ operation_id: 'failover-example', stack_id: 'new-app', status: 'pending' }),
    getOperation: async () => ({ operation_id: 'failover-example', action: 'failover', actor: 'admin', state: 'succeeded', checkpoint: 'succeeded', created_at: node.created_at, updated_at: node.updated_at }),
  } },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: /^plex \(cached\) replication:/ }))
    await userEvent.click(await within(canvasElement.ownerDocument.body).findByRole('menuitem', { name: 'Fail over to standby' }))
  },
}
export const NodeKey: StoryObj<typeof meta> = {
  args: { api: interactiveFixtureApi() },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Settings' }))
    await userEvent.click(await within(canvasElement).findByRole('button', { name: /Node key/ }))
  },
}
export const EventHistory: StoryObj<typeof meta> = {
  args: { api: { ...interactiveFixtureApi(), listAuditLog: async () => Array.from({ length: 5 }, (_, index) => ({ id: `audit-${index}`, actor: 'admin', action: 'Snapshot', resource_type: 'stack', resource_id: stack.id, ts: `2026-11-02T05:0${index}:00Z`, outcome: 'succeeded' })) } },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: /^Events:/ }))
  },
}
export const CachedPeerView: StoryObj<typeof meta> = { args: { api: { ...fixtureApi(), listStacks: async () => [stack, { ...stack, id: 'peer-stack', primary_node: 'peer-node', name: 'web', replica: true, stale: true, observed_revision: 42 }] } } }
const devApi = fixtureApi()
const raftHealth = devApi.getRaftHealth
devApi.getRaftHealth = async () => ({ ...await raftHealth(), dev_mode: true })
export const Development: StoryObj<typeof meta> = { args: { api: devApi } }
export const ApplianceUpdates: StoryObj<typeof meta> = { args: { api: { ...fixtureApi(), listUpdateReleases: async () => [{ tag_name: 'manage-v1.2.3' }], getUpdateStatus: async () => null, runUpdateAction: async () => ({ operation_id: 'example', state: 'running', phase: 'preflight' }) } } }

export const ActiveProtection: StoryObj<typeof meta> = {
  args: { api: { ...interactiveFixtureApi([{ ...stack, secondary_node: 'node-2' }]),
    listNodes: async () => [{ ...node, name: 'node-01' }, { ...node, id: 'node-2', name: 'node-02' }, { ...node, id: 'node-3', name: 'node-03' }],
    getNodeStats: async id => ({ node_id: id, range: '1h', series: {} }),
    getStorageStats: async id => ({ node_id: id, range: '1h', series: {} }),
    listBackupTargets: async () => [{ stack_id: stack.id, dataset: 'floatlab/plex/data', node_id: 'node-3', source_node_id: node.id, enabled: true, cleanup_pending: false, schedule: 'h/24', local_policy: 'h/24' }],
    listReplication: async () => [{ id: 'standby-sync', dest_node_id: 'node-2', state: 'running', created_at: new Date().toISOString() }, { id: 'backup-sync', dest_node_id: 'node-3', dataset: 'floatlab/plex/data', state: 'running', created_at: new Date().toISOString() }],
  } },
}

export const QueuedRemoval: StoryObj<typeof meta> = {
  args: { api: {
    ...interactiveFixtureApi([stack]),
    deleteStack: async () => ({ operation_id: 'demo-removal' }),
    getOperation: async () => ({ operation_id: 'demo-removal', state: 'running', checkpoint: 'stopping', action: 'delete', actor: 'operator', created_at: stack.created_at, updated_at: stack.updated_at }),
  } },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(await canvas.findByRole('button', { name: 'plex runtime: Running' }))
    await userEvent.click(await within(canvasElement.ownerDocument.body).findByRole('menuitem', { name: 'Terminate app…' }))
    await userEvent.click(await canvas.findByRole('button', { name: 'Terminate app' }))
  },
}

export const HostSelection: StoryObj<typeof meta> = {
  args: { api: interactiveFixtureApi([stack]) },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Inspect lab-alpha' }))
  },
}
export const MobileApp: StoryObj<typeof meta> = { ...WorkloadActions, globals: { viewport: { value: 'mobile1' } } }

const demoNodes = ['Study', 'Lounge', 'Garage'].map((name, i) => ({
  ...node, name, hostname: name.toLowerCase() + '.local', id: 'node-' + (i + 1),
}))
const demoApps = ['Home Assistant', 'Immich', 'Jellyfin', 'Nextcloud', 'Postgres', 'Vaultwarden', 'Frigate', 'Portainer']
const metric = (name: string, value: number) => ({ name, labels: {}, points: [{ ts: 1, value }] })

export const Overview: StoryObj<typeof meta> = {
  args: {
    api: {
      ...interactiveFixtureApi(demoApps.map((name, i) => ({
        ...stack, name, id: 'stack-' + (i + 1), primary_node: demoNodes[i % 3]!.id,
        secondary_node: i < 5 ? demoNodes[(i + 1) % 3]!.id : undefined,
        state: i === 1 ? 'Failed' : i === 7 ? 'Idle' : 'RunningPrimary',
      }))),
      listNodes: async () => demoNodes,
      getNodeStats: async id => ({
        node_id: id, range: '1h', series: {
          cpu_usage_percent: metric('cpu_usage_percent', id === 'node-1' ? 14 : 36),
          memory_used_bytes: metric('memory_used_bytes', id === 'node-2' ? 12e9 : 6e9),
          memory_total_bytes: metric('memory_total_bytes', 16e9),
        },
      }),
      getStorageStats: async id => ({
        node_id: id, range: '1h', series: {
          zfs_pool_alloc_bytes: metric('zfs_pool_alloc_bytes', id === 'node-3' ? 720e9 : 450e9),
          zfs_pool_size_bytes: metric('zfs_pool_size_bytes', 1e12),
        },
      }),
      getNodeLogs: async () => [],
      getUpdateStatus: async () => null,
      listUpdateReleases: async () => [],
      listNotifications: async () => [
        { id: '1', node_id: 'node-2', severity: 'critical', title: 'Container', body: 'Immich failed to start', state: 'unread', created_at: node.updated_at },
        { id: '2', node_id: 'node-3', severity: 'info', title: 'App started', body: 'Jellyfin is running', state: 'unread', created_at: node.created_at },
      ],
    },
  },
}
