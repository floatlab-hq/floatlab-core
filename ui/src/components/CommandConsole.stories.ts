import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { userEvent, within } from 'storybook/test'
import CommandConsole from './CommandConsole.vue'
import DashboardNavigation from './dashboard/DashboardNavigation.vue'
import { fixtureApi } from '../dashboard/live-fixtures'
const args = { api: fixtureApi() }
const meta: Meta<typeof CommandConsole> = { title: '2. Pattern/Command Console', component: CommandConsole, args, argTypes: { onMutation: { action: 'mutation accepted' } }, render: args => ({ components: { CommandConsole }, setup: () => ({ args }), template: '<CommandConsole v-bind="args" />' }) }
export default meta
export const Default: StoryObj<typeof meta> = {}
export const Inline: StoryObj<typeof meta> = {
  render: args => ({ components: { CommandConsole, DashboardNavigation }, setup: () => ({ args }), template: '<DashboardNavigation><template #command><CommandConsole v-bind="args" inline /></template></DashboardNavigation>' }),
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open command palette' }))
  },
}
export const KeyboardShortcuts: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    const page = within(canvasElement.ownerDocument.body)
    for (const shortcut of ['/', '{Meta>}k{/Meta}', '{Control>}{Shift>}p{/Shift}{/Control}']) {
      within(canvasElement).getByRole('button', { name: 'Open command palette' }).focus()
      await userEvent.keyboard(shortcut)
      await page.findByRole('combobox', { name: 'Command' })
      await userEvent.keyboard('{Escape}')
    }
  },
}
export const ApiModules: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open command palette' }))
    const command = await within(canvasElement.ownerDocument.body).findByRole('combobox', { name: 'Command' })
    await userEvent.type(command, 'api ')
  },
}
export const LabApi: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    const page = within(canvasElement.ownerDocument.body)
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open command palette' }))
    await userEvent.click(await page.findByRole('button', { name: 'Lab API' }))
    await userEvent.selectOptions(await page.findByRole('combobox', { name: 'Lab operation' }), 'joinLab')
  },
}
export const LabApiConfirmation: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    const page = within(canvasElement.ownerDocument.body)
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open command palette' }))
    await userEvent.click(await page.findByRole('button', { name: 'Lab API' }))
    await userEvent.selectOptions(await page.findByRole('combobox', { name: 'Lab operation' }), 'createLabInvitation')
    await userEvent.click(await page.findByRole('button', { name: 'Send request' }))
    await page.findByRole('alertdialog')
  },
}
export const EditCompose: StoryObj<typeof meta> = {
  args: { api: {
    ...fixtureApi(),
    getStackConfig: async () => 'name: plex\nservices:\n  plex:\n    image: linuxserver/plex\n    ports: ["32400:32400"]\nx-fl-stack:\n  nodes:\n    lab-alpha: {type: primary}\n',
  } },
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open command palette' }))
    const page = within(canvasElement.ownerDocument.body)
    await userEvent.type(await page.findByRole('combobox', { name: 'Command' }), 'edit plex{Enter}')
    await page.findByRole('textbox', { name: 'Compose configuration' })
  },
}
export const QuotedResourceName: StoryObj<typeof meta> = {
  args: { api: { ...fixtureApi(), listStacks: async () => (await fixtureApi().listStacks()).slice(0, 1).map(stack => ({ ...stack, name: 'media stack' })) } },
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open command palette' }))
    const command = await within(canvasElement.ownerDocument.body).findByRole('combobox', { name: 'Command' })
    await userEvent.type(command, 'start "media s')
    await userEvent.tab()
  },
}
export const UpdateManagementActions: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open command palette' }))
    const command = await within(canvasElement.ownerDocument.body).findByRole('combobox', { name: 'Command' })
    await userEvent.type(command, 'upd')
    await userEvent.tab()
    await userEvent.tab()
  },
}

export const InlineClosed: StoryObj<typeof meta> = { render: Inline.render }

export const Search: StoryObj<typeof meta> = {
  render: Inline.render,
  args: { destinations: [{ kind: 'app', name: 'Plex', id: 'stack-1' }, { kind: 'host', name: 'Plex host', id: 'node-1' }] },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement)
    await userEvent.click(canvas.getByRole('button', { name: 'Open command palette' }))
    await userEvent.type(await canvas.findByRole('combobox'), 'plex')
  },
}
