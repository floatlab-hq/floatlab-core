import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import ActivityInbox from './ActivityInbox.vue'
import { activityProps } from './activity-fixtures'

const meta: Meta<typeof ActivityInbox> = {
  title: '2. Pattern/Activity Inbox', component: ActivityInbox,
  args: { ...activityProps, view: 'alerts' },
}
export default meta
type Story = StoryObj<typeof meta>
export const Default: Story = {}
export const Notifications: Story = { args: { view: 'notifications' } }
export const InspectAlert: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: /Inspect Memory usage/ }))
  },
}
export const ComposeNotification: Story = {
  args: Notifications.args,
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await canvas.findByRole('button', { name: 'Inspect Memory pressure' })
    await userEvent.click(canvas.getByRole('button', { name: 'New notification' }))
  },
}
export const Unavailable: Story = { args: { api: { request: async () => { throw new Error('Activity unavailable') } } } }
