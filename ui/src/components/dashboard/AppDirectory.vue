<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { Container } from '@floatlab/client'
import AppSymbol from './AppSymbol.vue'
import { IconSortAscending, IconSortDescending, IconArrowDown, IconArrowUp, IconBox, IconDotsVertical } from '@tabler/icons-vue'
import type { DirectoryApp } from '../../dashboard/types'
import { formatStorage } from '../../dashboard/format-storage'
import UiDropdown from '../UiDropdown.vue'
import UiButton from '../UiButton.vue'
import UiCheckbox from '../UiCheckbox.vue'
import UiAssetIcon from './UiAssetIcon.vue'
import AppPlateActions from './AppPlateActions.vue'

const props = defineProps<{ apps: DirectoryApp[]; compact?: boolean; selectedId?: string; activeAppId?: string; selectedIds?: string[]; selectedCells?: string[]; headingsOnly?: boolean; sortColumn?: string; sortReversed?: boolean; hideHeadings?: boolean; spreadsheet?: boolean; hiddenMetrics?: string[]; readonly?: boolean; managed?: boolean; loadContainers?: (id: string) => Promise<Container[]> }>()
type Column = 'State' | 'Address' | 'Host node' | 'Storage' | 'App' | 'IP address' | 'Ports' | 'Runtime' | 'Replication' | 'Backup' | 'CPU' | 'Mem' | 'Disk' | 'Net'
const columns = computed<Column[]>(() => props.compact ? ['App', 'IP address', 'Ports', 'Runtime', 'Replication', 'Backup'] : props.spreadsheet ? ['App', 'Runtime', 'IP address', 'Replication', ...(['CPU', 'Mem', 'Disk', 'Net', 'Storage'] as const).filter(column => !props.hiddenMetrics?.includes(column))] : ['App', 'State', 'Address', 'Host node', 'Replication', 'Backup', 'Storage'])
const metricKeys = { CPU: 'cpu', Mem: 'memory', Disk: 'disk', Net: 'network', Storage: 'storage' } as const
function metric(app: DirectoryApp, column: keyof typeof metricKeys) {
  const value = column === 'Storage' ? app.storageUsedBytes : app.metrics?.[metricKeys[column] as 'cpu' | 'memory' | 'disk' | 'network']
  if (column === 'Storage') return value === undefined ? '—' : `${formatStorage(value)} used`
  return value === undefined ? '—' : column === 'Net' ? `${(value / 1e6).toFixed(1)} MB/s` : `${Number(value.toFixed(1))}%`
}
const localSort = ref<Column>('App')
const localDescending = ref(false)
const sortBy = computed(() => props.sortColumn as Column | undefined ?? localSort.value)
const descending = computed(() => props.sortColumn ? Boolean(props.sortReversed) : localDescending.value)
const runtimeOrder = ['Failed', 'Exited', 'Failing', 'FailingOver', 'Restoring', 'RollingBack', 'Updating', 'Adding', 'Provisioning', 'Starting', 'Stopping', 'Terminating', 'Purging', 'Restarting', 'Stopped', 'Terminated', 'Running']
const protectionOrder = ['Failed', 'Offline', 'Unavailable', 'Unknown', 'Not synced', 'Syncing', 'Queued', 'In use', 'None', 'Scheduled', 'Synced']
function sortValue(app: DirectoryApp) {
  if (sortBy.value === 'App') return app.name
  if (['IP address', 'Address'].includes(sortBy.value)) return app.address || ''
  if (sortBy.value === 'Ports') return app.ports?.join(', ') ?? ''
  if (sortBy.value === 'Host node') return app.host
  if (['Runtime', 'State'].includes(sortBy.value)) return app.runtimeMotion ? 'Restarting' : app.state === 'Idle' ? 'Stopped' : ['RunningPrimary', 'RunningBackup'].includes(app.state) ? 'Running' : app.state
  return sortBy.value === 'Replication' ? app.replication?.label ?? (app.standby ? 'Not synced' : 'None') : app.backups?.label ?? (app.backup ? 'Unknown' : 'None')
}
const sortedApps = computed(() => [...props.apps].sort((a, b) => {
  if (sortBy.value === 'Storage') {
    const av = a.storageUsedBytes, bv = b.storageUsedBytes
    if (av === undefined || bv === undefined) return Number(av === undefined) - Number(bv === undefined) || a.name.localeCompare(b.name)
    return (descending.value ? bv - av : av - bv) || a.name.localeCompare(b.name)
  }
  const av = sortValue(a), bv = sortValue(b)
  if (sortBy.value in metricKeys) {
    const key = metricKeys[sortBy.value as keyof typeof metricKeys]
    const av = key === 'storage' ? a.storageUsedBytes : a.metrics?.[key], bv = key === 'storage' ? b.storageUsedBytes : b.metrics?.[key]
    if (av === undefined || bv === undefined) return av === bv ? a.name.localeCompare(b.name) : av === undefined ? 1 : -1
    return (descending.value ? -1 : 1) * (av - bv) || a.name.localeCompare(b.name)
  }
  const order = ['Runtime', 'State'].includes(sortBy.value) ? runtimeOrder : protectionOrder
  const comparison = ['App', 'IP address', 'Address', 'Host node', 'Ports'].includes(sortBy.value) ? av.localeCompare(bv, undefined, { numeric: sortBy.value !== 'App' }) : order.indexOf(av) - order.indexOf(bv)
  return (descending.value ? -comparison : comparison) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id)
}))
function sort(column: Column) {
  const reversed = sortBy.value === column ? !descending.value : false
  localSort.value = column; localDescending.value = reversed
  emit('sort', column, reversed)
}
const emit = defineEmits<{ open: [appId: string]; command: [appId: string, action: string]; select: [appId: string, checked: boolean]; sort: [column: string, reversed: boolean] }>()
const selected = ref('')
const directory = ref<HTMLElement>()
function select(id: string) { selected.value = id; emit('open', id) }
async function navigate(event: KeyboardEvent) {
  const target = event.target as HTMLElement
  const row = target.closest<HTMLElement>('.app-row')
  if (props.readonly || !row || event.altKey || event.metaKey || event.ctrlKey || target.closest('button:not(.app-open), a, input, textarea, select, [contenteditable], .dropdown-trigger')) return
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
  event.preventDefault(); event.stopPropagation()
  const index = sortedApps.value.findIndex(app => app.id === row.dataset.appId)
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? sortedApps.value.length - 1 : Math.max(0, Math.min(sortedApps.value.length - 1, index + (event.key === 'ArrowDown' ? 1 : -1)))
  const app = sortedApps.value[next]
  if (!app) return
  select(app.id)
  await nextTick()
  const element = Array.from(directory.value?.querySelectorAll<HTMLElement>('.app-row') ?? []).find(row => row.dataset.appId === app.id)
  element?.focus({ preventScroll: true })
  element?.scrollIntoView?.({ block: 'nearest' })
}
function replicaHosts(app: DirectoryApp) { return [...new Set(app.replicaHosts ?? [app.replication?.host || app.standby, app.backups?.host || app.backup].filter(Boolean))] }
function draggable(app: DirectoryApp) { return !app.replica && !app.actionPending && ['Running', 'RunningPrimary', 'RunningBackup'].includes(app.state) && (!props.managed || Boolean(app.moveAvailable)) }
async function openRow(event: globalThis.MouseEvent, id: string) {
  const row = event.currentTarget as HTMLElement
  if (props.readonly || (event.target as HTMLElement).closest('button, a, input, [data-numeric-cell], .dropdown-trigger')) return
  if (props.compact) row.focus({ preventScroll: true })
  select(id)
  await nextTick()
  if (row.offsetParent) row.focus({ preventScroll: true })
}
</script>

