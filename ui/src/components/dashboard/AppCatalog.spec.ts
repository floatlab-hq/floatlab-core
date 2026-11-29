import { flushPromises, mount } from '@vue/test-utils'
import { ApiError } from '@floatlab/client'
import { describe, expect, it, vi } from 'vitest'
import { node } from '../../dashboard/live-fixtures'
import AppCatalog from './AppCatalog.vue'

describe('App catalog', () => {
  it('installs a catalog app on the selected node and blocks duplicate submissions', async () => {
    let accept: (value: unknown) => void = () => {}
    const request = vi.fn()
      .mockResolvedValueOnce([{ id: 'pingvin-share' }, { id: 'another-app' }])
      .mockImplementationOnce(() => new Promise(resolve => { accept = resolve }))
    const target = { ...node, id: 'node-2', name: 'lab-beta' }
    const wrapper = mount(AppCatalog, { props: { request, nodes: [node, target, { ...node, id: 'node-offline', status: 'offline' }] } })
    expect(wrapper.get('[role="status"]').text()).toContain('Loading')
    await flushPromises()
    expect(wrapper.get('#catalog-name').element).toHaveProperty('value', 'pingvin-share')
    expect(wrapper.get('#catalog-node').findAll('option').map(option => option.attributes('value'))).toEqual(['', node.id, target.id])
    await wrapper.get('#catalog-app').setValue('another-app')
    expect(wrapper.get('#catalog-name').element).toHaveProperty('value', 'another-app')
    await wrapper.get('#catalog-name').setValue(' My app ')
    await wrapper.get('#catalog-node').setValue(target.id)
    await wrapper.get('form').trigger('submit')
    await wrapper.get('form').trigger('submit')
    expect(request).toHaveBeenCalledTimes(2)
    expect(request).toHaveBeenLastCalledWith('/app-catalog/another-app/node-2/start', {
      method: 'POST', headers: { 'Idempotency-Key': expect.any(String) }, body: '{"name":"My app"}',
    })
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    accept({ image_warnings: 'Image warning' })
    await flushPromises()
    expect(wrapper.emitted('accepted')).toEqual([['My app', 'Image warning']])
    wrapper.unmount()
  })

  it('retries loading and disables install when no node is available', async () => {
    const request = vi.fn().mockRejectedValueOnce(new Error('Catalog unavailable')).mockResolvedValueOnce([])
      .mockResolvedValueOnce([{ id: 'pingvin-share' }])
    const wrapper = mount(AppCatalog, { props: { request, nodes: [] } })
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('Catalog unavailable')
    await wrapper.get('[role="alert"] + button').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toContain('no apps available')
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    wrapper.unmount()
    const second = mount(AppCatalog, { props: { request, nodes: [] } })
    await flushPromises()
    expect(second.get('[role="status"]').text()).toContain('available node')
    expect(second.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    second.unmount()
  })

  it('reuses the install key after an ambiguous transport error', async () => {
    const request = vi.fn().mockResolvedValueOnce([{ id: 'pingvin-share' }])
      .mockRejectedValueOnce(new ApiError('Connection lost', 0))
      .mockRejectedValueOnce(new ApiError('Session expired', 401))
    const wrapper = mount(AppCatalog, { props: { request, nodes: [node] } })
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('Connection lost')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(request.mock.calls[1]).toEqual(request.mock.calls[2])
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
    wrapper.unmount()
  })
})
