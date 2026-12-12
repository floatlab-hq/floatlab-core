import { mount, flushPromises } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '@floatlab/client'
import { node } from '../../dashboard/live-fixtures'
import HostRegistration from './HostRegistration.vue'

describe('Host registration', () => {
  it('registers with contract defaults, blocks duplicate submits and clears the form', async () => {
    const request = vi.fn().mockResolvedValue(node)
    const wrapper = mount(HostRegistration, { props: { api: { request } } })
    for (const [key, value] of Object.entries({ name: 'alpha', hostname: 'a.local', zfs_pool: 'tank' })) {
      await wrapper.get(`input[id$="-${key}"]`).setValue(value)
    }
    await Promise.all([wrapper.get('form').trigger('submit'), wrapper.get('form').trigger('submit')])
    await flushPromises()
    expect(request).toHaveBeenCalledTimes(1)
    expect(request).toHaveBeenCalledWith('/nodes', expect.objectContaining({ method: 'POST', headers: { 'idempotency-key': expect.any(String) } }))
    expect(JSON.parse(request.mock.calls[0]![1].body)).toEqual({ name: 'alpha', hostname: 'a.local', zfs_pool: 'tank', role: 'secondary' })
    expect(wrapper.get('input').element.value).toBe('')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })
  it('loads current values, saves only writable fields and requires confirmation to delete', async () => {
    const request = vi.fn().mockRejectedValueOnce(new Error('Unavailable')).mockResolvedValue(node)
    const wrapper = mount(HostRegistration, { props: { api: { request }, node } })
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe('Unavailable')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/nodes/node-1')
    expect(wrapper.get('input').element.value).toBe(node.name)
    await wrapper.get('input').setValue('beta')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    const put = request.mock.calls[2]![1]
    expect(put.method).toBe('PUT')
    expect(JSON.parse(put.body)).toEqual({ name: 'beta', role: node.role, hostname: node.hostname, zfs_pool: node.zfs_pool, addresses: node.addresses })
    expect(wrapper.text()).toContain('Host settings saved')
    const click = (label: string) => wrapper.findAll('button').find(button => button.text() === label)!.trigger('click')
    await click('Deregister…')
    await click('Cancel')
    expect(request).toHaveBeenCalledTimes(3)
    await click('Deregister…')
    await click('Confirm deregistration')
    await flushPromises()
    expect(request).toHaveBeenLastCalledWith('/nodes/node-1', expect.objectContaining({ method: 'DELETE' }))
    expect(wrapper.emitted('removed')).toHaveLength(1)
  })
  it('signals an expired session', async () => {
    const request = vi.fn().mockRejectedValue(new ApiError('Expired', 401))
    const wrapper = mount(HostRegistration, { props: { api: { request }, node } })
    await flushPromises()
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  })
})
