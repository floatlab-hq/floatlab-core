import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import LoginForm from './LoginForm.vue'
const args = { error: '' }
const meta: Meta<typeof LoginForm> = { title: '2. Pattern/Login', component: LoginForm, args, render: args => ({ components: { LoginForm }, setup: () => ({ args }), template: '<LoginForm v-bind="args" />' }) }
export default meta
export const Default: StoryObj<typeof meta> = {}
export const RecoveryCode: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('checkbox', { name: 'Use a recovery code' }))
  },
}
export const SigningIn: StoryObj<typeof meta> = { args: { busy: true } }
export const Rejected: StoryObj<typeof meta> = { args: { error: 'Invalid credentials' } }
