import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import { stack } from '../../dashboard/live-fixtures'
import { storageApi, storageLocations, storageNodes } from './stack-fixtures'
import StackStorage from './StackStorage.vue'

const meta: Meta<typeof StackStorage> = {
  title: '2. Pattern/Stack Storage', component: StackStorage,
  args: { stack, nodes: storageNodes, api: storageApi },
  argTypes: { onChanged: { action: 'changed' }, onUnauthorized: { action: 'unauthorized' } },
}
export default meta
type Story = StoryObj<typeof meta>
export const AllLocations: Story = {}
export const BackupInventory: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Backup · lab-beta' }))
  },
}
export const Partial: Story = {
  args: { api: { ...storageApi, request: async (path, init) => path.endsWith('/usage')
    ? storageLocations.map((row, index) => index === 1 ? { ...row, retained: true } : index === 2
      ? { ...row, current_bytes: undefined, snapshot_bytes: undefined, datasets: [], error: 'Could not read usage from the backup host.' } : row)
    : storageApi.request(path, init) } },
}
export const Unavailable: Story = { args: { api: { request: async () => { throw new Error('Primary host unavailable.') } } } }
