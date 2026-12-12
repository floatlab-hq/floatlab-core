import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import AlertRules from './AlertRules.vue'
import { activityProps } from './activity-fixtures'

const meta: Meta<typeof AlertRules> = {
  title: '2. Pattern/Alert Rules', component: AlertRules,
  args: activityProps,
}
export default meta
type Story = StoryObj<typeof meta>
export const Default: Story = {}
export const BuiltInThresholds: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Edit Service memory' }))
  },
}
export const CustomRule: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Edit High CPU' }))
  },
}
export const Empty: Story = { args: { api: { request: async () => [] } } }
export const Unavailable: Story = { args: { api: { request: async () => { throw new Error('Activity unavailable') } } } }
