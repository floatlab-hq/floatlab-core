<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { publicAsset } from '../../public-asset'
import { formatStorage } from '../../dashboard/format-storage'
import type { Container } from '@floatlab/client'
import type { DirectoryApp, HostItem } from '../../dashboard/types'
import UiCheckbox from '../UiCheckbox.vue'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiDropdown from '../UiDropdown.vue'
import ResourceTrack from '../ResourceTrack.vue'
import UiAssetIcon from './UiAssetIcon.vue'
import AppDirectory from './AppDirectory.vue'

const props = defineProps<{ activeAppId?: string; hosts: HostItem[]; apps: DirectoryApp[]; managed?: boolean; loading?: boolean; loadContainers?: (id: string) => Promise<Container[]> }>()
const emit = defineEmits<{ action: [name: string, id?: string]; bulk: [action: string, ids: string[]]; move: [id: string, destination: string] }>()
const root = ref<HTMLElement>()
const openedId = ref('')
const selectedIds = ref<string[]>([])
const selectedCells = ref<string[]>([])
const draggedId = ref('')
const dropTarget = ref('')
const metricKeys = { CPU: 'cpu', Mem: 'memory', Disk: 'disk', Net: 'network', Storage: 'storage' } as const
type MetricKey = typeof metricKeys[keyof typeof metricKeys]
let anchor: { id: string; key: MetricKey } | undefined
let selecting = false
let dragStart: { id: string; x: number; y: number } | undefined
function clearSelection() { selectedIds.value = []; selectedCells.value = []; anchor = undefined; selecting = false }
function openApp(id: string) { clearSelection(); openedId.value = id; emit('action', 'app-open', id) }
function selectApp(id: string, checked: boolean) {
  selectedCells.value = []; anchor = undefined
  selectedIds.value = checked ? [...new Set([...selectedIds.value, id])] : selectedIds.value.filter(value => value !== id)
}
const selectedApps = computed(() => props.apps.filter(app => selectedIds.value.includes(app.id)))
function eligible(action: string) {
  return selectedApps.value.filter(app => !app.replica && !app.actionPending && (action === 'start' ? ['Stopped', 'Idle', 'Failed', 'Exited', 'Terminated'] : ['Running', 'RunningPrimary', 'RunningBackup', 'Failing']).includes(app.state)).map(app => app.id)
}
const bulkActions = computed(() => eligible('start').length ? ['start', 'restartStack', 'stop'] : ['restartStack', 'stop'])
function bulk(action: string) { const ids = eligible(action); if (ids.length) emit('bulk', action, ids) }
function canDrop(host?: HostItem) {
  const app = props.apps.find(app => app.id === draggedId.value)
  return Boolean(app && host?.health === 'ready' && (app.hostId ? app.hostId !== host.id : app.host !== host.name))
}
function endDrag() { draggedId.value = ''; dropTarget.value = '' }
function cell(target: globalThis.EventTarget | null) { return target instanceof globalThis.Element ? target.closest<HTMLElement>('[data-numeric-cell]') : null }
function selectRange(end: HTMLElement) {
  if (!anchor) return
  const rows = Array.from(root.value?.querySelectorAll<HTMLElement>('.app-row:not(.readonly)') ?? []).map(row => row.dataset.appId!)
  const keys = Object.entries(metricKeys).filter(([name]) => !hiddenMetrics.value.includes(name)).map(([, key]) => key)
  const a = rows.indexOf(anchor.id), b = rows.indexOf(end.dataset.cellApp!)
  const x = keys.indexOf(anchor.key), y = keys.indexOf(end.dataset.numericCell as MetricKey)
  if (Math.min(a, b, x, y) < 0) return
  selectedCells.value = rows.slice(Math.min(a, b), Math.max(a, b) + 1).flatMap(id => keys.slice(Math.min(x, y), Math.max(x, y) + 1).map(key => `${id}/${key}`))
}
function pointerDown(event: globalThis.PointerEvent) {
  const handle = event.target instanceof globalThis.Element ? event.target.closest<HTMLElement>('[data-drag-app][data-movable]') : null
  if (handle && event.button === 0) {
    event.preventDefault()
    dragStart = { id: handle.dataset.dragApp!, x: event.clientX, y: event.clientY }
    window.addEventListener('pointermove', pointerMove)
    window.addEventListener('pointerup', finishMove, { once: true })
    window.addEventListener('pointercancel', cancelMove, { once: true })
    return
  }
  const target = cell(event.target)
  if (!target || event.button !== 0) return
  event.preventDefault(); selectedIds.value = []
  if (!event.shiftKey || !anchor) anchor = { id: target.dataset.cellApp!, key: target.dataset.numericCell as MetricKey }
  selecting = true; selectRange(target)
  window.addEventListener('pointerup', pointerUp, { once: true })
  window.addEventListener('pointercancel', pointerUp, { once: true })
}
function pointerMove(event: globalThis.PointerEvent) {
  if (!dragStart || Math.hypot(event.clientX - dragStart.x, event.clientY - dragStart.y) < 4) return
  draggedId.value = dragStart.id
  const target = event.target instanceof globalThis.Element ? event.target : document.elementFromPoint(event.clientX, event.clientY)
  const section = target?.closest<HTMLElement>('[data-node-id]')
  const host = props.hosts.find(host => host.id === section?.dataset.nodeId)
  dropTarget.value = canDrop(host) ? host!.id : ''
}
function finishMove() {
  if (draggedId.value && dropTarget.value) { clearSelection(); emit('move', draggedId.value, dropTarget.value) }
  cancelMove()
}
function cancelMove() {
  dragStart = undefined; endDrag()
  window.removeEventListener('pointermove', pointerMove)
  window.removeEventListener('pointerup', finishMove)
  window.removeEventListener('pointercancel', cancelMove)
}
function pointerOver(event: globalThis.PointerEvent) { const target = cell(event.target); if (selecting && target) selectRange(target) }
function pointerUp() { selecting = false; window.removeEventListener('pointerup', pointerUp); window.removeEventListener('pointercancel', pointerUp) }
onBeforeUnmount(() => { pointerUp(); cancelMove() })
watch(() => props.apps, apps => {
  const ids = new Set(apps.map(app => app.id))
  selectedIds.value = selectedIds.value.filter(id => ids.has(id))
  selectedCells.value = selectedCells.value.filter(key => ids.has(key.split('/')[0]!))
})
const aggregates = computed(() => Object.entries(metricKeys).flatMap(([name, key]) => {
  const values = props.apps.filter(app => selectedCells.value.includes(`${app.id}/${key}`)).map(app => key === 'storage' ? app.storageUsedBytes : app.metrics?.[key]).filter((value): value is number => value !== undefined && Number.isFinite(value))
  if (!values.length) return []
  const sum = values.reduce((total, value) => total + value, 0)
  return [{ name, count: values.length, sum, average: sum / values.length, min: Math.min(...values), max: Math.max(...values) }]
}))
const filterOpen = ref(false)
const query = ref('')
const grouping = ref('node')
const sortColumn = ref('App')
const sortReversed = ref(false)
function sort(column: string, reversed: boolean) { sortColumn.value = column; sortReversed.value = reversed }
const hiddenMetrics = ref<string[]>(['Storage'])
const metricNames = ['CPU', 'Mem', 'Disk', 'Net', 'Storage']
const matches = (app: DirectoryApp) => `${app.name} ${app.host} ${app.address} ${app.state}`.toLowerCase().includes(query.value.toLowerCase())
const groups = computed(() => {
  if (grouping.value === 'all') return [{ id: 'all', name: 'All apps', host: undefined, apps: props.apps.filter(matches), copies: [] as DirectoryApp[] }]
  const groups: { host?: HostItem; id: string; name: string; apps: DirectoryApp[]; copies: DirectoryApp[] }[] = props.hosts.map(host => ({ host, id: host.id, name: host.name,
    apps: props.apps.filter(app => app.hostId ? app.hostId === host.id : app.host === host.name),
    copies: props.apps.filter(app => (app.replicaHosts ?? [app.standby, app.backup]).includes(host.name)),
  }))
  const unassigned = props.apps.filter(app => !props.hosts.some(host => app.hostId ? app.hostId === host.id : app.host === host.name))
  if (unassigned.length) groups.push({ host: undefined, id: 'unassigned', name: 'Host unavailable', apps: unassigned, copies: [] })
  return groups.map(group => ({ ...group, apps: group.apps.filter(matches), copies: group.copies.filter(matches) })).filter(group => !query.value || group.apps.length || group.copies.length)
})
function toggleColumn(name: string) { clearSelection(); hiddenMetrics.value = hiddenMetrics.value.includes(name) ? hiddenMetrics.value.filter(value => value !== name) : [...hiddenMetrics.value, name] }
function hostMetrics(host?: HostItem) {
  const cpu = Number.parseFloat(host?.cpu ?? '')
  return [
    { name: 'CPU', value: Number.isFinite(cpu) ? cpu : undefined, utilization: Number.isFinite(cpu) ? cpu : undefined },
    { name: 'Mem', value: host?.memory, utilization: host?.memory }, { name: 'Disk', value: host?.disk, utilization: host?.disk }, { name: 'Net', value: host?.networkRate, utilization: host?.networkUtilization },
  ].filter(metric => !hiddenMetrics.value.includes(metric.name))
}
function format(name: string, value?: number) { return value === undefined ? '—' : name === 'Storage' ? formatStorage(value) : name === 'Net' ? `${(value / 1e6).toFixed(1)} MB/s` : `${Number(value.toFixed(1))}%` }
</script>

