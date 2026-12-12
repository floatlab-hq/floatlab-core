import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { failoverTarget, node, stack } from '../../dashboard/live-fixtures'
import NetworkSettings from './NetworkSettings.vue'
import { networkFixture } from './network-fixtures'

const meta: Meta<typeof NetworkSettings> = {
  title: '2. Pattern/Network Settings',
  component: NetworkSettings,
  args: { api: networkFixture(), nodes: [node, failoverTarget], stacks: [stack] },
}
export default meta
export const Interactive: StoryObj<typeof meta> = {}
export const NoHosts: StoryObj<typeof meta> = { args: { api: { ...networkFixture(), listNetworkPools: async () => [] }, nodes: [], stacks: [] } }
export const Unavailable: StoryObj<typeof meta> = {
  args: { api: { ...networkFixture(), listNetworkPools: async () => { throw new Error('Pool store offline') } } },
}
