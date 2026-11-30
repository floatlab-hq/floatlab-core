<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Container } from '@floatlab/client'
import type { HostItem, DirectoryApp, LabEvent } from '../../dashboard/types'
import UiButton from '../UiButton.vue'
import CommandPalette from '../CommandPalette.vue'
import SplitView from '../SplitView.vue'
import DashboardNavigation from './DashboardNavigation.vue'
import NodeAppDirectory from './NodeAppDirectory.vue'
import UiAssetIcon from './UiAssetIcon.vue'

const props = withDefaults(defineProps<{
  hosts: HostItem[]
  apps: DirectoryApp[]
  events: LabEvent[]
  embedded?: boolean
  labName?: string
  filterCount?: number
  hiddenAppCount?: number
  live?: boolean
  catalogAvailable?: boolean
  loading?: boolean
  eventsOpen?: boolean
  loadContainers?: (id: string) => Promise<Container[]>
  activeAppId?: string
  detailOpen?: boolean
}>(), { activeAppId: undefined, loadContainers: undefined, labName: 'Cavs lab', filterCount: 3, hiddenAppCount: 32 })

const emit = defineEmits<{ action: [action: string, id?: string]; closed: []; bulk: [action: string, ids: string[]]; move: [id: string, destination: string] }>()
const errorCount = computed(() => props.events.filter(event => event.tone === 'error').length)
const warningCount = computed(() => props.events.filter(event => event.tone === 'warning').length)
const commandOpen = ref(false)
const commands = [
  { id: 'add-app', label: 'Add app', shortcut: 'A' },
  { id: 'add-host', label: 'Add host', shortcut: 'H' },
  { id: 'settings', label: 'Settings', shortcut: 'S' },
]
</script>

<template>
  <div id="dashboard" class="lab-dashboard" :class="{ embedded }">
    <div class="dashboard-heading-area">
      <DashboardNavigation v-if="!embedded" :error-count="errorCount" :warning-count="warningCount" :events-open="eventsOpen" @events="emit('action', 'events')" @command="live ? emit('action', 'command') : commandOpen = true" @settings="emit('action', 'settings')" @node-key="emit('action', 'node-key')" @logout="emit('action', 'logout')"><template v-if="$slots.command" #command><slot name="command" /></template></DashboardNavigation>
      <UiButton v-if="live && catalogAvailable" variant="surface" class="install-app" @click="emit('action', 'install-app')">Install app</UiButton>
      <UiButton variant="primary" class="add-app" :disabled="live && (!hosts.length || loading)" @click="emit('action', 'add-app')"><UiAssetIcon src="/assets/dashboard/figma/direction/plus-app.svg" :size="14" /> App</UiButton>
      <slot name="messages" />
    </div>
    <SplitView :open="detailOpen" @closed="emit('closed')">
      <div class="dashboard-directories">
        <NodeAppDirectory :hosts="hosts" :apps="apps" :active-app-id="activeAppId" :managed="live" :loading="loading" :load-containers="loadContainers" @action="(name, id) => emit('action', name, id)" @bulk="(action, ids) => emit('bulk', action, ids)" @move="(id, destination) => emit('move', id, destination)"><template #title><h1 id="lab-heading">{{ labName }}</h1></template></NodeAppDirectory>
        <slot name="hosts-empty" />
      </div>
      <template #detail><slot name="detail" /></template>
    </SplitView>
    <footer v-if="$slots['footer-actions']" class="dashboard-footer">
      <slot name="footer-actions" />
    </footer>

    <CommandPalette v-if="!embedded && !live" :open="commandOpen" :commands="commands" @close="commandOpen = false" @select="emit('action', $event)" />
  </div>
</template>

<style scoped>
.lab-dashboard { display: flex; flex-direction: column; gap: 16px; width: 100%; min-height: 100vh; padding: 28px 32px 112px; background: var(--surface-canvas); color: var(--omarchy-light-foreground); font-family: var(--font-ui); font-weight: 400; }
.lab-dashboard { container-type: inline-size; }
.lab-dashboard.embedded { padding: 0; min-height: 0; }
.dashboard-heading-area { position: relative; display: flex; align-items: center; gap: 10px; flex-wrap: wrap; min-height: 48px; }
.dashboard-heading-area :deep(.dashboard-navigation) { flex: 1; min-width: 250px; }
.add-app { width: 88px; height: 40px; border-radius: 8px; font-family: var(--font-ui); font-size: 13px; font-weight: 600; }
.dashboard-heading-area > :slotted(*) { flex-basis: 100%; }
.dashboard-directories { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--space-section); }
.dashboard-footer { display: flex; align-items: center; justify-content: space-between; gap: 12px; font-size: var(--text-control); }
.dashboard-footer > .button { display: inline-flex; align-items: center; gap: var(--space-1); }
.dashboard-legend { display: inline-flex; align-items: center; gap: var(--space-2); font-size: var(--text-meta); line-height: 15px; }
@media (max-width: 800px) { .lab-dashboard { padding: var(--space-5); } }
@container (max-width: 700px) { .dashboard-footer { flex-wrap: wrap; } .dashboard-legend { flex-wrap: wrap; } }
</style>
