<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Container } from '@floatlab/client'
import { activeTheme, applyTheme, themes } from '../../themes'
import UiDropdown from '../UiDropdown.vue'
import ResourceTrack from '../ResourceTrack.vue'
import { IconPlus, IconFilterFilled, IconLibrary, IconFileImport, IconChevronDown, IconRefresh, IconCloud, IconArrowRight } from '@tabler/icons-vue'
import type { HostItem, DirectoryApp, LabEvent } from '../../dashboard/types'
import UiButton from '../UiButton.vue'
import CommandPalette from '../CommandPalette.vue'
import SplitView from '../SplitView.vue'
import DashboardNavigation from './DashboardNavigation.vue'
import NodeAppDirectory from './NodeAppDirectory.vue'
import LabEventLog from './LabEventLog.vue'
import HostDirectory from './HostDirectory.vue'
import AppDirectory from './AppDirectory.vue'
import UiHealthMark from './UiHealthMark.vue'

const props = withDefaults(defineProps<{
  hosts: HostItem[]
  apps: DirectoryApp[]
  events: LabEvent[]
  embedded?: boolean
  labName?: string
  filterCount?: number
  hiddenAppCount?: number
  live?: boolean
  loading?: boolean
  eventsOpen?: boolean
  loadContainers?: (id: string) => Promise<Container[]>
  selectedApp?: string
  selectedHost?: string
  detailOpen?: boolean
}>(), { selectedApp: '', selectedHost: '', loadContainers: undefined, labName: 'Cavs lab', filterCount: 3, hiddenAppCount: 32 })

const emit = defineEmits<{ action: [action: string, id?: string]; closed: []; bulk: [action: string, ids: string[]]; move: [id: string, destination: string] }>()
const errorCount = computed(() => props.events.filter(event => event.tone === 'error').length)
const warningCount = computed(() => props.events.filter(event => event.tone === 'warning').length)
const themeOptions = Object.values(themes).map(({ id, name }) => ({ id, label: name }))
const attention = computed(() => props.apps.filter(app => app.state === 'Failed' || app.replication?.tone === 'error' || app.backups?.tone === 'error').length)
const online = computed(() => props.hosts.filter(host => host.health === 'ready').length)
const running = computed(() => props.apps.filter(app => ['Running', 'RunningPrimary', 'RunningBackup'].includes(app.state)).length)
const tableView = ref(false)
const commandOpen = ref(false)
const commands = [
  { id: 'add-app', label: 'Add app', shortcut: 'A' },
  { id: 'add-host', label: 'Add host', shortcut: 'H' },
  { id: 'settings', label: 'Settings', shortcut: 'S' },
]
</script>

