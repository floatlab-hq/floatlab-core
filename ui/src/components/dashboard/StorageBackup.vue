<script setup lang="ts">
import { ref, watch } from 'vue'
import { ApiError, type BackupRestoreApi, type BackupSnapshot, type HttpApi, type Node, type Stack, type components } from '@floatlab/client'
import { formatStorage } from '../../dashboard/format-storage'
import UiButton from '../UiButton.vue'
import StandaloneRestore, { isManagedSnapshot, type RestorePoint } from './StandaloneRestore.vue'

const props = defineProps<{ api: HttpApi & Partial<BackupRestoreApi>; stack: Stack; nodes: Node[]; nodeId: string; datasets: string[] }>()
const emit = defineEmits<{ restored: []; unauthorized: [] }>()
const inventory = ref<{ dataset: string; snapshots: BackupSnapshot[]; error?: string }[]>([])
const selected = ref<RestorePoint>()
const loading = ref(false)
const reload = ref(0)
const host = (id: string) => props.nodes.find(node => node.id === id)?.name ?? id

const backupApi: BackupRestoreApi = {
  async listBackups(query) {
    // The inventory route reports ZFS unique bytes as "used", while the client also supports "used_bytes".
    const rows: (BackupSnapshot | components['schemas']['BackupSnapshot'])[] = props.api.listBackups
      ? await props.api.listBackups(query)
      : await props.api.request('/storage/backups?' + new window.URLSearchParams(query)) as components['schemas']['BackupSnapshot'][]
    return (rows ?? []).map(item => 'used_bytes' in item ? item : { ...item, used_bytes: item.used, node_id: query.node_id })
  },
  getBackupConfig: id => props.api.getBackupConfig
    ? props.api.getBackupConfig(id)
    : props.api.request('/storage/backups/config?stack_id=' + encodeURIComponent(id), { headers: { accept: 'application/yaml' } }) as Promise<string>,
  restoreBackup: (body, key) => props.api.restoreBackup
    ? props.api.restoreBackup(body, key)
    : props.api.request('/storage/backups/restore', { method: 'POST', headers: { 'idempotency-key': key }, body: JSON.stringify(body) }) as ReturnType<BackupRestoreApi['restoreBackup']>,
}

watch([() => props.nodeId, () => props.stack.id, () => props.stack.primary_node, () => props.stack.replica, () => props.datasets.join('\n'), reload], async (_, __, onCleanup) => {
  let active = true
  onCleanup(() => { active = false })
  selected.value = undefined
  inventory.value = []
  loading.value = true
  const results = await Promise.all([...new Set(props.datasets)].map(async dataset => {
    try {
      const snapshots = await backupApi.listBackups({ node_id: props.nodeId, source_node_id: props.stack.primary_node, dataset })
      return { dataset, snapshots: snapshots.sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at)) }
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 401) throw cause
      return { dataset, snapshots: [], error: cause instanceof Error ? cause.message : 'Backup inventory unavailable' }
    }
  })).catch(() => {
    if (active) emit('unauthorized')
    return []
  })
  if (!active) return
  inventory.value = results
  loading.value = false
}, { immediate: true })
</script>

<template>
  <section class="storage-backup" :aria-label="'Backup snapshots on ' + host(nodeId)">
    <template v-if="selected && !stack.replica">
      <UiButton variant="outline" @click="selected = undefined">Back to backups</UiButton>
      <StandaloneRestore :api="backupApi" :nodes="nodes" :stack="stack" :prefill="selected" @restored="emit('restored')" @unauthorized="emit('unauthorized')" />
    </template>
    <p v-else-if="loading" role="status">Loading backup snapshots…</p>
    <template v-else>
      <p v-if="!datasets.length">No writable mounts found.</p>
      <div v-else class="snapshot">
        <span>Backup snapshots on {{ host(nodeId) }}{{ stack.replica ? ' · Read only' : '' }}</span>
        <UiButton variant="outline" size="small" @click="reload++">Refresh backup snapshots</UiButton>
      </div>
      <section v-for="mount in inventory" :key="mount.dataset" :aria-label="mount.dataset">
        <strong>{{ mount.dataset }}</strong>
        <p v-if="mount.error" role="alert">{{ mount.error }}</p>
        <p v-else-if="!mount.snapshots.length">No backup snapshots for this mount.</p>
        <ul v-else>
          <li v-for="snapshot in mount.snapshots" :key="snapshot.name">
            <div class="snapshot">
              <span>{{ snapshot.name }}</span>
              <time v-if="Number.isFinite(Date.parse(snapshot.created_at))" :datetime="snapshot.created_at">{{ new Date(snapshot.created_at).toLocaleString() }}</time>
              <small v-else>Date unavailable</small>
              <span>{{ Number.isFinite(snapshot.used_bytes) ? formatStorage(snapshot.used_bytes) + ' unique' : 'Unique space unavailable' }}</span>
              <small v-if="!isManagedSnapshot(snapshot.name)">Unmanaged snapshot</small>
              <UiButton v-else-if="!stack.replica" variant="surface" size="small" :aria-label="'Restore ' + mount.dataset + '@' + snapshot.name + ' as new app'" @click="selected = { nodeId, dataset: mount.dataset, snapshot: snapshot.name }">Restore as new app…</UiButton>
            </div>
            <small v-if="snapshot.purpose">{{ snapshot.purpose }}</small>
            <small v-if="snapshot.holds?.length">Holds · {{ snapshot.holds.join(', ') }}</small>
            <small v-if="snapshot.hold_targets?.length">Held for · {{ snapshot.hold_targets.map(host).join(', ') }}</small>
            <small v-if="snapshot.transfer_targets?.length">Transferring to · {{ snapshot.transfer_targets.map(host).join(', ') }}</small>
          </li>
        </ul>
      </section>
    </template>
  </section>
</template>

<style scoped>
.storage-backup { display: grid; min-width: 0; gap: var(--space-3); overflow-wrap: anywhere; font-size: var(--text-status); }
.storage-backup > button { justify-self: start; }
ul, p { margin: 0; padding: 0; }
li { display: grid; gap: var(--space-1); padding-block: var(--space-2); border-bottom: 1px solid var(--line); }
.snapshot { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2) var(--space-3); }
.snapshot > span:first-child { margin-right: auto; }
time, small { color: var(--text-secondary); font-size: var(--text-meta); }
[role="alert"] { color: var(--status-error); }
</style>