<template>
  <div v-if="compact" ref="directory" class="app-list" @keydown="navigate">
    <div v-if="$slots.heading" class="list-heading">
      <slot name="heading" />
      <UiDropdown v-if="apps.length > 1" label="Sort apps" :items="columns.map(id => ({ id, label: id }))" @select="sort($event as Column)">
        <template #trigger="{ toggle, open, controls }">
          <UiButton
            variant="plain" class="sort-apps" aria-haspopup="menu" :aria-expanded="open" :aria-controls="controls"
            :aria-label="`Sort apps by ${sortBy}, ${descending ? 'descending' : 'ascending'}`" title="Sort apps" @click="toggle"
          >
            <component :is="descending ? IconSortDescending : IconSortAscending" :size="17" aria-hidden="true" />
          </UiButton>
        </template>
      </UiDropdown>
      <slot name="actions" />
    </div>
    <div
      v-for="app in sortedApps" :key="app.id" class="app-row app-link" :data-app-id="app.id"
      :class="{ readonly, selected: selectedId === app.id }" :tabindex="readonly ? undefined : 0"
      role="group" :aria-label="app.name" :aria-current="selectedId === app.id || undefined"
      @click="openRow($event, app.id)" @keydown.enter.self="!readonly && emit('open', app.id)" @keydown.space.self.prevent="!readonly && emit('open', app.id)"
    >
      <AppSymbol :name="app.name" :logo="app.logo" />
      <div class="app-caption">
        <span v-if="readonly">{{ app.name }}</span>
        <UiButton v-else variant="plain" class="app-open" tabindex="-1" :aria-label="`Open ${app.name}`" @click="emit('open', app.id)">{{ app.name }}</UiButton>
        <small v-if="app.hostSwitch === 'restoreStack' || app.state === 'RunningBackup'" class="standby-note">Serving from standby</small>
      </div>
      <span v-for="kind in ['replication', 'backup', 'runtime'] as const" :key="kind" :class="`app-${kind}`">
        <AppPlateActions :app="app" :kind="kind" condensed :readonly="readonly" @action="emit('command', app.id, $event)" />
      </span>
    </div>
    <p v-if="!apps.length" class="directory-empty">No apps</p>
  </div>
  <div v-else class="directory-scroll" :class="{ spreadsheet }" :style="spreadsheet ? { '--app-columns': `minmax(220px, 272fr) 112px minmax(180px, 228fr) minmax(200px, 392fr) ${columns.filter(column => column in metricKeys).map(column => ['Net', 'Storage'].includes(column) ? '128px' : '76px').join(' ')}` } : undefined">
    <div ref="directory" class="app-directory" role="table" aria-label="Apps" @keydown="navigate">
      <slot name="header" />
      <div v-if="!hideHeadings" class="app-columns" role="row"><span v-for="column in columns" :key="column" role="columnheader" :aria-sort="sortBy === column ? descending ? 'descending' : 'ascending' : 'none'"><UiButton variant="plain" class="column-sort" :aria-label="`Sort by ${column}`" @click="sort(column)">{{ spreadsheet ? column === 'Runtime' ? 'Status' : column === 'IP address' ? 'IP / Ports' : column === 'Replication' ? 'HA' : column : column }}<component :is="descending ? IconArrowDown : IconArrowUp" v-if="sortBy === column" :size="12" aria-hidden="true" /></UiButton></span><span v-if="!spreadsheet" role="columnheader" aria-label="Actions" /></div>
      <template v-for="app in sortedApps" :key="app.id">
        <div class="app-row" :data-app-id="app.id" :class="{ readonly, paused: app.state === 'Paused', failed: ['Failed', 'Exited', 'Failing'].includes(app.state), running: ['Running', 'RunningPrimary', 'RunningBackup'].includes(app.state), selected: (activeAppId ?? selected) === app.id, 'row-checked': selectedIds?.includes(app.id) }" :aria-selected="readonly ? undefined : (activeAppId ?? selected) === app.id" role="row" :tabindex="readonly ? undefined : 0" @click="openRow($event, app.id)" @keydown.enter.self="!readonly && select(app.id)" @keydown.space.self.prevent="!readonly && select(app.id)">
          <template v-if="spreadsheet">
            <div class="app-identity" role="cell"><UiButton v-if="!readonly" variant="plain" class="row-handle" :data-drag-app="app.id" :data-movable="draggable(app) ? '' : undefined" :disabled="!draggable(app)" :aria-label="`Drag ${app.name} to another node`" :title="draggable(app) ? 'Drag to another node' : 'Only running, available apps can move'" @click.stop>⠿</UiButton><span class="row-selector"><span class="app-logo"><UiAssetIcon v-if="app.logo" :src="app.logo" :size="18" /><IconBox v-else :size="18" aria-hidden="true" /></span><UiCheckbox v-if="!readonly" class="row-checkbox" :model-value="Boolean(selectedIds?.includes(app.id))" :label="`Select ${app.name}`" :disabled="app.replica || app.actionPending" @click.stop @update:model-value="emit('select', app.id, $event)" /></span><UiButton variant="plain" class="app-open" :disabled="readonly" :aria-label="`Open ${app.name}`" @click="select(app.id)">{{ app.name }}</UiButton></div>
            <span role="cell" class="app-runtime"><AppPlateActions :app="app" kind="runtime" compact quiet :readonly="readonly" @action="emit('command', app.id, $event)" /></span>
            <span class="app-address" role="cell">{{ app.address || '—' }}<small v-for="port in app.ports" :key="port">:{{ port }}</small></span>
            <span class="app-ha" role="cell"><span v-for="host in replicaHosts(app)" :key="host" :class="host === (app.replication?.host || app.standby) ? 'app-replication' : 'app-backup'"><AppPlateActions :app="host === (app.replication?.host || app.standby) ? app : { ...app, backups: { ...app.backups, label: app.backups?.label || 'Scheduled', host } }" :kind="host === (app.replication?.host || app.standby) ? 'replication' : 'backup'" compact quiet :readonly="readonly" @action="emit('command', app.id, $event)" /></span><span v-if="!replicaHosts(app).length">—</span></span>
            <span v-for="column in columns.filter(column => column in metricKeys)" :key="column" class="app-metric" :class="{ 'app-storage': column === 'Storage', 'cell-selected': selectedCells?.includes(`${app.id}/${metricKeys[column as keyof typeof metricKeys]}`) }" role="cell" :data-numeric-cell="readonly ? undefined : metricKeys[column as keyof typeof metricKeys]" :data-cell-app="app.id" @click.stop>{{ metric(app, column as keyof typeof metricKeys) }}</span>
          </template>
          <template v-else>
            <div class="app-identity" role="cell"><UiAssetIcon v-if="app.logo" :src="app.logo" :size="14" /><IconBox v-else :size="14" aria-hidden="true" /><span v-if="readonly">{{ app.name }}</span><UiButton v-else variant="plain" class="app-open" :aria-label="`Open ${app.name}`" @click="select(app.id)">{{ app.name }}</UiButton><small v-if="app.hostSwitch === 'restoreStack' || app.state === 'RunningBackup'" class="standby-note">Serving from standby</small></div>
            <span class="app-runtime" role="cell"><AppPlateActions :app="app" kind="runtime" :readonly="readonly" hide-runtime-host @action="emit('command', app.id, $event)" /></span>
            <div class="app-network" role="cell">
              <span class="app-address">{{ app.address || '—' }}</span>
              <span v-if="app.ports?.length" class="app-ports" aria-label="Published ports"><span v-for="port in app.ports" :key="port" class="port-chip">{{ port }}</span></span>
            </div>
            <span class="app-host" role="cell">{{ app.host || '—' }}</span>
            <span v-for="kind in ['replication', 'backup'] as const" :key="kind" role="cell" :class="`app-${kind}`"><AppPlateActions :app="app" :kind="kind" :readonly="readonly" @action="emit('command', app.id, $event)" /></span>
            <span class="app-storage" role="cell" :title="app.dataset">
              <span v-if="app.storageUsedBytes !== undefined">{{ formatStorage(app.storageUsedBytes) }} used</span>
              <span v-else aria-label="Storage usage unavailable">—</span>
            </span>
            <span role="cell">
              <UiDropdown v-if="!readonly" :label="`Actions for ${app.name}`" :items="[{ id: 'open', label: 'App details' }, { id: 'logs', label: 'View logs' }, { id: 'host', label: 'Open host', disabled: !app.hostId }]" @select="$event === 'open' ? select(app.id) : emit('command', app.id, $event)">
                <template #trigger="{ toggle, open, controls }">
                  <UiButton variant="plain" class="app-tools" :aria-label="`Actions for ${app.name}`" aria-haspopup="menu" :aria-expanded="open" :aria-controls="controls" @click="toggle"><IconDotsVertical :size="16" aria-hidden="true" /></UiButton>
                </template>
              </UiDropdown>
            </span>
          </template>
        </div>
      </template>
      <p v-if="!headingsOnly && !apps.length" class="directory-empty">{{ readonly || managed ? 'No apps' : spreadsheet ? 'No hosted apps' : 'No apps match these filters.' }}</p>
    </div>
  </div>
