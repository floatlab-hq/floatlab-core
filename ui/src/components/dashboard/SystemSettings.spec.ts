import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { ApiError, createApiClient } from '@floatlab/client'
import { node, stack } from '../../dashboard/live-fixtures'
import StandaloneRestore from './StandaloneRestore.vue'
import SystemSettings from './SystemSettings.vue'

async function setup() {
  const responses: Record<string, unknown> = {
    '/health': { version: '2.0', status: 'ok', uptime_seconds: 20 },
    '/health/raft': { leader: 'alpha', state: 'Leader', peers: ['beta'] },
    '/health/ready': { ready: true, checks: { hostd: { ok: true } } },
    '/settings/workload-upgrades': { window: '02:00-03:00' },
    '/storage/pools': [{ node_id: node.id, name: 'data', state: 'ONLINE', size_bytes: 2 ** 31, free_bytes: 2 ** 30, alloc_bytes: 2 ** 30 }],
    '/storage/faults?include_cleared=false': [],
    '/storage/faults?include_cleared=true': [{ node_id: node.id, pool: 'data', message: 'Checksum failure', cleared_at: node.created_at }],
    '/storage/pools/node-1/data': { vdevs: [{ name: 'disk1', state: 'ONLINE' }], scrub: { state: 'completed', repaired_bytes: 1024, errors: 0 } },
    '/failover/status': [{ stack_id: stack.id, state: 'failed', triggered_by: 'manual', error: 'Storage offline' }],
    '/operations/my%2Fid': { operation_id: 'my/id', action: 'move', state: 'running', checkpoint: 'seeding', stack_id: stack.id },
  }
  const request = vi.fn(async (path: string) => responses[path])
  const wrapper = mount(SystemSettings, { props: { nodes: [node], stacks: [stack], api: { request } } })
  await flushPromises()
  async function click(label: string) {
    await wrapper.findAll('button').find(button => button.text() === label)!.trigger('click')
    await flushPromises()
  }
  return { wrapper, request, click }
}

describe('System settings', () => {
  it('reports health checks, Raft and authorization errors', async () => {
    const { wrapper, request, click } = await setup()
    expect(wrapper.text()).toContain('Healthy')
    expect(wrapper.text()).toContain('beta')
    request.mockRejectedValueOnce(new ApiError('Expired', 401))
    await click('Refresh')
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  })
  it('renders individual failed checks on a 503 readiness response through the HTTP client', async () => {
    const api = createApiClient({ baseUrl: 'https://lab.invalid', fetch: async url => String(url).endsWith('/ready')
      ? new Response(JSON.stringify({ ready: false, checks: { hostd: { ok: false, error: 'offline' } } }), { status: 503 })
      : new Response('{}') })
    const wrapper = mount(SystemSettings, { props: { nodes: [], stacks: [], api } })
    await flushPromises()
    expect(wrapper.text()).toContain('Not ready')
    expect(wrapper.text()).toContain('Failed offline')
    expect(wrapper.text()).not.toContain('"checks"')
  })
  it('validates and saves a daily time window that crosses midnight', async () => {
    const { wrapper, request, click } = await setup()
    await click('App upgrades')
    const [from, to] = wrapper.findAll('input')
    expect(from!.element.value).toBe('02:00')
    expect(to!.element.value).toBe('03:00')
    await from!.setValue('03:00')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('different')
    await from!.setValue('23:00')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/settings/workload-upgrades', expect.objectContaining({ method: 'PUT', body: '{"window":"23:00-03:00"}' }))
    expect(wrapper.text()).toContain('Upgrade window saved')
  })
  it('offers backup recovery even when no app remains', async () => {
    const { wrapper, click } = await setup()
    const restoreApi = { getBackupConfig: vi.fn(), listBackups: vi.fn(), restoreBackup: vi.fn() }
    await wrapper.setProps({ stacks: [], restoreApi })
    await click('Storage')
    const form = wrapper.getComponent(StandaloneRestore)
    expect(form.find('[aria-label="Original host ID"]').exists()).toBe(true)
    form.vm.$emit('restored')
    form.vm.$emit('unauthorized')
    expect(wrapper.emitted('restored')).toHaveLength(1)
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  })
  it('lists pools, checks device health and filters faults', async () => {
    const { wrapper, click } = await setup()
    await click('Storage')
    expect(wrapper.text()).toContain('1 GiB of 2 GiB')
    expect(wrapper.text()).toContain('No matching faults')
    await click('Check devices and scrub')
    expect(wrapper.text()).toContain('disk1')
    expect(wrapper.text()).toContain('Scrub completed')
    await wrapper.get('[role=switch]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Checksum failure')
  })
  it('shows failed failovers, looks up operations and clears stale results on errors', async () => {
    const { wrapper, request, click } = await setup()
    await click('Failover')
    expect(wrapper.text()).toContain('plex · failed')
    expect(wrapper.text()).toContain('Storage offline')
    await click('Operations')
    await wrapper.get('input').setValue('my/id')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('running seeding')
    request.mockRejectedValueOnce(new Error('Not found'))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('Not found')
    expect(wrapper.text()).not.toContain('seeding')
  })
})
