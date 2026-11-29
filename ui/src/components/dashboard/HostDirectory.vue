<script setup lang="ts">
import { IconAlertTriangle, IconDotsVertical } from '@tabler/icons-vue'
import type { HostItem } from '../../dashboard/types'
import UiButton from '../UiButton.vue'
import UiDropdown from '../UiDropdown.vue'
import ResourceTrack from '../ResourceTrack.vue'
import UiNodePlate from './UiNodePlate.vue'
import UiHealthMark from './UiHealthMark.vue'
const healthLabels = { ready: 'Online', stopped: 'Offline', standby: 'Standby', degraded: 'Degraded', unknown: 'Unknown' }

defineProps<{ hosts: HostItem[] }>()
const emit = defineEmits<{ tools: [hostId: string]; inspect: [hostId: string]; connect: [hostId: string, target: 'network' | 'host'] }>()
function openRow(event: globalThis.MouseEvent, id: string) {
  if ((event.target as HTMLElement).closest('button, a')) return
  emit('inspect', id)
}
</script>

<template>
  <div class="directory-scroll">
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
</style>
