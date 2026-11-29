import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { applyTextChanges, composeActions, type TextChange } from '../compose/actions'
import type { mountComposeEditor } from '../compose/monaco'
import ComposeEditor from './ComposeEditor.vue'

const mocked = vi.hoisted(() => ({ mount: vi.fn(), focus: vi.fn(), dispose: vi.fn(), setSource: vi.fn(), setDisabled: vi.fn(), edit: vi.fn() }))
vi.mock('../compose/monaco', () => ({ mountComposeEditor: mocked.mount }))

type Options = Parameters<typeof mountComposeEditor>[1]
let options: Options
const modelValue = 'services:\n  app:\n    image: alpine # comment\n    volumes:\n      - data:/app # mount comment\nvolumes:\n  data: {}\n'

beforeEach(() => {
  vi.stubGlobal('Worker', class Worker {})
  vi.clearAllMocks()
  mocked.mount.mockImplementation((_, config: Options) => {
    options = config
    mocked.edit.mockImplementation((changes: TextChange[]) => options.onChange(applyTextChanges(modelValue, changes)))
    return mocked
  })
})
afterEach(() => vi.unstubAllGlobals())

describe('Compose editor', () => {
  it('synchronizes model, diagnostics, editability and lifetime', async () => {
    const wrapper = mount(ComposeEditor, { props: { modelValue, autofocus: true }, global: { stubs: { teleport: true } } })
    await flushPromises()
    expect(mocked.focus).toHaveBeenCalledOnce()
    options.onChange('services: [')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['services: ['])
    options.onDiagnostics([{ severity: 1, message: 'Invalid YAML', range: { start: { line: 0, character: 0 }, end: { line: 0, character: 1 } } }])
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toBe('Line 1: Invalid YAML')
    expect(wrapper.emitted('validity')?.at(-1)).toEqual([false])
    options.onDiagnostics([])
    expect(wrapper.emitted('validity')?.at(-1)).toEqual([true])
    await wrapper.setProps({ disabled: true, modelValue: 'services: {}' })
    expect(mocked.setDisabled).toHaveBeenCalledWith(true)
    expect(mocked.setSource).toHaveBeenCalledWith('services: {}')
    wrapper.unmount()
    expect(mocked.dispose).toHaveBeenCalledOnce()
  })

  it('applies a volume action as one editor operation and retains neighboring YAML', async () => {
    const wrapper = mount(ComposeEditor, { props: { modelValue }, attachTo: document.body })
    await flushPromises()
    const dialog = document.querySelector('dialog')!
    dialog.showModal = vi.fn()
    dialog.close = vi.fn()
    options.onAction(composeActions(modelValue).find(action => action.field === 'volumes')!)
    await flushPromises()
    expect(dialog.showModal).toHaveBeenCalledOnce()
    const settings = new DOMWrapper(dialog)
    await settings.get('input[placeholder="32K (default)"]').setValue('64K')
    await settings.get('form').trigger('submit')
    expect(mocked.edit).toHaveBeenCalledOnce()
    expect(wrapper.emitted('update:modelValue')?.at(-1)?.[0]).toContain('x-fl-recordsize: "64K"} # mount comment')
    expect(dialog.close).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it.each([
    { field: 'environment', input: 'input[autocomplete="off"]', value: 'MODE', result: 'MODE:' },
    { field: 'ports', input: 'input[inputmode="numeric"]', value: '8080', result: 'target: 8080' },
  ])('validates and applies the $field form as one edit', async ({ field, input, value, result }) => {
    const wrapper = mount(ComposeEditor, { props: { modelValue }, attachTo: document.body })
    await flushPromises()
    const dialog = document.querySelector('dialog')!
    dialog.showModal = vi.fn()
    dialog.close = vi.fn()
    options.onAction(composeActions(modelValue).find(action => action.field === field)!)
    await flushPromises()
    const settings = new DOMWrapper(dialog)
    await settings.get('form').trigger('submit')
    expect(settings.get('[role="alert"]').text()).toBeTruthy()
    expect(mocked.edit).not.toHaveBeenCalled()
    await settings.findAll(input)[0]!.setValue(value)
    await settings.get('form').trigger('submit')
    expect(mocked.edit).toHaveBeenCalledOnce()
    expect(wrapper.emitted('update:modelValue')?.at(-1)?.[0]).toContain(result)
    wrapper.unmount()
  })

  it('keeps newer source when a settings dialog is stale', async () => {
    const wrapper = mount(ComposeEditor, { props: { modelValue }, attachTo: document.body })
    await flushPromises()
    const dialog = document.querySelector('dialog')!
    dialog.showModal = vi.fn()
    options.onAction(composeActions(modelValue).find(action => action.field === 'environment')!)
    await flushPromises()
    await wrapper.setProps({ modelValue: modelValue.replace('alpine', 'debian') })
    const settings = new DOMWrapper(dialog)
    await settings.get('form').trigger('submit')
    expect(settings.get('[role="alert"]').text()).toContain('Compose changed')
    expect(mocked.edit).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('preserves editable YAML and local syntax validation when browser workers are unavailable', async () => {
    vi.stubGlobal('Worker', undefined)
    const wrapper = mount(ComposeEditor, { props: { modelValue, autofocus: true }, global: { stubs: { teleport: true } } })
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toContain('Live Compose validation is unavailable')
    await wrapper.get('textarea').setValue('services: [')
    expect(wrapper.emitted('validity')?.at(-1)).toEqual([false])
    await wrapper.get('textarea').setValue('services: {}')
    expect(wrapper.emitted('validity')?.at(-1)).toEqual([true])
    wrapper.unmount()
  })

  it('passes native keyboard handlers and labels through to the editor root', async () => {
    const onKeydown = vi.fn()
    const wrapper = mount(ComposeEditor, { props: { modelValue }, attrs: { id: 'draft-source', onKeydown }, global: { stubs: { teleport: true } } })
    await wrapper.get('#draft-source').trigger('keydown', { key: 'Escape' })
    expect(onKeydown).toHaveBeenCalledWith(expect.objectContaining({ key: 'Escape' }))
    wrapper.unmount()
  })
})
