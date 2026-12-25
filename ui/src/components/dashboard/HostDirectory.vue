<script setup lang="ts">
import { IconPlayerPlayFilled, IconAlertTriangle, IconDotsVertical } from '@tabler/icons-vue'
import type { HostItem } from '../../dashboard/types'
import UiButton from '../UiButton.vue'
import UiDropdown from '../UiDropdown.vue'
import ResourceTrack from '../ResourceTrack.vue'
import UiNodePlate from './UiNodePlate.vue'
import UiHealthMark from './UiHealthMark.vue'
const healthLabels = { ready: 'Online', stopped: 'Offline', standby: 'Standby', degraded: 'Degraded', unknown: 'Unknown' }

defineProps<{ hosts: HostItem[]; compact?: boolean; selectedId?: string }>()
const emit = defineEmits<{ tools: [hostId: string]; inspect: [hostId: string]; connect: [hostId: string, target: 'network' | 'host'] }>()
function openRow(event: globalThis.MouseEvent, id: string) {
  if ((event.target as HTMLElement).closest('button, a')) return
  emit('inspect', id)
}
</script>

<template>
  <div v-if="compact" class="host-list">
    <UiButton
      v-for="host in hosts" :key="host.id" variant="plain" class="host-row host-link"
      :aria-label="`Inspect ${host.name}`" :aria-current="selectedId === host.id || undefined"
      :title="`${host.name} · ${host.health} · CPU ${host.cpu}`" @click="emit('inspect', host.id)"
    >
      <UiHealthMark :state="host.health" />
      <span class="host-name">{{ host.name }}</span>
      <IconAlertTriangle v-if="host.backupAttention" :size="15" aria-label="Backup attention" />
      <span class="host-count" :aria-label="`${host.apps} apps`"><IconPlayerPlayFilled :size="10" aria-hidden="true" />{{ host.apps }}</span>
      <span class="host-meters">
        <span
          v-for="(value, key) in { Memory: host.memory, Disk: host.disk }" :key="key"
          :aria-label="value === undefined ? key + ' unavailable' : key + ' ' + Math.round(value) + '%'"
          :title="value === undefined ? key + ' unavailable' : key + ' ' + Math.round(value) + '%'"
        >
          {{ key === 'Memory' ? 'MEM' : 'DISK' }}
          <ResourceTrack v-if="value !== undefined" :percent="value" slim /><span v-else>—</span>
        </span>
      </span>
    </UiButton>
  </div>
  <div v-else class="directory-scroll">
    <div class="host-directory" role="table" aria-label="Nodes">
      <div class="host-columns" role="row">
        <span v-for="label in ['Node', 'State', 'CPU', 'Memory', 'Disk', 'HA', 'Role']" :key="label" role="columnheader">{{ label }}</span>
        <span role="columnheader" aria-label="Actions"></span>
      </div>
      <div v-for="host in hosts" :key="host.id" class="host-row" :class="host.health" role="row" tabindex="0" @click="openRow($event, host.id)" @keydown.enter.self="emit('inspect', host.id)" @keydown.space.self.prevent="emit('inspect', host.id)">
        <span class="host-identity" role="cell"><UiNodePlate :name="host.name" /><UiButton variant="plain" class="host-name" :aria-label="`Inspect ${host.name}`" @click="emit('inspect', host.id)">{{ host.name }}</UiButton></span>
        <span class="host-state" role="cell"><UiHealthMark :state="host.health" />{{ healthLabels[host.health] }}</span>
        <span role="cell">{{ host.cpu }}</span>
        <span v-for="metric in ['memory', 'disk'] as const" :key="metric" class="host-metric" role="cell">
          <template v-if="host[metric] !== undefined">{{ Math.round(host[metric]) }}%<ResourceTrack :percent="host[metric]" compact /></template>
          <span v-else :aria-label="metric === 'memory' ? 'Memory unavailable' : 'Disk unavailable'">—</span>
        </span>
        <span role="cell">{{ host.standby ? `${host.standby} standby` : '—' }}</span>
        <span class="host-metric" role="cell">{{ host.role || '—' }}<IconAlertTriangle v-if="host.backupAttention" :size="14" role="img" aria-label="Backup attention" class="backup-attention" /></span>
        <span role="cell">
          <UiDropdown :label="`Actions for ${host.name}`" :items="[{ id: 'tools', label: 'Node details' }, ...(host.network ? [{ id: 'network', label: host.network }] : []), ...(host.address ? [{ id: 'host', label: host.address }] : [])]" @select="$event === 'network' || $event === 'host' ? emit('connect', host.id, $event) : emit('tools', host.id)">
            <template #trigger="{ toggle, open, controls }">
              <UiButton variant="plain" :aria-label="`Actions for ${host.name}`" aria-haspopup="menu" :aria-expanded="open" :aria-controls="controls" @click="toggle"><IconDotsVertical :size="16" aria-hidden="true" /></UiButton>
            </template>
          </UiDropdown>
        </span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.directory-scroll { overflow-x: auto; }
.host-directory { min-width: 740px; }
.host-columns, .host-row { display: grid; grid-template-columns: minmax(150px, 1.5fr) minmax(90px, 1fr) repeat(4, minmax(76px, 1fr)) minmax(70px, 1fr) 32px; align-items: center; gap: 8px; padding: 0 12px; }
.host-columns { min-height: 36px; color: var(--text-secondary); font-size: var(--text-column); letter-spacing: var(--tracking-column); text-transform: uppercase; }
.host-row { min-height: 44px; margin-bottom: 2px; border-radius: var(--radius); background: var(--surface-default); font-size: var(--text-meta); cursor: pointer; }
.host-row:hover { background: color-mix(in srgb, var(--surface-default) 90%, var(--text-secondary)); }
.host-row:focus-visible { outline: 1px solid var(--green); outline-offset: -1px; }
.host-row.stopped { box-shadow: inset 3px 0 var(--status-error); }
.host-row.stopped .host-state { color: var(--status-error); }
.host-row.ready .host-state { color: var(--status-success); }
.host-identity, .host-state, .host-metric { display: flex; align-items: center; gap: 6px; }
.host-identity { min-width: 0; overflow-wrap: anywhere; color: var(--text-primary); }
.host-name.button { min-width: 0; padding: 0; white-space: normal; text-align: left; overflow-wrap: anywhere; }
.host-metric { flex-wrap: wrap; }
.backup-attention { color: var(--status-warning); }
.host-row .button { padding-inline: 4px; }
.host-list { display: grid; gap: 6px; grid-template-columns: minmax(0,1fr); }
.host-list .host-link { display: flex; align-items: center; gap: 10px; width: 100%; min-height: 48px; margin: 0; padding: 6px 12px; border-radius: 11px; background: var(--surface-canvas); text-align: left; }
.host-link .host-name { flex: 1; overflow-wrap: anywhere; font-size: 13px; }
.host-link:hover { background: var(--surface-default); }
.host-link[aria-current] { background: var(--selection-bg); box-shadow: inset 3px 0 var(--omarchy-accent); }
.host-count { display: inline-flex; align-items: center; gap: 5px; border-radius: 16px; padding: 2px 9px; background: var(--surface-default); font-size: 11px; }
.host-meters { width: clamp(80px, 26cqi, 126px); flex: none; color: var(--dim); font: 500 10px/14px var(--font-mono); --meter-color: var(--dim); }
.host-meters > span { display: grid; grid-template-columns: 30px 1fr; align-items: center; }
</style>
