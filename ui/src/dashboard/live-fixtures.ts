// Fixtures are consumed only by stories and tests, never the application entrypoint.
import { createApiClient, type Container, type FailoverPreview, type FloatLabApi, type LogLine, type Node, type Operation, type Stack } from '@floatlab/client'
export const node: Node = {
  id: 'node-1', name: 'lab-alpha', hostname: 'alpha.local', role: 'primary', status: 'online',
  addresses: [{ type: 'LAN-6', address: '2001:db8::1/64', interface: 'eth0' }],
  zfs_pool: 'floatlab', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
}
export const stack: Stack = {
  id: 'stack-1', name: 'plex', state: 'RunningPrimary', primary_node: node.id,
  compose_file: 'services: {}', dataset_path: 'floatlab/plex', failover_mode: 'manual',
  created_at: node.created_at, updated_at: node.updated_at,
}
export const failoverTarget = { ...node, id: 'node-2', name: 'lab-beta' }
export const failoverPoint: FailoverPreview = {
  stack_id: stack.id, source_node_id: node.id, destination_node_id: failoverTarget.id, mode: 'takeover',
  recovery_point: 'verified-point', snapshot: 'fl-verified', snapshot_at: node.created_at, potential_data_loss_seconds: 60,
  requires_network: false, datasets: [{ dataset: 'floatlab/plex/data', snapshot: 'fl-verified' }],
}
export const fixtureData: Record<string, unknown> = {
  '/api/v1/nodes': [node], '/api/v1/stacks': [stack],
  '/api/v1/notifications': [{ id: 'event-1', severity: 'info', state: 'unread', title: 'App started', body: 'plex is running', node_id: node.id, created_at: node.created_at }],
  '/api/v1/logs/audit': [], '/api/v1/alerts': [], '/api/v1/alert-rules': [],
  '/api/v1/nodes/node-1': node, '/api/v1/nodes/node-1/stacks': [stack],
  '/api/v1/nodes/node-1/health': { status: 'reachable', latency_ms: 4 },
  '/api/v1/health': { status: 'ok', version: '1.0', uptime_seconds: 3600 },
  '/api/v1/health/ready': { ready: true, checks: { raft: { ok: true }, rqlite: { ok: true }, hostd: { ok: true } } },
  '/api/v1/settings/workload-upgrades': { window: '02:00-03:00' },
  '/api/v1/settings/network-pools': [], '/api/v1/network/pools': [], '/api/v1/network/allocations': [], '/api/v1/networks': [],
  '/api/v1/storage/pools': [], '/api/v1/storage/faults': [], '/api/v1/failover/status': [],
  '/api/v1/lab/status': { lab_id: 'demo', node_id: node.id, quorum: true, trust_revision: 1, applied_trust_revision: 1, acknowledged_trust_revision: 1 },
  '/api/v1/lab/members': { members: [{ node_id: node.id, status: 'active', peer_url: 'https://alpha.local', raft_address: 'alpha:7000', rqlite_address: 'alpha:4001' }] },
  '/api/v1/health/raft': { leader: 'alpha', state: 'Leader', peers: ['alpha'], commit_index: 1, last_log_index: 1 },
  '/api/v1/stats/nodes/node-1': { node_id: node.id, range: '1h', series: {} },
  '/api/v1/stats/query': { query: 'fl_zfs_dataset_used_bytes', series: [
    { name: 'fl_zfs_dataset_used_bytes', labels: { node_id: node.id, dataset: stack.dataset_path }, points: [{ ts: Date.now(), value: 5 * 2 ** 30 }] },
  ] },
  '/api/v1/stats/storage/node-1': { node_id: node.id, range: '1h', series: {} },
  '/api/v1/logs/nodes/node-1': [{ ts: node.created_at, stream: 'stdout', msg: 'Host connected' }],
  '/api/v1/auth/token': { access_token: 'story-only', token_type: 'Bearer', expires_in: 3600 },
}
export function fixtureApi() {
  return createApiClient({ baseUrl: 'https://story.invalid/api/v1', fetch: async input => {
    const data = fixtureData[new URL(String(input)).pathname]
    return new Response(JSON.stringify(data ?? { message: 'This command is unavailable in the story' }), { status: data === undefined ? 404 : 200, headers: { 'content-type': 'application/json' } })
  } })
}

// Each story gets its own mutable lab, so actions never reach an appliance.
export function interactiveFixtureApi(initial: Stack[] = [{ ...stack, state: 'Idle' }]) {
  let stacks = initial.map(value => ({ ...value }))
  const base = fixtureApi()
  const containerStates: Record<string, Container['status']> = {}
  const operations = new Map<string, Operation>()
  const find = (id: string) => stacks.find(value => value.id === id)!
  return {
    ...base,
    listStacks: async () => stacks.map(value => ({ ...value })),
    getStack: async (id: string) => ({ ...find(id) }),
    getStackConfig: async (id: string) => find(id).compose_file,
    validateCompose: async () => {},
    createStack: async (body: { name: string; compose_file: string }) => {
      const created: Stack = { ...stack, ...body, id: `stack-${stacks.length + 1}`, state: 'Idle' }
      stacks = [...stacks, created]
      return created
    },
    updateCompose: async (id: string, compose_file: string) => Object.assign(find(id), { compose_file }),
    applyCompose: async (id: string, compose_file: string, operation_id: string): ReturnType<FloatLabApi['applyCompose']> => {
      Object.assign(find(id), { compose_file })
      operations.set(operation_id, { operation_id, stack_id: id, action: 'compose-apply', actor: 'demo', state: 'succeeded', checkpoint: '', created_at: node.created_at, updated_at: node.updated_at })
      return { operation_id, stack_id: id, status: 'pending' }
    },
    getOperation: async (id: string) => operations.get(id) ?? base.getOperation(id),
    startStack: async (id: string) => Object.assign(find(id), { state: 'RunningPrimary' }),
    stopStack: async (id: string) => Object.assign(find(id), { state: 'Idle' }),
    deleteStack: async (id: string, purge?: boolean) => {
      if (purge) stacks = stacks.filter(value => value.id !== id)
      else Object.assign(find(id), { state: 'Terminated' })
    },
    listContainers: async (id: string): Promise<Container[]> => [{ id: 'container-1', name: `${find(id).name}-web`, service: 'web', image: 'nginx:alpine', status: containerStates[id] ?? (find(id).state === 'Idle' ? 'stopped' : 'running'), node_id: node.id, stack_id: id }],
    startContainer: async (id: string): Promise<Container> => ({ id: 'container-1', name: `${find(id).name}-web`, service: 'web', image: 'nginx:alpine', status: containerStates[id] = 'running', node_id: node.id, stack_id: id }),
    stopContainer: async (id: string): Promise<Container> => ({ id: 'container-1', name: `${find(id).name}-web`, service: 'web', image: 'nginx:alpine', status: containerStates[id] = 'stopped', node_id: node.id, stack_id: id }),
    execContainer: async () => ({ stdout: 'Demo command completed\n', stderr: '', exit_code: 0 }),
    getStackLogs: async (): Promise<LogLine[]> => [{ ts: node.created_at, stream: 'stdout', msg: 'Demo web service ready' }],
    getContainerLogs: async (): Promise<LogLine[]> => [{ ts: node.created_at, stream: 'stdout', msg: 'Demo web service ready' }],
    getStackStats: async () => [],
    listSnapshots: async () => [],
    createSnapshot: async () => ({ state: 'accepted' }),
    upgradeStack: async () => ({ state: 'accepted' }),
    listBackupTargets: async () => [],
    listReplication: async () => [],
  }
}
