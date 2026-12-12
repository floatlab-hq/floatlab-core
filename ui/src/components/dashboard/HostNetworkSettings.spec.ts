import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type HostNetworkApi } from '@floatlab/client'
import { node } from '../../dashboard/live-fixtures'
import { change, config, networkFixture, status } from './network-fixtures'
import HostNetworkSettings from './HostNetworkSettings.vue'

enableAutoUnmount(afterEach)
afterEach(() => { vi.useRealTimers() })

async function render(overrides: Partial<HostNetworkApi> = {}, pending = false) {
  const api = { ...networkFixture(pending), ...overrides }
  const load = vi.spyOn(api, 'getHostNetwork')
  const apply = vi.spyOn(api, 'applyHostNetwork')
  const wrapper = mount(HostNetworkSettings, { props: { node, api } })
  await flushPromises()
  async function click(text: string) {
    await wrapper.findAll('button').find(item => item.text() === text)!.trigger('click')
    await flushPromises()
  }
  async function review() {
    await wrapper.get('form').trigger('submit')
    expect(wrapper.text()).toContain('Reconnect and confirm')
    await click('Apply network changes')
  }
  return { wrapper, load, apply, click, review, api }
}

describe('Host network settings', () => {
  it('shows live status, edits static fields, DNS and a bond and confirms the trial', async () => {
    const { wrapper, load, apply, click, review, api } = await render()
    expect(load).toHaveBeenCalledWith(node.id)
    expect(wrapper.text()).toContain('192.0.2.5/24')
    expect(wrapper.text()).toContain('Down')
    await wrapper.get('select').setValue('static')
    const inputs = wrapper.findAll('input')
    await inputs[0]!.setValue('192.0.2.8')
    await inputs[1]!.setValue('255.255.255.0')
    await inputs[2]!.setValue('192.0.2.1')
    await click('Remove DNS server')
    expect(wrapper.text()).toContain('DHCP can provide DNS')
    await click('Add DNS server')
    await wrapper.get('[aria-label="DNS server 1"]').setValue('8.8.8.8')
    await click('Add bond')
    expect(wrapper.get('[type="submit"]').attributes('disabled')).toBeDefined()
    await wrapper.get('input[maxlength="15"]').setValue('bond0')
    const members = status.live.adapters.slice(0, 2).map(item => item.permanent_mac)
    await wrapper.findAll('select[multiple]')[1]!.setValue(members)
    expect(wrapper.get('select[multiple]').findAll('option')).toHaveLength(1)
    await wrapper.get('select[multiple]').setValue([status.live.adapters[2]!.mac])
    await wrapper.get('form').trigger('submit')
    const differences = wrapper.get('[aria-label="Changes from confirmed settings"]')
    expect(differences.text()).toContain('1.1.1.1 → 8.8.8.8')
    expect(differences.text()).toContain('DHCP → 192.0.2.8')
    expect(differences.text()).toContain('bond0')
    expect(apply).not.toHaveBeenCalled()
    await click('Back to editing')
    await review()
    expect(apply).toHaveBeenCalledWith(node.id, 'current', {
      ...config, ipv4: { mode: 'static', address: '192.0.2.8', netmask: '255.255.255.0', gateway: '192.0.2.1' },
      dns_servers: ['8.8.8.8'], excluded_macs: [status.live.adapters[2]!.mac], bonds: [{ name: 'bond0', members, mode: '802.3ad' }],
    }, expect.any(String))
    expect(wrapper.text()).toContain('Confirm by')
    const confirm = vi.spyOn(api, 'confirmHostNetworkChange')
    await click('Confirm network')
    expect(confirm).toHaveBeenCalledWith(node.id, 'change')
    expect(wrapper.text()).toContain('Network settings confirmed')
    expect(wrapper.emitted('changed')).toHaveLength(1)
    await click('Remove bond')
    expect(wrapper.find('input[maxlength="15"]').exists()).toBe(false)
  })

  it('resumes existing changes and rolls back even if the pool store is unavailable', async () => {
    const { api, wrapper, click } = await render({ listNetworkPools: async () => { throw new Error('Unavailable') } }, true)
    const rollback = vi.spyOn(api, 'rollbackHostNetworkChange')
    expect(wrapper.text()).toContain('Default pool options unavailable')
    expect(wrapper.text()).toContain('pool (unavailable)')
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('8.8.8.8')
    await click('Check change')
    await click('Roll back')
    expect(rollback).toHaveBeenCalledWith(node.id, change.id)
    expect(wrapper.text()).toContain('Network changes rolled back')
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('1.1.1.1')
  })

  it('drops static fields for DHCP, preserves the key on uncertain retries and checks until completion', async () => {
    vi.useFakeTimers()
    const applyHostNetwork = vi.fn().mockRejectedValueOnce(new Error('Connection interrupted')).mockResolvedValueOnce({ ...change, state: 'applying' })
    const getHostNetworkChange = vi.fn().mockRejectedValueOnce(new Error('Host restarting')).mockResolvedValueOnce(change)
      .mockResolvedValueOnce({ ...change, state: 'failed', error: 'Cannot arm rollback' })
    const { wrapper, review, click } = await render({ applyHostNetwork, getHostNetworkChange })
    await wrapper.get('select').setValue('static')
    await wrapper.get('input').setValue('192.0.2.9')
    await wrapper.get('select').setValue('dhcp')
    await wrapper.findAll('select')[1]!.setValue('')
    await review()
    expect(wrapper.text()).toContain('Connection interrupted')
    await click('Apply network changes')
    expect(applyHostNetwork.mock.calls[0]![3]).toEqual(applyHostNetwork.mock.calls[1]![3])
    expect(applyHostNetwork.mock.calls[1]![2]).toEqual({ ...config, default_pool_id: undefined })
    expect(wrapper.text()).toContain('Applying network settings')
    await vi.advanceTimersByTimeAsync(2000)
    expect(getHostNetworkChange).toHaveBeenCalledWith(node.id, change.id)
    expect(wrapper.text()).toContain('Host restarting')
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('Confirm by')
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('Network change failed · Cannot arm rollback')
    await vi.advanceTimersByTimeAsync(2000)
    expect(getHostNetworkChange).toHaveBeenCalledTimes(3)
  })

  it('retains missing adapter assignments, warns about losing uplink and clears polling on unmount', async () => {
    vi.useFakeTimers()
    const { api, wrapper } = await render({ getHostNetwork: async () => ({
      ...status, change: { ...change, candidate: { ...config, excluded_macs: ['old-mac'] } }, live: { ...status.live, adapters: [] },
    }) })
    const check = vi.spyOn(api, 'getHostNetworkChange')
    expect(wrapper.text()).toContain('old-mac (unavailable)')
    expect(wrapper.text()).toContain('Keep at least one eligible adapter')
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(2000)
    expect(check).not.toHaveBeenCalled()
  })

  it('recovers after a failed load and reports expired sessions', async () => {
    const { wrapper, click } = await render({
      getHostNetwork: vi.fn().mockRejectedValueOnce(new Error('Host offline')).mockResolvedValueOnce(status).mockRejectedValueOnce(new ApiError('Expired', 401)),
      listNetworkPools: vi.fn().mockRejectedValueOnce(new ApiError('Expired', 401)),
    })
    expect(wrapper.get('[role="alert"]').text()).toBe('Host offline')
    await click('Refresh network')
    expect(wrapper.text()).toContain('LAN configuration')
    await click('Refresh network')
    expect(wrapper.emitted('unauthorized')).toHaveLength(2)
  })

  it('does not offer rollback on a confirmed change if reloading the host fails', async () => {
    const { click, wrapper } = await render({
      getHostNetwork: vi.fn().mockResolvedValueOnce({ ...status, change }).mockRejectedValueOnce(new Error('Network unavailable')),
    }, true)
    await click('Confirm network')
    expect(wrapper.text()).toContain('Network settings confirmed')
    expect(wrapper.text()).toContain('Network unavailable')
    expect(wrapper.find('[aria-label="Network change"]').exists()).toBe(false)
  })
})
