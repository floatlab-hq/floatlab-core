import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import ContainerConsole from './ContainerConsole.vue'
import { interactiveFixtureApi, node, stack } from '../../dashboard/live-fixtures'

const meta: Meta<typeof ContainerConsole> = {
  title: '2. Pattern/Container Console', component: ContainerConsole,
  args: {
    api: interactiveFixtureApi([stack]),
    container: { id: 'web-1', service: 'web', name: 'web-1', stack_id: stack.id, node_id: node.id, image: 'nginx', status: 'running' },
  },
  argTypes: { onClose: { action: 'close' } },
}
export default meta
export const Command: StoryObj<typeof meta> = {}
export const ConnectionFailure: StoryObj<typeof meta> = {
  args: { api: {
    execContainer: async () => ({ exit_code: 1, stderr: 'File unavailable', stdout: '' }),
    openTerminal: () => { throw new Error('Terminal unavailable in the preview.') },
  } },
}
export const CustomTerminal: StoryObj<typeof meta> = {
  args: ConnectionFailure.args,
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.type(canvas.getByLabelText('Executable'), '/bin/bash')
    await userEvent.click(canvas.getByText('Add argument'))
    await userEvent.type(canvas.getByLabelText('Argument 1'), '-i')
    await userEvent.click(canvas.getByRole('checkbox'))
  },
}
