import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import AlertIntake from './AlertIntake.vue'
import { activityProps } from './activity-fixtures'

const meta: Meta<typeof AlertIntake> = { title: '2. Pattern/Alert Intake', component: AlertIntake, args: activityProps }
export default meta
type Story = StoryObj<typeof meta>
export const AppRules: Story = {}
export const MetricsWebhook: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.selectOptions(within(canvasElement).getByRole('combobox', { name: 'Source' }), 'metrics')
  },
}
const selectApp: Story['play'] = async ({ canvasElement }) => {
  await userEvent.selectOptions(within(canvasElement).getByRole('combobox', { name: 'App' }), activityProps.stacks[0].id)
}
export const NoRules: Story = { args: { api: { request: async () => ({ rows: null }) } }, play: selectApp }
export const Restricted: Story = { args: { api: { request: async () => { throw new Error('Access restricted') } } }, play: selectApp }
