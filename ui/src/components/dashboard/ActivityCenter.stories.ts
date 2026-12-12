import type { Meta, StoryObj } from '@storybook/vue3-vite'
import ActivityCenter from './ActivityCenter.vue'
import { activityProps } from './activity-fixtures'

const meta: Meta<typeof ActivityCenter> = {
  title: '2. Pattern/Activity Center', component: ActivityCenter,
  args: activityProps,
}
export default meta
type Story = StoryObj<typeof meta>
export const Default: Story = {}
export const Rules: Story = { args: { initialTab: 'rules' } }
export const Logs: Story = { args: { initialTab: 'logs' } }
export const Unavailable: Story = { args: { api: { request: async () => { throw new Error('Activity unavailable') } } } }
