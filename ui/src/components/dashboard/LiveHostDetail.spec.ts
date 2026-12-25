import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import HostRegistration from './HostRegistration.vue'
import HostNetworkSettings from './HostNetworkSettings.vue'
import LiveHostDetail from './LiveHostDetail.vue'
import { node, stack, fixtureApi } from '../../dashboard/live-fixtures'
describe('Live host detail', () => {
  it('checks health, shows current assignments and exposes settings per host', async () => {
    const request = vi.fn().mockResolvedValueOnce({ status: 'reachable', latency_ms: 10, compatibility: {
      status: 'compatible', host_version: '3.2', required: { min_host_version: '3', max_host_version: '4' },
    } }).mockResolvedValueOnce([stack, { stack_id: 'two', stack_name: 'Other', role: 'secondary', state: 'Idle' }]).mockResolvedValue(node)
    const wrapper = mount(LiveHostDetail, { props: { node, apps: [], api: { request }, networkApi: fixtureApi() } })
    async function click(label: string) {
      await wrapper.findAll('button').find(button => button.text() === label)!.trigger('click')
      await flushPromises()
    }
    await click('Check host health')
    expect(request).toHaveBeenCalledWith('/nodes/node-1/health')
    expect(wrapper.text()).toContain('reachable · 10 ms')
    expect(wrapper.text()).toContain('3.2 · compatible')
    await click('Apps')
    await click('Check app assignments')
    expect(request).toHaveBeenCalledWith('/nodes/node-1/stacks')
    expect(wrapper.text()).toContain('primary · RunningPrimary')
    expect(wrapper.text()).toContain('secondary · Idle')
    await click(stack.name)
    expect(wrapper.emitted('openApp')).toEqual([[stack.id]])
    await click('Settings')
    expect(wrapper.get('input').element.value).toBe(node.name)
    await click('Network')
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('Network')
  })
  it('propagates session errors and refreshes after deregistration', async () => {
    const wrapper = mount(LiveHostDetail, { props: { node, apps: [], api: fixtureApi(), networkApi: fixtureApi() } })
    await wrapper.findAll('[role=tab]').find(item => item.text() === 'Network')!.trigger('click')
    const network = wrapper.getComponent(HostNetworkSettings)
    network.vm.$emit('unauthorized')
    network.vm.$emit('changed')
    await wrapper.findAll('[role=tab]').find(item => item.text() === 'Settings')!.trigger('click')
    const registration = wrapper.getComponent(HostRegistration)
    registration.vm.$emit('unauthorized')
    registration.vm.$emit('changed')
    registration.vm.$emit('removed')
    expect(wrapper.emitted('unauthorized')).toHaveLength(2)
    expect(wrapper.emitted('changed')).toHaveLength(3)
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
  it('shows failed host checks and empty assignments', async () => {
    const request = vi.fn().mockRejectedValueOnce(new Error('Disconnected')).mockResolvedValue([])
    const wrapper = mount(LiveHostDetail, { props: { node, apps: [], api: { request } } })
    await wrapper.get('[role=tabpanel] button').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe('Disconnected')
    await wrapper.findAll('[role=tab]')[1]!.trigger('click')
    await wrapper.findAll('button').find(button => button.text() === 'Check app assignments')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('No apps assigned')
  })
  it('renders actual node configuration and unavailable storage/logs', async () => {
    const wrapper = mount(LiveHostDetail, { props: { node, apps: [] } })
    expect(wrapper.text()).toContain('alpha.local')
    expect(wrapper.text()).toContain('primary')
    const tabs = wrapper.findAll('[role="tab"]')
    await tabs[2]!.trigger('click')
    expect(wrapper.text()).toContain('Storage metrics unavailable')
    await tabs[3]!.trigger('click')
    expect(wrapper.text()).toContain('Logs unavailable')
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
  it('shows a loading state and lets the user retry unavailable pool data', async () => {
    let unavailable!: (reason: Error) => void
    const loadPool = vi.fn()
      .mockImplementationOnce(() => new Promise((_, reject) => { unavailable = reject }))
      .mockResolvedValueOnce(undefined)
    const wrapper = mount(LiveHostDetail, { props: { node, apps: [], loadPool } })
    const tabs = wrapper.findAll('[role="tab"]')
    expect(loadPool).not.toHaveBeenCalled()
    await tabs[2]!.trigger('click')
    expect(wrapper.get('[role="status"]').text()).toBe('Loading storage…')
    unavailable(new Error('Unavailable'))
    await flushPromises()
    expect(wrapper.text()).toContain('Storage metrics unavailable')
    await tabs[0]!.trigger('click')
    await tabs[2]!.trigger('click')
    expect(loadPool).toHaveBeenCalledTimes(2)
  })
  it('distinguishes loading, unavailable, and empty dataset inventory', async () => {
    let finish!: (datasets: [] | undefined) => void
    const loadDatasets = vi.fn(() => new Promise<[] | undefined>(resolve => { finish = resolve }))
    const wrapper = mount(LiveHostDetail, { props: { node, apps: [], loadDatasets } })
    const tabs = wrapper.findAll('[role="tab"]')
    expect(loadDatasets).not.toHaveBeenCalled()
    await tabs[2]!.trigger('click')
    expect(wrapper.get('[role="status"]').text()).toBe('Loading datasets…')
    finish(undefined)
    await flushPromises()
    expect(wrapper.text()).toContain('Dataset inventory unavailable')
    await tabs[0]!.trigger('click')
    await tabs[2]!.trigger('click')
    finish([])
    await flushPromises()
    expect(wrapper.text()).toContain('No managed datasets on this pool.')
  })
  it('charts historical CPU and memory from timestamped node samples', async () => {
    const series = (values: number[]) => ({
      name: 'test', labels: {}, points: values.map((value, index) => ({ ts: 1_783_000_000_000 + index * 60_000, value })),
    })
    const stats = { node_id: node.id, range: '1h' as const, series: {
      cpu_usage_percent: series([10, 30]),
      memory_used_bytes: series([2 ** 30, 2 ** 31]),
      memory_total_bytes: series([2 ** 32, 2 ** 32]),
    } }
    const wrapper = mount(LiveHostDetail, { props: { node, apps: [], stats } })
    await wrapper.findAll('[role="tab"]').find(tab => tab.text() === 'Metrics')!.trigger('click')
    expect(wrapper.text()).toContain('30.0%')
    expect(wrapper.text()).toContain('2 GiB / 4 GiB')
    expect(wrapper.get('[aria-label="CPU usage history over the last hour"] polyline').attributes('points')).toBe('0,90 320,70')
    expect(wrapper.get('[aria-label="Memory used history over the last hour"] polyline').attributes('points')).toBe('0,75 320,50')
  })
})

it('inspects service, network and log summaries and clears unavailable results', async () => {
  const request = vi.fn().mockResolvedValueOnce({
    services: [{ name: 'floatlab-control', state: 'running' }],
    network: { config: { ipv4: { mode: 'dhcp' }, dns_servers: [] }, live: { addresses: ['192.0.2.1/24'], gateways: [], dns_servers: ['192.0.2.2'] } },
    control_logs: [{ time: '2026-01-01T00:00:00Z', service: 'floatlab-control', event: 'HTTP 503' }], journal: [],
  }).mockResolvedValueOnce({
    services: [], network: { config: { ipv4: { mode: 'static' }, dns_servers: ['192.0.2.2'] }, live: { gateways: ['192.0.2.254'], addresses: null } },
  }).mockResolvedValueOnce({ services: [] }).mockRejectedValueOnce(new Error('Host offline'))
  const wrapper = mount(LiveHostDetail, { props: { node, apps: [], api: { request } } })
  await wrapper.findAll('[role=tab]').find(item => item.text() === 'Diagnostics')!.trigger('click')
  const button = wrapper.get('[role=tabpanel] button')
  await button.trigger('click')
  await flushPromises()
  expect(request).toHaveBeenCalledWith('/nodes/node-1/diagnostics')
  for (const value of ['running', '192.0.2.1/24', '192.0.2.2', 'HTTP 503', 'No recent events']) expect(wrapper.text()).toContain(value)
  await button.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Log unavailable')
  expect(wrapper.text()).toContain('192.0.2.254')
  expect(wrapper.text()).toContain('None')
  await button.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Network configuration unavailable')
  expect(wrapper.text()).not.toContain('HTTP 503')
  await button.trigger('click')
  await flushPromises()
  expect(wrapper.get('[role=alert]').text()).toBe('Host offline')
})

it('shows only available readings and links associated apps to their actions', async () => {
  const { hosts, apps } = await import('../../dashboard/fixtures')
  const wrapper = mount(LiveHostDetail, {
    props: { node, host: { ...hosts[0]!, cpu: '15.1%', memory: undefined }, apps: [apps[0]!] },
    slots: { default: 'Update settings' }, global: { stubs: { Teleport: true } },
  })
  expect(wrapper.findAll('.resource-track')).toHaveLength(2)
  expect(wrapper.get('.host-resources').text()).toContain('15.1%')
  expect(wrapper.get('details').text()).toContain('Update settings')
  await wrapper.findAll('[role=tab]')[1]!.trigger('click')
  await wrapper.get('.app-row').trigger('click')
  expect(wrapper.emitted('openApp')).toEqual([['postgres']])
  await wrapper.get('.app-runtime button').trigger('click')
  await wrapper.findAll('[role=menuitem]').find(item => item.text() === 'View logs')!.trigger('click')
  expect(wrapper.emitted('command')).toEqual([['postgres', 'logs']])
  wrapper.unmount()
})
