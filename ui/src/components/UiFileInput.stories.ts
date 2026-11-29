import type { Meta, StoryObj } from '@storybook/vue3-vite'
import UiFileInput from './UiFileInput.vue'
const meta: Meta<typeof UiFileInput> = { title: '1. Primitive/File Input', component: UiFileInput, args: { accept: '.tar.gz,.tar.bz2,.tar.zst' }, render: args => ({ components: { UiFileInput }, setup: () => ({ args }), template: '<UiFileInput v-bind="args" aria-label="Stack archive" />' }) }
export default meta
export const Default: StoryObj<typeof meta> = {}
export const Disabled: StoryObj<typeof meta> = { args: { disabled: true } }
