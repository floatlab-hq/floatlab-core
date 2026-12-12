<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import type { BackupRestoreApi, components, HttpApi, Node, Stack } from '@floatlab/client'
import { formatStorage } from '../../dashboard/format-storage'
import UiButton from '../UiButton.vue'
import UiAssetIcon from './UiAssetIcon.vue'
import StackSnapshots from './StackSnapshots.vue'
import StorageBackup from './StorageBackup.vue'
import { resourceName, useActivity, type ActivityEvents } from './activity'

type Location = components['schemas']['StackStorageLocation']
const props = defineProps<{ api: HttpApi & Partial<BackupRestoreApi>; stack: Stack; nodes: Node[] }>()
const emit = defineEmits<ActivityEvents>()
const { read, run, busy, error } = useActivity(props.api, () => emit('unauthorized'))
const id = useId()
const locations = ref<Location[]>([])
const expanded = ref<Record<string, boolean>>({})
const rows = computed(() => locations.value.map(location => {
  const key = [location.role, location.node_id, location.source_node_id].join('/')
  const role = location.role === 'primary' ? 'Primary' : 'Backup'
  const name = resourceName(props.nodes, location.node_id)
  const current = location.current_bytes
  const snapshots = location.snapshot_bytes
  const usage = !location.error && current != null && snapshots != null ? [current, snapshots, current + snapshots] as const : undefined
  return { key, role, name, location, usage }
}))
const measured = computed(() => rows.value.flatMap(row => row.usage ? [row.usage] : []))
const total = computed(() => ([0, 1, 2] as const).map(index => measured.value.reduce((sum, values) => sum + values[index], 0)))
const incomplete = computed(() => measured.value.length !== rows.value.length)

function refresh() {
  return run(async () => {
    const response = await read<Location[]>('/storage/datasets/' + encodeURIComponent(props.stack.id) + '/usage')
    if (!response?.length) throw new Error('No storage locations reported.')
    locations.value = response
  })
}
function changed() {
  emit('changed')
  void refresh()
}
onMounted(refresh)
</script>

<template>
  <section class="storage" aria-label="App storage">
    <header>
      <h3>Storage by location</h3>
      <UiButton variant="surface" :disabled="busy" @click="refresh">{{ busy ? 'Loading…' : 'Refresh usage' }}</UiButton>
    </header>
    <p v-if="error" role="alert">{{ error }} <template v-if="rows.length">Showing the last reading.</template></p>
    <p v-if="busy && !rows.length" role="status">Checking primary and backup hosts…</p>
    <template v-if="rows.length">
      <div role="table" aria-label="Storage by location" :aria-busy="busy">
        <div class="line headings" role="row">
          <span role="columnheader">Location</span><span role="columnheader">Current data</span>
          <span role="columnheader">Snapshots</span><span role="columnheader">Total</span>
        </div>
        <div v-for="({ key, role, name, location, usage }, index) in rows" :key="key" role="rowgroup">
          <div class="line" role="row">
            <div role="rowheader">
              <UiButton variant="plain" :aria-expanded="!!expanded[key]" :aria-controls="id + '-' + index" @click="expanded[key] = !expanded[key]">
                <span class="location">
                  <UiAssetIcon src="/assets/dashboard/figma/direction/chevron.svg" :size="10" />
                  <span>{{ role }} · {{ name }}</span>
                </span>
              </UiButton>
              <small v-if="location.retained">Retained backup</small>
              <small v-if="location.source_node_id !== stack.primary_node">From {{ resourceName(nodes, location.source_node_id) }}</small>
            </div>
            <template v-if="usage">
              <span v-for="(value, column) in usage" :key="column" role="cell">{{ formatStorage(value) }}</span>
            </template>
            <span v-else role="cell" aria-colspan="3" class="missing">Unavailable</span>
          </div>
          <div v-if="!usage" role="row"><p class="reason" role="cell" aria-colspan="4">{{ location.error || 'Usage details unavailable.' }}</p></div>
          <div v-show="expanded[key]" :id="id + '-' + index" role="row">
            <div v-if="key in expanded" role="cell" aria-colspan="4" class="inventory">
              <StackSnapshots v-if="location.role === 'primary'" :api="api" :stack="stack" @changed="changed" @unauthorized="emit('unauthorized')" />
              <StorageBackup v-else-if="location.datasets.length" :api="api" :stack="{ ...stack, primary_node: location.source_node_id }" :nodes="nodes" :node-id="location.node_id" :datasets="location.datasets" @restored="changed" @unauthorized="emit('unauthorized')" />
              <p v-else>No backup mounts available to inspect.</p>
            </div>
          </div>
        </div>
        <div v-if="measured.length" class="line total" role="row">
          <span role="rowheader">{{ incomplete ? 'Subtotal' : 'Total' }}</span>
          <span v-for="(value, column) in total" :key="column" role="cell">{{ formatStorage(value) }}</span>
        </div>
      </div>
      <p v-if="incomplete" role="status">{{ measured.length }} of {{ rows.length }} locations measured. Unavailable locations are excluded.</p>
      <p class="hint">Expand a location to see each snapshot’s unique space. The Snapshots column also includes space shared between snapshots. Totals exclude reservations.</p>
    </template>
  </section>
</template>

<style scoped>
.storage { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--space-3); container-type: inline-size; font-size: var(--text-control); }
header { display: flex; gap: var(--space-2); flex-wrap: wrap; align-items: center; justify-content: space-between; }
h3, p { margin: 0; }
h3 { font-size: var(--text-subheading); color: var(--text-primary); }
.line { display: grid; grid-template-columns: minmax(0, 2fr) repeat(3, minmax(0, 1fr)); align-items: center; gap: var(--space-2); padding: var(--space-3); border-bottom: 1px solid var(--line); font-variant-numeric: tabular-nums; text-align: right; overflow-wrap: anywhere; color: var(--text-primary); }
.line > :first-child { text-align: left; }
.line > :last-child { font-weight: var(--weight-ui); }
.headings, .total { background: var(--surface-default); }
.headings, .hint, small { color: var(--text-secondary); font-size: var(--text-status); }
.total { font-weight: var(--weight-ui); color: var(--omarchy-accent); }
.location { display: flex; align-items: center; gap: var(--space-2); text-align: left; }
[aria-expanded="true"] .asset-icon { transform: rotate(90deg); }
small { display: block; }
.inventory { padding: var(--space-3); background: var(--surface-canvas); }
.missing { grid-column: span 3; color: var(--warning); }
.reason { padding: var(--space-2) var(--space-3); }
[role="alert"] { color: var(--status-error); }
@container (max-width: 430px) {
  .line { grid-template-columns: minmax(0, 1.5fr) repeat(3, minmax(0, 1fr)); padding-inline: 0; gap: var(--space-1); font-size: var(--text-status); }
  .location { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: var(--space-1); }
}
</style>