<template>
  <div ref="root" class="node-app-directory" @pointerdown="pointerDown" @pointerover="pointerOver" @keydown.esc="clearSelection">
    <div class="table-controls">
      <slot name="title" />
      <UiDropdown label="Group apps" :items="[{ id: 'node', label: 'Group by Node' }, { id: 'all', label: 'All apps' }]" @select="grouping = $event"><template #trigger="{ toggle, open, controls }"><UiButton variant="soft" :aria-expanded="open" :aria-controls="controls" aria-haspopup="menu" @click="toggle">{{ grouping === 'node' ? 'Grouped by Node' : 'All apps' }} ▾</UiButton></template></UiDropdown>
      <UiButton variant="soft" size="small" :aria-expanded="filterOpen" aria-label="Filter apps" @click="filterOpen = !filterOpen">Filter<template v-if="query"> · 1</template></UiButton>
      <UiDropdown label="Choose app columns" :items="metricNames.map(name => ({ id: name, label: `${hiddenMetrics.includes(name) ? 'Show' : 'Hide'} ${name}` }))" @select="toggleColumn"><template #trigger="{ toggle, open, controls }"><UiButton variant="soft" size="small" :aria-expanded="open" :aria-controls="controls" aria-haspopup="menu" @click="toggle">Columns ▾</UiButton></template></UiDropdown>
    </div>
    <div v-if="filterOpen" class="filter-bar"><UiInput v-model="query" aria-label="Search apps" placeholder="Filter by app, host, address or state…" /><UiButton variant="plain" @click="query = ''">Clear</UiButton></div>
    <div class="node-table-scroll">
      <AppDirectory class="shared-headings" :apps="[]" spreadsheet headings-only :hidden-metrics="hiddenMetrics" :sort-column="sortColumn" :sort-reversed="sortReversed" @sort="sort" />
      <section v-for="group in groups" :key="group.id" class="node-group" :data-node-id="group.id" :class="{ 'drop-target': dropTarget === group.id }" :aria-label="`${group.name} workloads`">
        <div class="node-scroll">
          <AppDirectory :apps="group.apps" hide-headings :sort-column="sortColumn" :sort-reversed="sortReversed" :active-app-id="selectedCells.length || selectedIds.length ? '' : activeAppId ?? openedId" :selected-ids="selectedIds" :selected-cells="selectedCells" spreadsheet :hidden-metrics="hiddenMetrics" :managed="managed" :load-containers="loadContainers" @open="openApp" @select="selectApp" @command="(id, action) => emit('action', `app-${action}`, id)">
            <template #header>
              <header v-if="group.host || grouping === 'node'" class="node-header">
                <div class="node-identity"><UiButton variant="plain" class="host-inspect" :disabled="!group.host" :aria-label="`Inspect ${group.name}`" @click="emit('action', 'host-inspect', group.id)">{{ group.name }}</UiButton></div>
                <span class="host-health" :class="group.host?.health"><img v-if="group.host?.health === 'ready' && group.id !== hosts[0]?.id" :src="publicAsset('/assets/dashboard/figma/direction/status-healthy.svg')" width="6" height="6" alt="" /><i v-else />{{ group.host?.health === 'ready' ? 'Healthy' : group.host?.health === 'standby' ? 'Drained' : group.host?.health === 'degraded' ? 'Degraded' : 'Unavailable' }}</span>
                <span class="host-address">{{ group.host?.address || '—' }}</span>
                <div class="host-metrics"><span v-for="metric in hostMetrics(group.host)" :key="metric.name" class="host-metric" :class="{ network: metric.name === 'Net' }" :aria-label="metric.value === undefined ? `${metric.name === 'Mem' ? 'Memory' : metric.name} unavailable` : `${metric.name} ${format(metric.name, metric.value)}`"><span>{{ format(metric.name, metric.value) }}</span><ResourceTrack v-if="metric.value !== undefined && metric.utilization !== undefined" :percent="metric.utilization" /></span></div>
              </header>
            </template>
          </AppDirectory>
          <details v-if="grouping === 'node'" class="replica-group"><summary><UiAssetIcon src="/assets/dashboard/figma/direction/chevron.svg" :size="10" />Replicas <span>{{ group.copies.length }} apps<template v-if="group.host?.replicaStorageBytes !== undefined"> · {{ formatStorage(group.host.replicaStorageBytes) }}</template></span><span v-if="group.host?.replicaPercent !== undefined" class="replica-percent">{{ group.host.replicaPercent }}%</span></summary><AppDirectory v-if="group.copies.length" :apps="group.copies" spreadsheet :hidden-metrics="hiddenMetrics" readonly hide-headings /><p v-else>No replicas or backups on this host.</p></details>
        </div>
      </section>
    </div>
    <p v-if="query && !groups.length" class="directory-empty">No apps match this filter.</p>
    <p v-else-if="!hosts.length && !apps.length" class="directory-empty">{{ loading ? 'Loading hosts…' : 'No registered hosts' }}</p>
    <Teleport to="body">
      <div v-if="selectedIds.length || selectedCells.length" class="selection-toast" role="toolbar" :aria-label="selectedIds.length ? 'Selected apps' : 'Selected cells'">
        <UiCheckbox :model-value="true" indeterminate label="Clear selection" @update:model-value="clearSelection" />
        <template v-if="selectedIds.length"><span class="selection-count" role="status">{{ selectedIds.length }} apps selected</span><UiButton v-for="action in bulkActions" :key="action" variant="soft" size="small" :disabled="!eligible(action).length" @click="bulk(action)">{{ action === 'restartStack' ? 'Restart' : action === 'start' ? 'Start' : 'Stop' }}<span v-if="eligible(action).length && eligible(action).length !== selectedIds.length"> ({{ eligible(action).length }})</span></UiButton><UiDropdown label="Move selected app" :items="hosts.map(host => ({ id: host.id, label: host.name, disabled: selectedApps.length !== 1 || !eligible('stop').length || host.health !== 'ready' || selectedApps[0]?.hostId === host.id, title: selectedApps.length !== 1 ? 'Select one app to review its migration' : undefined }))" @select="destination => { const app = selectedApps[0]; if (app) { clearSelection(); emit('move', app.id, destination) } }"><template #trigger="{ toggle, open, controls }"><UiButton variant="soft" :aria-expanded="open" :aria-controls="controls" aria-haspopup="menu" @click="toggle">Move to node ▾</UiButton></template></UiDropdown><UiDropdown label="More selection actions" :items="[{ id: 'start', label: 'Start', disabled: !eligible('start').length }, { id: 'clear', label: 'Clear selection' }]" @select="action => action === 'clear' ? clearSelection() : bulk(action)"><template #trigger="{ toggle, open, controls }"><UiButton variant="soft" :aria-expanded="open" :aria-controls="controls" aria-haspopup="menu" @click="toggle">More ▾</UiButton></template></UiDropdown></template>
        <template v-else><span class="selection-count" role="status">{{ selectedCells.length }} cells selected</span><span v-for="summary in aggregates" :key="summary.name" class="cell-summary"><b>{{ summary.name }} ({{ summary.count }})</b><span>Sum {{ format(summary.name, summary.sum) }}</span><span>Average {{ format(summary.name, summary.average) }}</span><span>Min {{ format(summary.name, summary.min) }}</span><span>Max {{ format(summary.name, summary.max) }}</span></span><span v-if="!aggregates.length">No numeric values</span></template>
      </div>
    </Teleport>
    <UiButton variant="soft" class="add-host" @click="emit('action', 'add-host')"><UiAssetIcon src="/assets/dashboard/figma/direction/plus-host.svg" :size="16" /> Add host</UiButton>
  </div>
