import { flushPromises, mount } from '@vue/test-utils'
import { ApiError } from '@floatlab/client'
import { describe, expect, it, vi } from 'vitest'
import LabDNSSettings from './LabDNSSettings.vue'

describe('Lab DNS settings', () => {
  it('saves the selected provider and clears the token field', async () => {
    const status = { state: 'checking', message: 'Waiting for the first DNS check.' }
    const save = vi.fn().mockResolvedValue(status)
    const wrapper = mount(LabDNSSettings, { props: { status: { state: 'unconfigured', message: 'Connect DNS' }, save } })
    await wrapper.get('#lab-dns-provider').setValue('digitalocean')
    await wrapper.get('#lab-dns-domain').setValue('example.com')
    await wrapper.get('#lab-dns-hostname').setValue('lab.example.com')
    await wrapper.get('#lab-dns-token').setValue('write-only-token')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit')
    expect(save).not.toHaveBeenCalled()
    await wrapper.get('[role="switch"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(save).toHaveBeenCalledWith({ provider: 'digitalocean', domain: 'example.com', hostname: 'lab.example.com', api_token: 'write-only-token', agree_to_lets_encrypt_terms: true })
    expect(wrapper.emitted('saved')).toEqual([[status]])
    expect((wrapper.get('#lab-dns-token').element as HTMLInputElement).value).toBe('')
  })

  it('links to ready HTTPS, reports errors and handles an expired session', async () => {
    const save = vi.fn().mockRejectedValueOnce(new Error('DNS settings unavailable')).mockRejectedValueOnce(new ApiError('Expired session', 401))
    const wrapper = mount(LabDNSSettings, { props: { status: { state: 'ready', message: 'Ready', domain: 'example.com', hostname: 'lab.example.com', https_url: 'https://lab.example.com:8443' }, save } })
    expect(wrapper.get('a').attributes('href')).toBe('https://lab.example.com:8443')
    expect((wrapper.get('#lab-dns-domain').element as HTMLInputElement).value).toBe('example.com')
    await wrapper.get('#lab-dns-token').setValue('replacement-token')
    await wrapper.get('[role="switch"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('DNS settings unavailable')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
})
