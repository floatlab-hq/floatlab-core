import { flushPromises, mount } from '@vue/test-utils'
import { ApiError, type HttpApi, type HostNetworkApi } from '@floatlab/client'
import { describe, it, vi, expect } from 'vitest'
import { failoverTarget, node, stack } from '../../dashboard/live-fixtures'
import NetworkSettings from './NetworkSettings.vue'
import { networkFixture, pool } from './network-fixtures'

async function render(overrides: Partial<HttpApi & HostNetworkApi> = {}) {
  const api = { ...networkFixture(), ...overrides }
  const request = vi.spyOn(api, 'request')
  const wrapper = mount(NetworkSettings, { props: { api, nodes: [node, failoverTarget], stacks: [stack] } })
  await flushPromises()
  async function click(text: string) {
    await wrapper.findAll('button').find(item => item.text() === text)!.trigger('click')
    await flushPromises()
  }
  async function submit() {
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }
  return { wrapper, api, request, click, submit }
}

describe('Network settings', () => {
  it('manages IPv4 ranges and sends only writable fields on update', async () => {
    const { wrapper, click, api, submit } = await render()
    expect(wrapper.text()).toContain(node.name)
    const update = vi.spyOn(api, 'updateNetworkPool')
    const remove = vi.spyOn(api, 'deleteNetworkPool')
    await click('Edit')
    await wrapper.get('select').setValue([node.id, failoverTarget.id])
    await wrapper.get('input').setValue('Public')
    await submit()
    expect(update).toHaveBeenCalledWith(pool.id, {
      name: 'Public', cidr: pool.cidr, start_ip: pool.start_ip, end_ip: pool.end_ip, node_ids: [node.id, failoverTarget.id],
    }, expect.any(String))
    expect(wrapper.text()).toContain(failoverTarget.name)
    await click('Delete')
    await click('Cancel')
    expect(remove).not.toHaveBeenCalled()
    await click('Delete')
    await click('Confirm deletion')
    expect(remove).toHaveBeenCalledWith(pool.id, expect.any(String))
    expect(wrapper.text()).toContain('No IPv4 pools')
    await click('Add IPv4 pool')
    const inputs = wrapper.findAll('input')
    for (const [index, value] of ['Spare', pool.cidr, pool.start_ip, pool.end_ip].entries()) await inputs[index]!.setValue(value)
    await wrapper.get('select').setValue([node.id])
    await submit()
    expect(wrapper.text()).toContain('Spare')
    expect(wrapper.emitted('changed')).toHaveLength(3)
  })
  it('preserves draft and retry key across a failed write, reports expired sessions and refreshes unresolved membership', async () => {
    const updateNetworkPool = vi.fn().mockRejectedValueOnce(new Error('Already allocated')).mockRejectedValueOnce(new ApiError('Expired', 401))
    const { wrapper, click, submit } = await render({ updateNetworkPool, listNetworkPools: async () => [{ ...pool, membership_resolved: false }] })
    expect(wrapper.text()).toContain('Host membership unresolved')
    await click('Edit')
    await submit()
    expect(wrapper.get('[role="alert"]').text()).toBe('Already allocated')
    await submit()
    expect(updateNetworkPool.mock.calls[0]![2]).toEqual(updateNetworkPool.mock.calls[1]![2])
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
    await click('Cancel')
    await click('Refresh')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })
  it.each([
    ['IPv6 pools', 'Add prefix pool', '/network/pools', 'prefix'],
    ['Networks', 'Add network', '/networks', 'cidr'],
  ])('creates app-scoped %s, inspects network records and confirms removal', async (tab, action, path, key) => {
    const { wrapper, request, click, submit } = await render()
    await click(tab)
    await click(action)
    await wrapper.get('input').setValue('Private')
    await wrapper.findAll('input')[1]!.setValue('fd02::/48')
    await wrapper.get('select').setValue(stack.id)
    await submit()
    expect(request).toHaveBeenCalledWith(path, expect.objectContaining({
      method: 'POST', body: JSON.stringify({ name: 'Private', [key]: 'fd02::/48', stack_id: stack.id }),
      headers: { 'idempotency-key': expect.any(String) },
    }))
    expect(wrapper.text()).toContain('Private')
    if (tab === 'Networks') {
      await click('Details')
      expect(request).toHaveBeenCalledWith('/networks/net')
      expect(wrapper.get('dd').text()).toBe('net')
      await click('Details')
      expect(wrapper.find('dd').exists()).toBe(false)
    } else {
      expect(wrapper.findAll('button').find(item => item.text() === 'Delete')!.attributes('disabled')).toBeDefined()
    }
    await wrapper.findAll('button').filter(item => item.text() === 'Delete').at(-1)!.trigger('click')
    await click('Confirm deletion')
    expect(request).toHaveBeenCalledWith(path + '/2', expect.objectContaining({ method: 'DELETE' }))
    expect(wrapper.get('fieldset').text()).not.toContain('Private')
  })
  it('filters by app, reserves an automatic IPv6 address, protects managed addresses and confirms release', async () => {
    const { wrapper, request, click, submit } = await render()
    await click('Allocations')
    await wrapper.get('select').setValue(stack.id)
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/network/allocations?stack_id=stack-1')
    expect(wrapper.text()).toContain('Managed IPv4')
    expect(wrapper.findAll('button').filter(item => item.text() === 'Release')).toHaveLength(1)
    await click('Reserve IPv6 address')
    await wrapper.get('select').setValue(stack.id)
    await wrapper.get('input').setValue('db')
    await wrapper.findAll('select')[1]!.setValue('prefix')
    await submit()
    expect(request).toHaveBeenCalledWith('/network/allocations', expect.objectContaining({
      method: 'POST', body: JSON.stringify({ stack_id: stack.id, service: 'db', prefix_pool: 'prefix' }),
    }))
    expect(wrapper.text()).toContain('db')
    await click('Release')
    expect(wrapper.text()).toContain('Withdraw routes')
    await click('Confirm release')
    expect(request).toHaveBeenCalledWith('/network/allocations/ipv6', expect.objectContaining({ method: 'DELETE' }))
  })
  it('shows empty inventories and filters unavailable dedicated pools', async () => {
    const { wrapper, click } = await render({ request: async path => path === '/network/pools' ? [{ stack_id: 'another' }] : [] })
    await click('Networks')
    expect(wrapper.text()).toContain('No logical IPv6 networks')
    await click('Allocations')
    expect(wrapper.text()).toContain('No allocations')
    await click('Reserve IPv6 address')
    expect(wrapper.text()).toContain('Add a shared or matching pool')
  })
})