<template>
  <div id="dashboard" class="lab-dashboard" :class="{ embedded, 'table-view': tableView }">
    <div class="dashboard-heading-area">
      <DashboardNavigation v-if="!embedded" :live="live" :error-count="errorCount" :warning-count="warningCount" :events-open="eventsOpen" @manage="emit('action', $event)" @overview="tableView = false; emit('action', 'overview')" @events="emit('action', 'events')" @command="live ? emit('action', 'command') : commandOpen = true" @settings="emit('action', 'settings')" @notifications="emit('action', 'notifications')" @node-key="emit('action', 'node-key')" @logout="emit('action', 'logout')"><template v-if="$slots.command" #command><slot name="command" /></template></DashboardNavigation>
      <LabEventLog v-if="embedded" :events="events" :readonly="live" @select="emit('action', 'event', $event)" />
      <div class="dashboard-messages"><slot name="messages" /></div>
    </div>
    <SplitView :open="detailOpen" @closed="emit('closed')">
      <div class="dashboard-directories" @keydown.esc="detailOpen && emit('action', 'overview')">
        <template v-if="tableView">
          <div class="table-actions">
            <UiButton variant="surface" @click="tableView = false">Overview</UiButton>
            <UiButton variant="primary" aria-label="Add app" @click="emit('action', live ? 'choose-app' : 'add-app')"><IconPlus :size="15" aria-hidden="true" /> App</UiButton>
          </div>
          <NodeAppDirectory :hosts="hosts" :apps="apps" :active-app-id="selectedApp" :managed="live" :loading="loading" :load-containers="loadContainers" @action="(name, id) => emit('action', name, id)" @bulk="(action, ids) => emit('bulk', action, ids)" @move="(id, destination) => emit('move', id, destination)"><template #title><h1 id="lab-heading">{{ labName }}</h1></template></NodeAppDirectory>
          <slot name="hosts-empty" />
        </template>
        <template v-else>
          <section class="directory" aria-labelledby="lab-heading">
            <div class="dashboard-section-heading">
              <h1 id="lab-heading">{{ live ? 'Hosts' : labName }}</h1>
              <UiButton v-if="!embedded" variant="plain" class="view-switch" @click="tableView = true">Table view</UiButton>
              <UiButton variant="surface" class="section-action" aria-label="Add host" @click="emit('action', 'add-host')"><IconPlus :size="15" aria-hidden="true" /> Host</UiButton>
            </div>
            <HostDirectory :hosts="hosts" compact :selected-id="selectedHost" @tools="emit('action', 'host-tools', $event)" @inspect="emit('action', 'host-inspect', $event)" @connect="(id, target) => emit('action', `host-${target}`, id)" />
            <slot name="hosts-empty" />
          </section>
          <section class="directory" aria-labelledby="apps-heading">
            <AppDirectory :apps="apps" compact :selected-id="selectedApp" :managed="live" @command="(id, action) => emit('action', `app-${action}`, id)" @open="emit('action', 'app-open', $event)">
              <template #heading>
                <h2 id="apps-heading">Apps</h2>
                <span v-if="attention" class="attention">{{ attention }} need{{ attention === 1 ? 's' : '' }} attention</span>
              </template>
              <template #actions>
                <UiButton v-if="!live" variant="plain" class="icon-action" aria-label="Filter apps" @click="emit('action', 'filters')"><IconFilterFilled :size="16" aria-hidden="true" /></UiButton>
                <template v-else>
                  <UiButton variant="plain" class="icon-action" title="App library" :disabled="!hosts.length || loading" @click="emit('action', 'install-app')"><IconLibrary :size="17" aria-hidden="true" /><span class="visually-hidden">App library</span></UiButton>
                  <UiButton variant="plain" class="icon-action" title="Import archive" :disabled="!hosts.length || loading" @click="emit('action', 'import-app')"><IconFileImport :size="17" aria-hidden="true" /><span class="visually-hidden">Import archive</span></UiButton>
                </template>
                <UiButton variant="surface" class="section-action" aria-label="Add app" @click="emit('action', live ? 'choose-app' : 'add-app')"><IconPlus :size="15" aria-hidden="true" /> App</UiButton>
              </template>
            </AppDirectory>
          </section>
        </template>
        <footer v-if="!embedded" class="dashboard-footer">
          <span class="dashboard-legend"><IconRefresh :size="14" aria-hidden="true" /> Replication <IconCloud :size="15" aria-hidden="true" /> Backup</span>
          <UiDropdown label="Theme" :items="themeOptions" @select="applyTheme($event)">
            <template #trigger="{ toggle, open, controls }">
              <UiButton variant="plain" class="theme" :aria-label="`Theme: ${activeTheme.name}`" aria-haspopup="menu" :aria-expanded="open" :aria-controls="controls" @click="toggle">
                {{ activeTheme.name }} <IconChevronDown :size="13" aria-hidden="true" />
              </UiButton>
            </template>
          </UiDropdown>
          <slot name="footer-actions" />
        </footer>
        <p v-if="filterCount && !live && !tableView" class="dashboard-filter-note">{{ filterCount }} filters applied. <UiButton variant="plain" @click="emit('action', 'clear-filters')">× Remove filters</UiButton> to view {{ hiddenAppCount }} other apps.</p>
      </div>
      <template v-if="!embedded && !tableView" #idle>
        <section class="summary" aria-label="Lab overview">
          <h2>{{ labName }}</h2>
          <div class="totals">
            <span><strong>{{ online }}</strong> / {{ hosts.length }} hosts online</span>
            <span><strong>{{ running }}</strong> / {{ apps.length }} apps running</span>
          </div>
          <template v-if="hosts.length">
            <h3>Host resources</h3>
            <div class="resources labels"><span>Host</span><span>CPU</span><span>Memory</span><span>Disk</span></div>
            <UiButton v-for="host in hosts" :key="host.id" variant="plain" class="resources" @click="emit('action', 'host-inspect', host.id)">
              <span><UiHealthMark :state="host.health" />{{ host.name }}</span>
              <span>{{ host.cpu }}</span>
              <span v-for="(value, key) in { memory: host.memory, disk: host.disk }" :key="key">
                <template v-if="value !== undefined"><ResourceTrack slim :percent="value" />{{ Math.round(value) }}%</template>
                <template v-else>—</template>
              </span>
            </UiButton>
          </template>
          <div class="activity-heading">
            <h3>Recent events</h3>
            <UiButton v-if="live && events.length" variant="plain" @click="emit('action', 'events')">View all <IconArrowRight :size="15" aria-hidden="true" /></UiButton>
          </div>
          <LabEventLog v-if="events.length" :events="events.slice(0, 3)" :readonly="live" @select="emit('action', 'event', $event)" />
          <slot v-else name="empty-events" />
        </section>
      </template>
      <template #detail><slot name="detail" /></template>
    </SplitView>
    <CommandPalette v-if="!embedded && !live" :open="commandOpen" :commands="commands" @close="commandOpen = false" @select="emit('action', $event)" />
  </div>
