import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import LiveHostDetail from './LiveHostDetail.vue'
import { node } from '../../dashboard/live-fixtures'
describe('Live host detail', () => {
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
