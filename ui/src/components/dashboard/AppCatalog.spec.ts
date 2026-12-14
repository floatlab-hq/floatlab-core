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
      .mockResolvedValueOnce({ requires_network: false, pools: [] })
      .mockResolvedValueOnce({ requires_network: false, pools: [] })
      .mockResolvedValueOnce({ requires_network: false, pools: [] })
      .mockImplementationOnce(() => new Promise(resolve => { accept = resolve }))
    const target = { ...node, id: 'node-2', name: 'lab-beta' }
    const wrapper = mount(AppCatalog, { props: { request, nodes: [node, target, { ...node, id: 'node-offline', status: 'offline' }] } })
    expect(wrapper.get('[role="status"]').text()).toContain('Loading')
    await flushPromises()
    expect(wrapper.get('#catalog-name').element).toHaveProperty('value', 'pingvin-share')
    expect(wrapper.get('#catalog-node').findAll('option').map(option => option.attributes('value'))).toEqual(['', node.id, target.id])
    await wrapper.get('.catalog-result:not([aria-pressed="true"])').trigger('click')
    expect(wrapper.get('#catalog-name').element).toHaveProperty('value', 'another-app')
    await wrapper.get('#catalog-name').setValue(' My app ')
    await wrapper.get('#catalog-node').setValue(target.id)
    await flushPromises()
    expect(wrapper.find('#catalog-pool').exists()).toBe(false)
    await wrapper.get('form').trigger('submit')
    await wrapper.get('form').trigger('submit')
    expect(request).toHaveBeenCalledTimes(5)
    expect(request).toHaveBeenLastCalledWith('/app-catalog/another-app/node-2/start', {
      method: 'POST', headers: { 'Idempotency-Key': expect.any(String) }, body: '{"name":"My app"}',
    })
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    accept({ image_warnings: 'Image warning', operation_id: 'install', stack_id: 'app' })
    await flushPromises()
    expect(wrapper.emitted('accepted')).toEqual([['My app', 'Image warning', 'install', 'app']])
    wrapper.unmount()
  })

  it('searches metadata and IDs, shows app icons and descriptions, and retains the edited install name', async () => {
    const icon = 'https://cdn.jsdelivr.net/gh/example/apps@revision/Apps/Example/icon.svg'
    const request = vi.fn().mockResolvedValueOnce([
      { id: 'pingvin-share', title: 'Pingvin Share', tagline: 'Share files', description: 'Create protected download links.', category: 'Productivity', icon },
      { id: 'no-metadata' },
    ]).mockResolvedValue({ requires_network: false, pools: [] })
    const wrapper = mount(AppCatalog, { props: { request, nodes: [node] } })
    await flushPromises()
    expect(wrapper.get('.catalog-result img').attributes('src')).toBe(icon)
    expect(wrapper.get('form').text()).toContain('Create protected download links.')
    expect(wrapper.get('.catalog-result').text()).toContain('Share files')
    await wrapper.get('.catalog-result img').trigger('error')
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.get('.catalog-result svg').attributes('aria-hidden')).toBe('true')
    await wrapper.get('#catalog-name').setValue('my-share')
    const search = wrapper.get('#catalog-search')
    for (const query of ['PINGVIN share', 'productivity protected', 'share files', 'pingvin-share']) {
      await search.setValue(query)
      expect(wrapper.findAll('.catalog-result').map(entry => entry.text())).toEqual(['Pingvin ShareShare files'])
    }
    await search.setValue('no-metadata')
    expect(wrapper.get('.catalog-result').text()).toBe('no-metadata')
    expect(wrapper.find('form').exists()).toBe(false)
    await search.setValue('missing')
    expect(wrapper.get('[role="status"]').text()).toBe('No apps match your search.')
    await search.setValue('')
    expect(wrapper.findAll('.catalog-result')).toHaveLength(2)
    expect(wrapper.get('#catalog-name').element).toHaveProperty('value', 'my-share')
    expect(request).toHaveBeenCalledTimes(2)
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

  it('checks the new host, ignores stale responses and retries without losing the draft', async () => {
    let stale!: (result: unknown) => void
    const pools = [{ name: 'db', start_ip: '192.0.2.2', end_ip: '192.0.2.4' }]
    const request = vi.fn().mockResolvedValueOnce([{ id: 'mysql' }])
      .mockImplementationOnce(() => new Promise(resolve => { stale = resolve }))
      .mockRejectedValueOnce(new Error('Host offline'))
      .mockResolvedValueOnce({ requires_network: true, pools: [] })
      .mockResolvedValueOnce({ requires_network: true, pools, default_pool: 'db' })
      .mockRejectedValueOnce(new ApiError('Session expired', 401))
    const wrapper = mount(AppCatalog, { props: { request, nodes: [node, { ...node, id: 'beta', name: 'Beta' }] } })
    await flushPromises()
    await wrapper.get('#catalog-name').setValue('my-db')
    await wrapper.get('#catalog-node').setValue('beta')
    await flushPromises()
    stale({ requires_network: false, pools: [] })
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('Host offline')
    const retry = async () => { await wrapper.get('form button[type="button"]').trigger('click'); await flushPromises() }
    await retry()
    expect(wrapper.get('[role="alert"]').text()).toContain('No addresses')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await retry()
    expect(wrapper.get('#catalog-name').element).toHaveProperty('value', 'my-db')
    expect(wrapper.get('#catalog-pool').element).toHaveProperty('value', 'db')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
    await retry()
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
    wrapper.unmount()
  })

  it('reuses the install key after an ambiguous transport error', async () => {
    const request = vi.fn().mockResolvedValueOnce([{ id: 'pingvin-share' }])
      .mockResolvedValueOnce({ requires_network: false, pools: [] })
      .mockRejectedValueOnce(new ApiError('Connection lost', 0))
      .mockRejectedValueOnce(new ApiError('Session expired', 401))
    const wrapper = mount(AppCatalog, { props: { request, nodes: [node] } })
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('Connection lost')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(request.mock.calls[2]).toEqual(request.mock.calls[3])
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
    wrapper.unmount()
  })
})