</template>

<style scoped>
.lab-dashboard { display: flex; flex-direction: column; gap: 16px; width: 100%; height: 100dvh; padding: 16px 20px 20px; background: var(--void); color: var(--text-secondary); font-family: system-ui, sans-serif; font-size: 14px; --radius: 9px; --selection-bg: color-mix(in srgb, var(--omarchy-accent) 12%, var(--surface-canvas)); }
.lab-dashboard.table-view { height: auto; min-height: 100dvh; padding-bottom: 112px; }
.table-actions { display: flex; justify-content: space-between; }
.view-switch { padding: 0 10px; font-size: 12px; }
.lab-dashboard.embedded { padding: 0; height: auto; }
.dashboard-heading-area { position: relative; z-index: 2; overflow-wrap: anywhere; }
.dashboard-messages { max-height: 24dvh; overflow-y: auto; }
.dashboard-directories { display: flex; flex-direction: column; gap: 12px; container-type: inline-size; }
.directory { background: var(--surface-recessed); border-radius: 16px; padding: 10px 8px 8px; }
.dashboard-section-heading { display: flex; align-items: center; padding: 0 6px 8px; }
h1, h2, h3 { margin: 0; color: var(--text-primary); font-size: 15px; font-weight: 600; letter-spacing: -.02em; }
.directory :is(h1,h2) { margin-right: auto; }
.directory h2:has(+ .attention) { margin-right: 0; }
.attention { color: var(--status-error); font-size: 11px; margin: 0 auto 0 4px; }
.section-action { min-height: 34px; gap: 4px; padding: 0 10px; }
.icon-action { display: grid; place-items: center; width: 32px; min-height: 36px; color: var(--dim); }
.icon-action:hover, .theme:hover { color: var(--text-primary); }
.button:disabled { opacity: .55; cursor: default; }
.visually-hidden { position: absolute; width: 1px; height: 1px; clip-path: inset(50%); overflow: hidden; }
.dashboard-footer, .dashboard-legend, .theme { display: flex; align-items: center; gap: 6px; color: var(--dim); font-size: 12px; }
.dashboard-footer { justify-content: space-between; flex-wrap: wrap; padding: 0 8px 8px; }
.dashboard-legend svg + svg { margin-left: 8px; }
.theme { min-height: 36px; }
.theme::before { content: ''; width: 10px; height: 10px; border-radius: 50%; background: var(--omarchy-accent); }
.dashboard-filter-note { margin: 0; font-size: var(--text-meta); text-align: center; }
.dashboard-filter-note .button { text-decoration: underline; }
.summary { padding: clamp(20px, 2.5vw, 40px); background: var(--surface-recessed); border-radius: 16px; container-type: inline-size; }
.summary h2 { font-size: 26px; letter-spacing: -.04em; }
.totals { display: flex; gap: 26px; margin: 10px 0 36px; color: var(--dim); }
.totals strong { color: var(--text-primary); font-weight: 600; }
.resources { display: grid; grid-template-columns: 1.3fr .7fr 1fr 1fr; width: 100%; text-align: left; column-gap: 20px; min-height: 52px; align-items: center; border-bottom: 1px solid var(--line); font-size: 13px; }
.resources.labels { font-size: 12px; color: var(--dim); min-height: 40px; margin-top: 10px; }
.resources:not(.labels):hover { background: var(--surface-canvas); }
.resources span { display: flex; align-items: center; gap: 8px; min-width: 0; overflow-wrap: anywhere; }
.resources:not(.labels) span:not(:first-child) { font: 500 12px var(--font-mono); }
.resources:not(.labels) span:nth-child(n+3) { display: grid; grid-template-columns: minmax(0, 1fr) 4ch; white-space: nowrap; }
.resources span:last-child { --meter-color: var(--omarchy-blue); }
.activity-heading { display: flex; align-items: center; justify-content: space-between; margin: 32px 0 12px; }
.activity-heading .button { display: flex; gap: 6px; align-items: center; min-height: 32px; color: var(--omarchy-accent); font-size: 13px; }
@media (max-width: 900px) { .lab-dashboard { padding: 10px; gap: 10px; } }
@container (max-width: 325px) { .attention { font-size: 10px; max-width: 64px; } }
</style>
