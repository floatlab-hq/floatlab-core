import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { node } from '../../dashboard/live-fixtures'
import HostRegistration from './HostRegistration.vue'

const meta: Meta<typeof HostRegistration> = {
  title: '2. Pattern/Host Registration', component: HostRegistration,
  args: { api: { request: async () => node } },
}
export default meta
export const Register: StoryObj<typeof meta> = {}
export const Settings: StoryObj<typeof meta> = { args: { node } }
export const Unavailable: StoryObj<typeof meta> = { args: { node, api: { request: async () => { throw new Error('Host unavailable') } } } }
