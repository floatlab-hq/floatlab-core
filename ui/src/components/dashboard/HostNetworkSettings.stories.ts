import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { node } from '../../dashboard/live-fixtures'
import HostNetworkSettings from './HostNetworkSettings.vue'
import { networkFixture } from './network-fixtures'

const meta: Meta<typeof HostNetworkSettings> = {
  title: '2. Pattern/Host Network Settings',
  component: HostNetworkSettings,
  args: { api: networkFixture(), node },
}
export default meta
export const Interactive: StoryObj<typeof meta> = {}
export const AwaitingConfirmation: StoryObj<typeof meta> = { args: { api: networkFixture(true) } }
export const Disconnected: StoryObj<typeof meta> = {
  args: { api: { ...networkFixture(), getHostNetwork: async () => { throw new Error('Host disconnected') } } },
}
