<script lang="ts">
export type RestorePoint = { nodeId: string; dataset: string; snapshot: string }
// Restore accepts only automated snapshot names (pkg/store/timestamp.go).
export const isManagedSnapshot = (name: string) => /^fl-[0-9A-HJKMNP-TV-Z]{6}$/.test(name)
</script>
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { backupRestoreDatasets, idempotencyKey, type BackupRestoreApi, type BackupRestoreRequest, type Node, type Stack } from '@floatlab/client'
import { readPlacement } from '../../compose/placement'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiPlateCard from '../UiPlateCard.vue'
import UiSelect from '../UiSelect.vue'
import UiSwitch from '../UiSwitch.vue'
import UiTextarea from '../UiTextarea.vue'
import { useManagementRequest } from './management'

const props = defineProps<{ api: BackupRestoreApi; nodes: Node[]; stack?: Stack; prefill?: RestorePoint }>()
const emit = defineEmits<{ restored: []; unauthorized: [] }>()
const { run, busy, error, notice } = useManagementRequest(() => emit('unauthorized'))
const originalHost = ref('')
const manualId = ref('')
const originalApp = ref('')
const source = computed(() => props.stack?.primary_node || originalHost.value || manualId.value.trim())
const appId = computed(() => props.stack?.id || originalApp.value.trim())
const backupNode = ref(props.prefill?.nodeId ?? '')
const compose = ref('')
const destination = ref('')
const name = ref('')
const common = ref('')
const individual = ref(false)
type Option = { value: string; label: string }
const mounts = ref<{ dataset: string; options: Option[]; selected: string }[]>([])
const hosts = computed(() => props.nodes.map(node => ({ value: node.id, label: node.name })))
const restoreNodes = computed(() => {
  const placement = readPlacement(compose.value || props.stack?.compose_file || '') ?? []
  const order = new Map(placement.filter(item => item.role === 'backup').map((item, index) => [item.name, index]))
  return [...hosts.value].sort((left, right) => (order.get(left.label) ?? order.size) - (order.get(right.label) ?? order.size))
})
const shared = computed(() => mounts.value[0]?.options.filter(({ value }) =>
  mounts.value.every(mount => mount.options.some(item => item.value === value))) ?? [])
const ready = computed(() => !busy.value && name.value.trim() && destination.value && mounts.value.length &&
  mounts.value.every(mount => mount.options.some(option => option.value === (individual.value ? mount.selected : common.value))))
let retry: { signature: string; key: string } | undefined
let cachedCompose = ''
let active = true
onBeforeUnmount(() => { active = false })
onMounted(() => { if (props.prefill) void loadPoints() })

function resetPoints() {
  mounts.value = []
  common.value = notice.value = error.value = ''
  individual.value = false
}
watch([compose, source, backupNode], resetPoints, { flush: 'sync' })
watch(originalApp, () => {
  if (compose.value === cachedCompose) compose.value = ''
  resetPoints()
})

function loadPoints() {
  if (!source.value || !backupNode.value || (!compose.value.trim() && !appId.value)) return
  return run(async () => {
    resetPoints()
    if (!compose.value.trim()) {
      cachedCompose = await props.api.getBackupConfig(appId.value)
      compose.value = cachedCompose
    }
    if (!active) return
    const sourceId = source.value
    const datasets = backupRestoreDatasets(compose.value)
    const results = await Promise.all(datasets.map(async dataset => {
      const items = await props.api.listBackups({ node_id: backupNode.value, source_node_id: sourceId, dataset })
      const options = (items ?? []).filter(item => isManagedSnapshot(item.name))
        .map(item => ({ value: item.name, label: item.created_at ? item.name + ' · ' + new Date(item.created_at).toLocaleString() : item.name }))
        .sort((left, right) => right.value.localeCompare(left.value))
      return { dataset, options, selected: '' }
    }))
    if (!active || sourceId !== source.value) return
    mounts.value = results
    if (!shared.value.length) individual.value = results.every(result => result.options.length > 0)
    const point = props.prefill
    if (!point || point.nodeId !== backupNode.value) return
    const includesPoint = (mount: typeof results[number]) => mount.options.some(option => option.value === point.snapshot)
    if (!results.some(mount => mount.dataset === point.dataset && includesPoint(mount))) {
      error.value = 'The selected snapshot is unavailable for this configuration. Check the writable mounts and choose a recovery point.'
      return
    }
    if (results.every(includesPoint)) common.value = point.snapshot
    else individual.value = true
    for (const mount of mounts.value) {
      if (includesPoint(mount)) mount.selected = point.snapshot
    }
  })
}

