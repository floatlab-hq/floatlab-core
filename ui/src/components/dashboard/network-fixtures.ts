import type { HostNetworkChange, HostNetworkConfig, HostNetworkStatus, NetworkPool, HttpApi, HostNetworkApi } from '@floatlab/client'
import { fixtureApi, node, stack } from '../../dashboard/live-fixtures'

export const pool: NetworkPool = { id: 'pool', name: 'Services', cidr: '192.0.2.0/24', start_ip: '192.0.2.20', end_ip: '192.0.2.39', membership_resolved: true, node_ids: [node.id] }
export const config: HostNetworkConfig = { version: 1, ipv4: { mode: 'dhcp' }, default_pool_id: pool.id, excluded_macs: [], bonds: [], dns_servers: ['1.1.1.1'] }
export const status: HostNetworkStatus = {
  revision: 'current', config,
  live: {
    addresses: ['192.0.2.5/24'], gateways: ['192.0.2.1'], dns_servers: ['1.1.1.1'], primary_addresses: ['192.0.2.5/24'], bridge_mac: '02:00:00:00:00:01',
    adapters: [1, 2, 3].map(index => {
      const mac = '02:00:00:00:00:0' + index
      return { name: 'eth' + index, mac, permanent_mac: mac, eligible: true, up: index !== 3 }
    }),
  },
}
export const change: HostNetworkChange = { id: 'change', state: 'awaiting_confirmation', previous: config, candidate: { ...config, dns_servers: ['8.8.8.8'] }, deadline: new Date(Date.now() + 60000).toISOString() }

export function networkFixture(waiting = false): HttpApi & HostNetworkApi {
  let current = config
  let pending = waiting ? change : undefined
  const pools = [pool]
  const collections: Record<string, { id: string; stack_id?: string; [key: string]: unknown }[]> = {
    '/networks': [{ id: 'net', name: 'Overlay', cidr: 'fd00::/48', created_at: node.created_at }],
    '/network/pools': [{ id: 'prefix', name: 'LAN', prefix: 'fd01::/64', allocated_addresses: 1 }],
    '/network/allocations': [
      { id: 'ipv6', stack_id: stack.id, address: 'fd01::1/64', prefix_pool: 'prefix', service: 'web', allocated_at: node.created_at },
      { id: 'ipv4', stack_id: stack.id, address: pool.start_ip, pool_id: pool.id, state: 'active', allocated_at: node.created_at },
    ],
  }
  function complete(state: 'confirmed' | 'rolled_back') {
    const result = { ...pending!, state }
    if (state === 'confirmed') current = result.candidate
    pending = undefined
    return result
  }
  return {
    ...fixtureApi(),
    listNetworkPools: async () => [...pools],
    createNetworkPool: async (draft, id) => {
      const result = { ...draft, id, membership_resolved: true }
      pools.push(result)
      return result
    },
    updateNetworkPool: async (id, draft) => {
      const result = { ...draft, id, membership_resolved: true }
      pools[pools.findIndex(p => p.id === id)] = result
      return result
    },
    deleteNetworkPool: async id => { pools.splice(pools.findIndex(p => p.id === id), 1) },
    getHostNetwork: async () => ({ ...status, config: current, change: pending }),
    applyHostNetwork: async (_node, _revision, candidate) => {
      pending = { ...change, candidate, previous: current, deadline: new Date(Date.now() + 60000).toISOString() }
      return pending
    },
    getHostNetworkChange: async () => pending!,
    confirmHostNetworkChange: async () => complete('confirmed'),
    rollbackHostNetworkChange: async () => complete('rolled_back'),
    request: async (path, init) => {
      const url = new URL(path, 'https://story.invalid')
      const collection = Object.keys(collections).find(key => url.pathname === key || url.pathname.startsWith(key + '/'))!
      const items = collections[collection]
      if (!items) throw new Error('Unknown resource')
      const id = url.pathname.slice(collection.length + 1)
      const owner = url.searchParams.get('stack_id')
      if (init?.method === 'DELETE') collections[collection] = items.filter(item => item.id !== id)
      if (init?.method === 'POST') {
        const item = JSON.parse(String(init.body))
        items.push({ ...item, id: String(items.length + 1), created_at: node.created_at, allocated_at: node.created_at, address: item.address || 'fd01::2/64' })
      }
      return id ? items.find(item => item.id === id) : items.filter(item => !owner || item.stack_id === owner)
    },
  }
}
