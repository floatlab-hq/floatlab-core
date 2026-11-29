import type { Meta, StoryObj } from '@storybook/vue3-vite'
import AppCatalog from './AppCatalog.vue'
import { node } from '../../dashboard/live-fixtures'

const meta: Meta<typeof AppCatalog> = {
  title: '2. Pattern/App Catalog',
  component: AppCatalog,
  args: {
    nodes: [node, { ...node, id: 'node-2', name: 'lab-beta' }],
    request: async (path) => path === '/app-catalog' ? [{ id: 'pingvin-share' }] : { status: 'pending' },
  },
  argTypes: { onAccepted: { action: 'accepted' }, onClose: { action: 'close' } },
}
export default meta

export const Ready: StoryObj<typeof meta> = {}
export const Unavailable: StoryObj<typeof meta> = {
  args: { request: async () => { throw new Error('FloatLab app catalog is unavailable') } },
}
