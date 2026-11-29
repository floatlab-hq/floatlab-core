import type { Meta, StoryObj } from '@storybook/vue3-vite'
import UiCheckbox from './UiCheckbox.vue'

const meta = {
  title: '1. Primitive/Checkbox', component: UiCheckbox,
  render: args => ({ components: { UiCheckbox }, setup: () => ({ args }), template: '<label><UiCheckbox v-bind="args" /> Select node</label>' }),
} satisfies Meta<typeof UiCheckbox>
export default meta
export const Unchecked: StoryObj<typeof meta> = {}
export const Checked: StoryObj<typeof meta> = { args: { modelValue: true } }
