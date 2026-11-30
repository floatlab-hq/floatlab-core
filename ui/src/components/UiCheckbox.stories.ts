import type { Meta, StoryObj } from '@storybook/vue3-vite'
import UiCheckbox from './UiCheckbox.vue'
const meta: Meta<typeof UiCheckbox> = { title: '1. Primitive/Checkbox', component: UiCheckbox, args: { modelValue: false, label: 'Select app' } }
export default meta
export const Default: StoryObj<typeof meta> = {}
export const Checked: StoryObj<typeof meta> = { args: { modelValue: true } }
export const Mixed: StoryObj<typeof meta> = { args: { indeterminate: true } }
export const Disabled: StoryObj<typeof meta> = { args: { disabled: true } }
