import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import UiCheckbox from './UiCheckbox.vue'

it('emits native checkbox changes as booleans', async () => {
  const wrapper = mount(UiCheckbox, { props: { modelValue: false } })
  await wrapper.get('input').setValue(true)
  expect(wrapper.emitted('update:modelValue')).toEqual([[true]])
})
