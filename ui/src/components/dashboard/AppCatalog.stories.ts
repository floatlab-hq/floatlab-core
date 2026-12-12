import type { Meta, StoryObj } from '@storybook/vue3-vite'
import AppCatalog from './AppCatalog.vue'
import { node } from '../../dashboard/live-fixtures'

const meta: Meta<typeof AppCatalog> = {
  title: '2. Pattern/App Catalog',
  component: AppCatalog,
  args: {
    nodes: [node, { ...node, id: 'node-2', name: 'lab-beta' }],
    request: async (path) => path === '/app-catalog' ? [
      { id: 'pingvin-share', title: 'Pingvin Share', tagline: 'Self-hosted file sharing', description: 'Share files with expiring links and password protection.', category: 'Productivity', icon: 'https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@07178f6d2c2797bd93e4260ba72f3ee972b1041e/Apps/Pingvin-Share/icon.svg' },
      { id: 'actualbudget', title: 'Actual Budget', tagline: 'Private envelope budgeting', description: 'Track spending and manage a household budget.', category: 'Finance', icon: 'https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@07178f6d2c2797bd93e4260ba72f3ee972b1041e/Apps/ActualBudget/icon.svg' },
      { id: 'legacy-app' },
    ] : { status: 'pending', operation_id: 'catalog-install' },
  },
  argTypes: { onAccepted: { action: 'accepted' }, onClose: { action: 'close' } },
}
export default meta

export const Ready: StoryObj<typeof meta> = {}
export const Unavailable: StoryObj<typeof meta> = {
  args: { request: async () => { throw new Error('FloatLab app catalog is unavailable') } },
}
