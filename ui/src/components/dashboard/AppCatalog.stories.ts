import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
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
    ] : path.endsWith('/network') ? { requires_network: true, pools: [{ name: 'LAN', start_ip: '192.0.2.20', end_ip: '192.0.2.50' }] } : { status: 'pending', operation_id: 'catalog-install', stack_id: 'db' },
  },
  argTypes: { onAccepted: { action: 'accepted' }, onClose: { action: 'close' } },
}
export default meta

export const Ready: StoryObj<typeof meta> = {}
export const PrivateOnly: StoryObj<typeof meta> = {
  args: { request: async path => path === '/app-catalog' ? [{ id: 'worker', title: 'Worker' }] : { requires_network: false, pools: [] } },
}
export const ExternalIP: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('checkbox', { name: 'External IP' }))
  },
}
export const NoAvailableAddresses: StoryObj<typeof meta> = {
  play: ExternalIP.play,
  args: { request: async path => path === '/app-catalog' ? [{ id: 'mysql', title: 'MySQL' }] : { requires_network: true, pools: [] } },
}
export const Unavailable: StoryObj<typeof meta> = {
  args: { request: async () => { throw new Error('FloatLab app catalog is unavailable') } },
}
