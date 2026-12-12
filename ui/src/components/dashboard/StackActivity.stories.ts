import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { activityApi } from './stack-fixtures'
import { node, stack } from '../../dashboard/live-fixtures'
import StackActivity from './StackActivity.vue'

const meta: Meta<typeof StackActivity> = {
  title: '2. Pattern/Stack Activity', component: StackActivity,
  args: { stack, nodes: [node], api: activityApi },
  argTypes: { onChanged: { action: 'changed' }, onUnauthorized: { action: 'unauthorized' } },
}
export default meta
export const Runtime: StoryObj<typeof meta> = {}
export const FailingOver: StoryObj<typeof meta> = { args: { stack: { ...stack, state: 'FailingOver' } } }
export const Unavailable: StoryObj<typeof meta> = { args: { api: { request: async () => { throw new Error('Host offline') } } } }
