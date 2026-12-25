import { computed, nextTick, ref } from 'vue'
import { userEvent, within } from 'storybook/test'
import HostDetail from './HostDetail.vue'
import WorkloadDetail from './WorkloadDetail.vue'
import { interactiveFixtureApi, stack } from '../../dashboard/live-fixtures'
import UiButton from '../UiButton.vue'
import DetailPanel from '../DetailPanel.vue'
import LabEventLog from './LabEventLog.vue'
import type { Meta, StoryObj } from '@storybook/vue3-vite'
import LabDashboard from './LabDashboard.vue'
import { events } from '../../dashboard/fixtures'

import { designHosts as hosts, designApps as apps } from '../../dashboard/node-dashboard-fixtures'

const meta: Meta<typeof LabDashboard> = {
  title: '2. Pattern/Lab Dashboard', component: LabDashboard,
  args: { hosts, apps, events, labName: 'lab.cavs.seufert.co' },
  argTypes: { live: { description: 'Show lab, system, network and activity actions in the settings menu.' }, onAction: { action: 'action' } },
  parameters: { layout: 'fullscreen' },
  render: (args) => ({
    components: { LabDashboard, HostDetail, WorkloadDetail, DetailPanel, LabEventLog, UiButton },
    setup() {
      const previewApps = ref(args.apps.map(app => ({ ...app })))
      const destination = ref('')
      const panel = ref('')
      const selectedId = ref('')
      const initialTab = ref('containers')
      let origin: HTMLElement | undefined
      const previewStacks = args.apps.map(app => ({ ...stack, id: app.id, name: app.name, primary_node: app.hostId ?? args.hosts.find(host => host.name === app.host)?.id ?? '', state: app.state === 'Running' ? 'RunningPrimary' as const : 'Idle' as const, compose_file: `services:\n  web:\n    image: nginx:alpine\n    ports: ["${app.ports?.[0] ?? '8080'}:80"]\n` }))
      const api = interactiveFixtureApi(previewStacks)
      const selectedApp = computed(() => previewApps.value.find(app => app.id === selectedId.value))
      const selectedHost = computed(() => args.hosts.find(host => host.id === selectedId.value))
      const selectedStack = computed(() => previewStacks.find(stack => stack.id === selectedId.value))
      function action(name: string, id?: string) {
        args.onAction?.(name, id)
        if (name === 'overview') { void close(); return }
        if (['host-inspect', 'host-tools'].includes(name) && id) panel.value = 'host'
        else if (['app-open', 'app-logs'].includes(name) && id) { panel.value = 'app'; initialTab.value = name === 'app-logs' ? 'logs' : 'containers' }
        else if (name === 'events') panel.value = 'events'
        else return
        origin = document.activeElement instanceof HTMLElement ? document.activeElement : undefined
        selectedId.value = id ?? ''
      }
      async function bulk(action: string, ids: string[]) {
        for (const id of ids) {
          if (action === 'stop') await api.stopStack(id)
          else await api.startStack(id)
        }
        const stacks = await api.listStacks()
        previewApps.value = previewApps.value.map(app => ({ ...app, state: stacks.find(stack => stack.id === app.id)?.state === 'Idle' ? 'Stopped' : 'Running' }))
      }
      function move(id: string, hostId: string) { selectedId.value = id; destination.value = hostId; panel.value = 'move' }
      function confirmMove() {
        const host = args.hosts.find(host => host.id === destination.value)!
        previewApps.value = previewApps.value.map(app => app.id === selectedId.value ? { ...app, hostId: host.id, host: host.name } : app)
        panel.value = ''
      }
      async function close() { panel.value = ''; await nextTick(); origin?.focus({ preventScroll: true }) }
      return { args, previewApps, destination, bulk, move, confirmMove, panel, selectedId, selectedHost, selectedApp, selectedStack, api, action, close, initialTab }
    },
    template: `<LabDashboard v-bind="args" :apps="previewApps" :selected-host="panel === 'host' ? selectedId : ''" :selected-app="panel === 'app' || panel === 'move' ? selectedId : ''" @bulk="bulk" @move="move" :detail-open="Boolean(panel)" :events-open="panel === 'events'" @action="action"><template #detail><HostDetail v-if="panel === 'host' && selectedHost" :key="selectedHost.id" :host="selectedHost" :apps="previewApps" @close="close" @action="action" /><WorkloadDetail v-if="panel === 'app' && selectedStack" :key="selectedStack.id" :app="selectedApp" :stack="selectedStack" :api="api" :initial-tab="initialTab" @close="close" @action="name => action('app-' + name, selectedApp?.id)" /><DetailPanel v-if="panel === 'move'" title="Move app" @close="close"><p>Move {{ selectedApp?.name }} to {{ args.hosts.find(host => host.id === destination)?.name }}?</p><UiButton @click="confirmMove">Move app</UiButton></DetailPanel><DetailPanel v-if="panel === 'events'" title="Recent lab events" @close="close"><LabEventLog :events="args.events" readonly /></DetailPanel></template></LabDashboard>`,
  }),
}
export default meta
export const Default: StoryObj<typeof meta> = {}
export const AppDetailOpen: StoryObj<typeof meta> = { play: async ({ canvasElement }) => { await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Open grafana' })) } }
export const HostDetailOpen: StoryObj<typeof meta> = { play: async ({ canvasElement }) => { await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Inspect cavs-main-styled' })) } }
export const Connected: StoryObj<typeof meta> = { args: { live: true, labName: 'My lab' }, parameters: { docs: { description: { story: 'The Add app button opens the app chooser in the live dashboard.' } } } }
export const Empty: StoryObj<typeof meta> = { args: { live: true, labName: 'My lab', hosts: [], apps: [], events: [] } }

export const EventsStacking: StoryObj<typeof meta> = {
  render: (args) => ({
    components: { LabDashboard, UiButton, DetailPanel, LabEventLog },
    setup() {
      const recent = ref([...events])
      const open = ref(false)
      function addError() {
        recent.value = [{ id: `demo-${recent.value.length}`, tone: 'error', time: 'Just now', host: 'lab-alpha', source: 'Backup', message: 'Backup failed · connection timed out' }, ...recent.value]
      }
      return { args, recent, open, addError }
    },
    template: `<LabDashboard v-bind="args" live :events="recent" :detail-open="open" :events-open="open" @action="name => { if (name === 'events') open = !open }"><template #detail><DetailPanel title="Recent lab events" @close="open = false"><LabEventLog :events="recent" readonly /></DetailPanel></template><template #footer-actions><div style="display:flex;align-items:center;gap:12px;margin-left:auto"><span>Motion preview</span><UiButton @click="addError">Add error</UiButton><UiButton @click="recent = []">Reset events</UiButton></div></template></LabDashboard>`,
  }),
}

export const BulkSelection: StoryObj<typeof meta> = { play: async ({ canvasElement }) => {
  const canvas = within(canvasElement)
  await userEvent.click(await canvas.findByRole('button', { name: 'Table view' }))
  await userEvent.click(await canvas.findByRole('checkbox', { name: /^Select prometheus$/ }))
  await userEvent.click(await canvas.findByRole('checkbox', { name: /^Select traefik$/ }))
} }
