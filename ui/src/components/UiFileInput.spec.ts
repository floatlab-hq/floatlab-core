import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import UiFileInput from './UiFileInput.vue'
it('provides a labelled file chooser and emits the selected file or clearing', async () => {
  const wrapper = mount(UiFileInput, { props: { accept: '.tar.gz', required: true }, attrs: { 'aria-label': 'Archive' } })
  const input = wrapper.get('input')
  expect(input.attributes()).toMatchObject({ accept: '.tar.gz', required: '', 'aria-label': 'Archive' })
  const file = new File(['archive'], 'app.tar.gz')
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
  expect(wrapper.emitted('change')?.[0]).toEqual([file])
  Object.defineProperty(input.element, 'files', { value: [] })
  await input.trigger('change')
  expect(wrapper.emitted('change')?.[1]).toEqual([undefined])
  await wrapper.setProps({ disabled: true })
  expect((input.element as HTMLInputElement).disabled).toBe(true)
})
