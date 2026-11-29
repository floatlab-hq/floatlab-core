import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@floatlab/client'
import { interactiveFixtureApi, node, stack } from '../../dashboard/live-fixtures'
import CreateApp from './CreateApp.vue'

vi.mock('../ComposeEditor.vue', () => ({ default: {
  props: ['modelValue', 'disabled'], emits: ['update:modelValue', 'validity'],
  template: '<textarea aria-label="Compose YAML" :value="modelValue" :disabled="disabled" @input="$emit(\'update:modelValue\', $event.target.value); $emit(\'validity\', true)" />',
} }))

enableAutoUnmount(afterEach)
afterEach(() => vi.useRealTimers())
const beta = { ...node, id: 'node-2', name: 'lab-beta' }
const source = 'name: web\nservices: {web: {image: nginx}}\nx-fl-stack: {nodes: {lab-alpha: {type: primary}}}\n'

describe('Create app', () => {
  it('opens the editor and accepts placement in pasted YAML, syncs the name, and validates before creating stopped', async () => {
    const api = interactiveFixtureApi([])
    const validate = vi.spyOn(api, 'validateCompose')
    const create = vi.spyOn(api, 'createStack')
    const start = vi.spyOn(api, 'startStack')
    const wrapper = mount(CreateApp, { props: { api, nodes: [node, beta] } })
    const submit = wrapper.get('button.primary')
    expect(submit.attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    await wrapper.get('[aria-label="Compose YAML"]').setValue(source)
    expect((wrapper.get('#create-app-name').element as HTMLInputElement).value).toBe('web')
    expect(wrapper.get('[aria-label="Primary"]').text()).toContain(node.name)
    await wrapper.get('#create-app-name').setValue('My_App')
    expect(submit.attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="alert"]').text()).toContain('lowercase')
    await wrapper.get('#create-app-name').setValue('web-renamed')
    await submit.trigger('click')
    await flushPromises()
    const expected = { name: 'web-renamed', compose_file: source.replace('name: web', 'name: web-renamed'), deployment: true }
    expect(validate).toHaveBeenCalledWith(expected)
    expect(create).toHaveBeenCalledWith(expected, expect.any(String))
    expect(validate.mock.invocationCallOrder[0]).toBeLessThan(create.mock.invocationCallOrder[0]!)
    expect(start).not.toHaveBeenCalled()
    expect(wrapper.emitted('created')).toHaveLength(1)
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('retains a failed draft, retries an ambiguous create with the same key, and waits for provisioning before an explicit start', async () => {
    vi.useFakeTimers()
    const api = interactiveFixtureApi([])
    const create = vi.spyOn(api, 'createStack').mockRejectedValueOnce(new ApiError('Connection lost', 0))
    const get = vi.spyOn(api, 'getStack').mockRejectedValueOnce(new ApiError('Not yet advertised', 404)).mockResolvedValueOnce({ ...stack, state: 'Provisioning' })
    const start = vi.spyOn(api, 'startStack')
    const wrapper = mount(CreateApp, { props: { api, nodes: [node] } })
    await wrapper.get('[aria-label="Compose YAML"]').setValue(source)
    await wrapper.get('[role="switch"]').trigger('click')
    await wrapper.get('button.primary').trigger('click'); await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('Connection lost')
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe(source)
    await wrapper.get('button.primary').trigger('click'); await flushPromises()
    expect(create.mock.calls[1]).toEqual(create.mock.calls[0])
    expect(get).toHaveBeenCalledTimes(1)
    expect(start).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(2_000)
    expect(start).toHaveBeenCalledWith('stack-1', expect.any(String))
    expect(wrapper.emitted('started')).toHaveLength(1)
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('blocks creation after a preflight error', async () => {
    const api = interactiveFixtureApi([])
    vi.spyOn(api, 'validateCompose').mockRejectedValue(new Error('Invalid deployment'))
    const create = vi.spyOn(api, 'createStack')
    const wrapper = mount(CreateApp, { props: { api, nodes: [node] } })
    await wrapper.get('textarea').setValue(source)
    await wrapper.get('button.primary').trigger('click'); await flushPromises()
    expect(create).not.toHaveBeenCalled()
    expect(wrapper.get('[role="alert"]').text()).toBe('Invalid deployment')
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe(source)
  })

  it('traps focus at the modal edges and restores focus when closed', async () => {
    const button = document.createElement('button'); document.body.append(button); button.focus()
    const wrapper = mount(CreateApp, { props: { api: interactiveFixtureApi([]), nodes: [node] }, attachTo: document.body })
    expect(document.activeElement).toBe(wrapper.get('[role="dialog"]').element)
    const input = wrapper.get<HTMLInputElement>('#create-app-name').element
    input.focus()
    await wrapper.get('#create-app-name').trigger('keydown', { key: 'Tab', shiftKey: true })
    expect(document.activeElement?.textContent).toBe('Cancel')
    await wrapper.get('[role="dialog"]').trigger('keydown', { key: 'Escape' })
    await wrapper.get('.palette-backdrop').trigger('mousedown')
    await wrapper.findAll('button').find(control => control.text() === 'Cancel')!.trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(3)
    wrapper.unmount()
    expect(document.activeElement).toBe(button)
    button.remove()
  })

  it('prevents creating without nodes', () => {
    const wrapper = mount(CreateApp, { props: { api: interactiveFixtureApi([]), nodes: [] } })
    expect(wrapper.get('button.primary').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('Register a node')
  })
})