</template>

<style scoped>
.node-app-directory { container-type: inline-size; min-width: 0; font-family: var(--font-ui); --node-border: color-mix(in srgb, #608181 12%, transparent); }
.table-controls { display: flex; align-items: flex-start; gap: 8px; height: 47px; }
.table-controls :slotted(h1) { flex: 1; margin: 0; padding-top: 2px; color: var(--omarchy-light-foreground); font-size: 14px; font-weight: 500; line-height: 21px; }
.filter-bar { display: flex; gap: 12px; margin-bottom: 12px; }.filter-bar .ui-input { width: min(480px, 100%); }
.node-table-scroll { overflow-x: auto; }.shared-headings, .node-group { min-width: 1140px; }.shared-headings { border-inline: 1px solid transparent; }
.node-group { margin-bottom: 16px; border: 1px solid var(--node-border); border-radius: 8px; background: var(--surface-recessed); overflow: hidden; }
.node-scroll { overflow: visible; }
.node-header { display: grid; grid-template-columns: var(--app-columns); align-items: center; height: 68px; padding: 0 48px 0 24px; border-bottom: 1px solid color-mix(in srgb, var(--omarchy-light-foreground) 16%, transparent); }
.node-identity { position: relative; padding-left: 4px; min-width: 0; display: flex; align-items: center; height: 100%; }
.node-identity::after { content: ''; position: absolute; left: 4px; bottom: 14px; width: 38px; height: 3px; background: repeating-linear-gradient(to right, var(--omarchy-accent) 0 6px, transparent 6px 8px); opacity: .85; }
.host-inspect { color: var(--text-primary); font-family: var(--font-ui); font-size: 19px; font-weight: 600; line-height: 28px; }
.host-health { display: flex; align-items: center; gap: 7px; font-size: 12px; }.host-health i { width: 6px; height: 6px; border-radius: 3px; background: var(--omarchy-muted); }.node-group:first-of-type .host-health.ready i { width: 12px; }.host-health.ready i { background: var(--omarchy-accent); }.host-health.stopped i { background: var(--status-error); }
.host-address { grid-column: 3; min-width: 0; font-family: var(--font-mono); font-size: 12px; }
.host-metrics { display: contents; }.host-metric { display: grid; align-content: center; gap: 7px; font-family: var(--font-mono); font-size: 12px; color: var(--text-primary); }.host-metric:first-child { grid-column: 5; }
/* ResourceTrack supplies the reusable utilization shape at the frame's 52 × 4 geometry. */
.host-metric :deep(.resource-track) { position: static; width: 52px; height: 4px; margin: 0; border-radius: 2px; background: var(--surface-default); }.host-metric.network :deep(.resource-track) { width: 96px; }.node-group:first-of-type .host-metric.network :deep(.resource-track) { width: 52px; }.host-metric :deep(.resource-track b) { background: var(--omarchy-accent); opacity: .7; border-radius: 2px; }
.node-scroll :deep(.directory-scroll) { overflow: visible; }.replica-group { font-size: 11px; }.replica-group summary { display: flex; align-items: center; gap: 10px; height: 36px; padding: 0 48px 0 31px; border-top: 1px solid var(--node-border); cursor: pointer; list-style: none; }.replica-group summary::-webkit-details-marker { display: none; }.replica-group[open] summary .asset-icon { transform: rotate(90deg); }.replica-group summary > span:not(.asset-icon) { font-family: var(--font-mono); }.replica-group p { padding: 0 31px; color: var(--text-placeholder); }.replica-percent { margin-left: auto; }
.add-host { width: 100%; min-height: 44px; display: flex; align-items: center; justify-content: center; gap: 8px; color: var(--omarchy-light-foreground); font-size: 13px; font-weight: 500; background: var(--surface-default); }.directory-empty { padding: 24px; text-align: center; font-size: 12px; }
.node-group.drop-target { outline: 2px solid var(--omarchy-accent); outline-offset: -2px; }
.selection-toast { position: fixed; z-index: 20; bottom: 28px; left: 50%; transform: translateX(-50%); display: flex; align-items: center; gap: 10px; width: max-content; max-width: calc(100vw - 32px); min-height: 48px; padding: 8px 14px; border: 1px solid #608181; border-radius: 10px; background: var(--surface-recessed); box-shadow: 0 4px 2px #21272c2e; font-family: var(--font-ui); font-size: 13px; overflow-x: auto; }
.selection-toast .button { min-height: 30px; padding: 0 16px; border-radius: 6px; background: var(--surface-default); }
.selection-count { color: var(--text-primary); white-space: nowrap; }.cell-summary { display: flex; gap: 10px; white-space: nowrap; font-family: var(--font-mono); font-size: 12px; }.cell-summary b { font-weight: 500; color: var(--text-primary); }
@container (max-width: 700px) {
  .table-controls { height: auto; min-height: 64px; flex-wrap: wrap; }.table-controls :slotted(h1) { flex-basis: 100%; }
  .shared-headings, .node-group { min-width: 0; }
  .node-header { grid-template-columns: minmax(140px, 1fr) 104px; padding: 0 16px; }
  .host-address, .host-metrics, .host-metric { display: none; }
  .host-inspect { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 16px; }
}
</style>
