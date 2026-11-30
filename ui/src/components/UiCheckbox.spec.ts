import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import UiCheckbox from './UiCheckbox.vue'
describe('Checkbox', () => {
  it('supports native selection, mixed state and an accessible label', async () => {
    const wrapper = mount(UiCheckbox, { props: { modelValue: false, label: 'Select app' } })
    await wrapper.setValue(true)
    expect(wrapper.emitted('update:modelValue')).toEqual([[true]])
    await wrapper.setProps({ modelValue: true, indeterminate: true, disabled: true })
    expect((wrapper.element as HTMLInputElement).checked).toBe(true)
    expect((wrapper.element as HTMLInputElement).indeterminate).toBe(true)
    expect(wrapper.attributes('disabled')).toBeDefined()
    expect(wrapper.attributes('aria-label')).toBe('Select app')
  })
})
