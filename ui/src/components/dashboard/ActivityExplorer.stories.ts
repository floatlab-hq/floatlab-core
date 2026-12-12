import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import ActivityExplorer from './ActivityExplorer.vue'
import { activityProps } from './activity-fixtures'

const meta: Meta<typeof ActivityExplorer> = {
  title: '2. Pattern/Activity Explorer', component: ActivityExplorer,
  args: { api: activityProps.api, stacks: activityProps.stacks, view: 'audit' },
}
export default meta
type Story = StoryObj<typeof meta>
export const Default: Story = {}
export const Metrics: Story = {
  args: { view: 'metrics' },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.type(canvas.getByRole('textbox', { name: 'MetricsQL query' }), 'node_memory_MemAvailable_bytes')
    await userEvent.click(canvas.getByRole('button', { name: 'Query metrics' }))
  },
}
export const Search: Story = { args: { view: 'logs' } }
export const Events: Story = { args: { view: 'events' } }
export const Unavailable: Story = { args: { api: { request: async () => { throw new Error('Activity unavailable') } } } }