</template>

<style scoped>
.directory-scroll { container-type: inline-size; overflow-x: auto; }
.app-directory { min-width: 1060px; }
.app-columns, .app-row { display: grid; grid-template-columns: minmax(155px, 1fr) 128px minmax(120px, 1fr) 114px 154px 164px minmax(108px, 1fr) 32px; gap: 8px; align-items: center; }
.app-columns { height: 42px; padding: 0 12px; color: var(--text-secondary); font-size: var(--text-column); line-height: var(--line-column); letter-spacing: var(--tracking-column); text-transform: uppercase; }
/* Keep plate fills distinct from the solid row surface. */
.app-row { --plate-surface: var(--surface-recessed); min-height: 48px; margin-bottom: 2px; padding: 8px 12px; border-radius: var(--radius); background: var(--surface-default); color: var(--text-secondary); font-size: var(--text-status); line-height: var(--line-body); }
.app-row.failed { box-shadow: inset 3px 0 var(--status-error); }
.app-row.failed .app-identity { color: var(--status-error); }
.app-row.selected { background: color-mix(in srgb, var(--surface-default) 90%, var(--text-secondary)); }
.app-row:focus-visible { outline: 1px solid var(--green); outline-offset: -1px; }
.app-row:not(.readonly) { cursor: pointer; transition: background-color 120ms ease-out; }
.app-row:not(.readonly):hover { background: color-mix(in srgb, var(--surface-default) 90%, var(--text-secondary)); }
.app-row > [role="cell"] { min-width: 0; }
.app-identity { position: relative; padding-left: 18px; display: flex; flex-wrap: wrap; align-items: center; gap: 4px; overflow-wrap: anywhere; }
.app-address, .app-host, .app-storage { overflow-wrap: anywhere; }
.app-tools { padding-inline: 4px; }
.app-ports { display: flex; flex-wrap: wrap; gap: 4px; }
.port-chip { padding: 0 4px; border-radius: 1px; background: var(--surface-recessed); font-size: 10px; }
.standby-note { color: var(--status-warning); font-size: 9px; line-height: 12px; }
.column-sort { display: inline-flex; align-items: center; gap: 8px; min-height: 32px; color: inherit; font: inherit; letter-spacing: inherit; text-transform: inherit; }
.column-sort svg { color: inherit; }
.app-open { color: var(--text-primary); font-size: var(--text-item); text-align: left; }
.directory-empty { padding: var(--space-5); text-align: center; }
/* Shared geometry aligns headings, host totals, and every workload row. */
.spreadsheet .app-directory { min-width: 1140px; }
.spreadsheet .app-columns, .spreadsheet .app-row { grid-template-columns: var(--app-columns); gap: 0; padding: 0 48px 0 24px; }
.spreadsheet .app-columns { height: 36px; border: 0; background: transparent; text-transform: none; letter-spacing: 0; color: var(--omarchy-light-foreground); }
.spreadsheet .column-sort { min-height: 36px; gap: 5px; font-family: var(--font-ui); font-weight: 500; font-size: 12px; }
.spreadsheet .app-row { height: 52px; min-height: 52px; margin: 0; border: 0; border-radius: 2px; background: transparent; color: var(--text-primary); font-size: 12px; }
.spreadsheet .app-row > [role="cell"] { padding: 0 8px 0 0; }
.spreadsheet .app-columns > [role="columnheader"]:first-child { padding-left: 3px; }
.spreadsheet .app-identity { flex-direction: row; align-items: center; flex-wrap: nowrap; gap: 10px; }
.spreadsheet .app-row:not(.running) { color: var(--omarchy-light-foreground); }
.spreadsheet .app-row:not(.running):not(.paused) > [role="cell"] { opacity: .5; }
.spreadsheet .app-row:has(input:focus-visible) > [role="cell"], .spreadsheet .app-row:hover > [role="cell"] { opacity: 1; }
.spreadsheet .app-open { font-family: var(--font-ui); font-weight: 500; font-size: 14px; color: inherit; }
.spreadsheet .app-address, .spreadsheet .app-metric { color: var(--omarchy-light-foreground); font-family: var(--font-mono); font-variant-numeric: tabular-nums; }
.spreadsheet .app-address small { margin-left: 4px; font-size: 11.5px; }
.spreadsheet .app-ha { display: flex; gap: 6px; overflow: hidden; font-family: var(--font-ui); }
.spreadsheet .app-row:not(.readonly):hover { background: color-mix(in srgb, var(--surface-default) 30%, transparent); }
@container (max-width: 700px) {
  .spreadsheet .app-directory { min-width: 0; }
  .spreadsheet .app-columns, .spreadsheet .app-row { grid-template-columns: minmax(140px, 1fr) 104px; }
  .spreadsheet .app-columns > :nth-child(n+3), .spreadsheet .app-row > [role="cell"]:nth-child(n+3) { display: none; }
  .spreadsheet .app-open { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
}

.spreadsheet .app-row.selected, .spreadsheet .app-row.row-checked { background: color-mix(in srgb, var(--omarchy-accent) 8%, var(--surface-recessed)); }
.row-selector { position: relative; display: inline-grid; place-items: center; flex: 0 0 24px; width: 24px; height: 18px; }
.app-logo { display: inline-flex; }
.row-checkbox { position: absolute; opacity: 0; pointer-events: none; }
.app-row:hover .row-checkbox, .app-row:focus-within .row-checkbox, .row-checked .row-checkbox { opacity: 1; pointer-events: auto; }
.app-row:hover:has(.row-checkbox) .app-logo, .app-row:focus-within:has(.row-checkbox) .app-logo, .row-checked .app-logo { opacity: 0; }
.row-handle { position: absolute; left: -17px; width: 12px; min-height: 28px; padding: 0; color: var(--omarchy-light-foreground); opacity: 0; cursor: grab; font-size: 14px; }
.row-handle { touch-action: none; user-select: none; }
.row-handle:disabled { cursor: default; opacity: 0; }
.app-row:hover .row-handle, .app-row:focus-within .row-handle { opacity: 1; }
.app-metric[data-numeric-cell] { align-self: stretch; display: flex; align-items: center; user-select: none; touch-action: none; cursor: cell; }
.spreadsheet .app-metric.cell-selected { background: color-mix(in srgb, var(--omarchy-accent) 18%, var(--surface-recessed)); box-shadow: inset 0 0 0 1px var(--omarchy-accent); }
@media (hover: none) { .row-checkbox, .row-handle { opacity: 1; pointer-events: auto; }.row-selector:has(.row-checkbox) .app-logo { opacity: 0; } }
.app-list { container-type: inline-size; }
.list-heading { display: flex; align-items: center; gap: 4px; padding: 0 6px 6px; }
.sort-apps { display: grid; place-items: center; width: 32px; min-height: 36px; color: var(--dim); }
.sort-apps:hover { color: var(--text-primary); }
.app-list .app-link { display: grid; grid-template-columns: 34px minmax(0, 1fr) auto auto auto; gap: 0; align-items: center; min-height: 58px; margin: 0; padding: 6px 8px; background: transparent; border-radius: 11px; }
.app-list .app-link:not(.readonly):hover { background: var(--surface-canvas); }
.app-list .app-link.selected { background: var(--selection-bg); box-shadow: inset 3px 0 var(--omarchy-accent); }
.app-caption { display: grid; min-width: 0; padding-inline: 10px 3px; overflow-wrap: anywhere; }
.app-caption .app-open { font-size: 13px; line-height: 1.4; overflow-wrap: anywhere; }
.app-link :is(.app-runtime, .app-replication, .app-backup) { display: flex; }
.app-link .app-runtime { margin-left: 6px; }
@container (max-width: 320px) {
  .app-list .app-link { grid-template-columns: 34px auto auto minmax(0,1fr) auto; row-gap: 2px; }
  .app-symbol { grid-row: 1/3; }
  .app-link .app-replication { margin-left: 6px; }
  .app-caption { grid-column: 2/5; }
  .app-link .app-runtime { grid-column: 5; grid-row: 1/3; }
}
</style>