function restore() {
  if (!ready.value) return
  const request: BackupRestoreRequest = {
    name: name.value.trim(), source_node_id: source.value, backup_node_id: backupNode.value,
    destination_node_id: destination.value, compose_file: compose.value,
    snapshots: mounts.value.map(mount => ({ dataset: mount.dataset, snapshot: individual.value ? mount.selected : common.value })),
  }
  const signature = JSON.stringify(request)
  if (retry?.signature !== signature) retry = { signature, key: idempotencyKey() }
  const key = retry.key
  return run(async () => {
    const result = await props.api.restoreBackup(request, key)
    if (!active) return
    retry = undefined
    name.value = ''
    notice.value = 'Restore and start queued. Track the new app in the dashboard.'
    if (result.operation_id) notice.value += ' Operation ID ' + result.operation_id
    emit('restored')
  })
}
</script>

<template>
  <section aria-label="Restore backup" class="restore">
    <h3>{{ stack ? 'Restore a separate app' : 'Restore from backup' }}</h3>
    <template v-if="!stack">
      <p>Restore an app even if the original host is offline or the app has been removed. Choose the original host or enter its ID from the backup path.</p>
      <label>Original host <UiSelect v-model="originalHost" :options="hosts" aria-label="Original host" :disabled="busy" /></label>
      <label v-if="!originalHost">Original host ID <UiInput v-model="manualId" variant="field" aria-label="Original host ID" :disabled="busy" /></label>
      <label>Original app ID (optional) <UiInput v-model="originalApp" variant="field" aria-label="Original app ID" :disabled="busy" /></label>
    </template>
    <label>Backup host <UiSelect v-model="backupNode" aria-label="Restore backup node" :disabled="busy" :options="restoreNodes" /></label>
    <p>Paste the original Compose file, including its name and writable mounts. Leave blank to fetch the latest saved configuration by app ID. Check that it matches the backup.</p>
    <label>Compose <UiTextarea v-model="compose" aria-label="Restore Compose" :disabled="busy" rows="8" /></label>
    <UiButton variant="outline" :disabled="busy || !source || !backupNode || (!compose.trim() && !appId)" @click="loadPoints">Load restore points</UiButton>
    <p v-if="mounts.length && !shared.length" role="alert">No common snapshot covers every writable mount. Check the backup host and Compose file.</p>
    <ul v-if="mounts.length">
      <li v-for="mount in mounts" :key="mount.dataset">{{ mount.dataset }} · {{ mount.options.length }} managed snapshots</li>
    </ul>
    <div v-if="mounts.length > 1 && shared.length" class="choice">
      <span>Choose a snapshot per mount</span>
      <UiSwitch v-model="individual" label="Choose a snapshot per mount" :disabled="busy" />
    </div>
    <template v-if="individual">
      <p>Snapshots from different times can leave app data inconsistent. Choose matching recovery points where possible.</p>
      <label v-for="mount in mounts" :key="mount.dataset">{{ mount.dataset }}
        <UiSelect v-model="mount.selected" :options="mount.options" :aria-label="mount.dataset" :disabled="busy" />
      </label>
    </template>
    <label v-else>Snapshot <UiSelect v-model="common" aria-label="Restore snapshot" :disabled="busy || !shared.length" :options="shared" /></label>
    <label>Run on host <UiSelect v-model="destination" aria-label="Restore destination node" :disabled="busy" :options="hosts" /></label>
    <label>New app name <UiInput v-model="name" variant="field" aria-label="Restored app name" :disabled="busy" /></label>
    <p>Submit from the destination host. This creates and starts a new app without its previous backup and failover assignments. Existing datasets are preserved.</p>
    <UiPlateCard kind="backup" label="Restore and start" :disabled="!ready" @click="restore" />
    <p v-if="busy" role="status">Working…</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
  </section>
</template>

<style scoped>
.restore, label { display: grid; gap: var(--space-2); overflow-wrap: anywhere; }
h3 { margin-block: var(--space-4) var(--space-2); font-size: var(--text-subheading); }
p, ul { margin: 0; font-size: var(--text-status); }
.choice { display: flex; align-items: center; gap: var(--space-3); }
.restore > button { justify-self: start; }
[role="alert"] { color: var(--status-error); }
</style>
