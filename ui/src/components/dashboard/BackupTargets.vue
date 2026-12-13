<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, idempotencyKey } from '@floatlab/client'
import type { HttpApi, components, BackupApi, BackupRestoreApi, BackupTarget, Node, Stack } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiDropdown from '../UiDropdown.vue'
import UiPlateCard from '../UiPlateCard.vue'
import { transferStatus } from '../../dashboard/protection'
import StandaloneRestore from './StandaloneRestore.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
const props = defineProps<{ api: BackupApi & Partial<BackupRestoreApi & HttpApi>; stacks: Stack[]; nodes: Node[] }>()
const emit = defineEmits<{ restored: []; unauthorized: [] }>()
const stack = ref('')
const dataset = ref('')
const node = ref('')
const schedule = ref('h/24 d/28')
const targets = ref<BackupTarget[]>([])
const deadlines = [
  ['start_grace_seconds', 'Start grace'], ['completion_budget_seconds', 'Completion budget'],
  ['warning_age_seconds', 'Warning age'], ['max_age_seconds', 'Maximum age'],
] as const
const policy = ref<Record<string, string>>({})
const override = ref(false)
const savedTarget = computed(() => targets.value.find(target => target.dataset === dataset.value && target.node_id === node.value))
function loadPolicy() {
  const target = savedTarget.value
  if (target) schedule.value = target.schedule
  policy.value = Object.fromEntries(deadlines.map(([key]) => [key, String(target?.monitoring_policy?.[key] ?? '')]))
  override.value = false
}
watch([stack, dataset, node], loadPolicy)
function report(cause: unknown) {
  if (cause instanceof ApiError && cause.status === 401) emit('unauthorized')
  else error.value = cause instanceof Error ? cause.message : 'Backup request failed'
}
const verification = ref<components['schemas']['ReplicationVerification']>()
async function verify(target: BackupTarget) {
  if (busy.value || !props.api.request) return
  const version = ++generation
  busy.value = true
  verification.value = undefined
  error.value = ''
  try {
    const query = new globalThis.URLSearchParams({ dataset: target.dataset, dest_node_id: target.node_id })
    const result = await props.api.request(`/storage/replication/${encodeURIComponent(stack.value)}/verification?${query}`)
    if (active && generation === version) verification.value = result as components['schemas']['ReplicationVerification']
  } catch (cause) { if (active && generation === version) report(cause) }
  finally { if (active && generation === version) busy.value = false }
}
const history = ref<Record<string, unknown>[]>([])
const busy = ref(false)
const error = ref('')
const writable = computed(() => !props.stacks.find(item => item.id === stack.value)?.replica)
const selectedStack = computed(() => props.stacks.find(item => item.id === stack.value))
const restoreApi = computed(() => props.api.listBackups && props.api.getBackupConfig && props.api.restoreBackup ? props.api as BackupRestoreApi : undefined)
let generation = 0
let active = true
let poll: ReturnType<typeof setInterval> | undefined
watch(() => props.stacks, stacks => { if (stacks.length === 1 && stack.value !== stacks[0]!.id) stack.value = stacks[0]!.id })
async function refresh() {
  verification.value = undefined
  const version = ++generation
  if (!stack.value) { targets.value = []; history.value = []; return }
  busy.value = true; error.value = ''
  try {
    const [current, jobs] = await Promise.all([props.api.listBackupTargets(stack.value), props.api.listReplication(stack.value)])
    if (active && version === generation) { targets.value = current; history.value = jobs }
  } catch (cause) { if (active && version === generation) report(cause) }
  finally { if (active && version === generation) busy.value = false }
}
async function change(action: 'save' | 'remove' | 'run', target?: BackupTarget) {
  if (busy.value || !stack.value || !writable.value) return
  const version = ++generation
  busy.value = true; error.value = ''
  const id = stack.value
  const selected = target ?? {
    dataset: dataset.value, node_id: node.value, schedule: schedule.value,
    ...(override.value ? { monitoring_policy: Object.fromEntries(deadlines
      .filter(([key]) => policy.value[key])
      .map(([key]) => [key, Number(policy.value[key])])) } : {}),
  }
  try {
    const key = idempotencyKey()
    if (action === 'save') await props.api.putBackupTarget(id, selected, key)
    else if (action === 'remove') await props.api.removeBackupTarget(id, selected, key)
    else await props.api.triggerReplication(id, selected.node_id, selected.dataset, key)
    if (active && version === generation) { busy.value = false; await refresh() }
  } catch (cause) { if (active && version === generation) report(cause) }
  finally { if (active && version === generation) busy.value = false }
}
watch(stack, () => { dataset.value = ''; void refresh() })
onMounted(() => { if (props.stacks.length === 1) stack.value = props.stacks[0]!.id; poll = setInterval(() => { if (!busy.value && document.visibilityState === 'visible' && history.value.some(job => ['running', 'idle', 'pending'].includes(String(job.state)))) void refresh() }, 5_000) })
onBeforeUnmount(() => { active = false; generation++; clearInterval(poll) })
</script>
<template>
  <section aria-label="Backup destinations" class="backup-targets">
    <h2>Backup destinations</h2>
    <label>App <UiSelect v-model="stack" :disabled="busy" :options="stacks.map(item => ({ value: item.id, label: item.name }))" /></label>
    <template v-if="stack">
      <p>Backups receive read-only datasets. Replication rolls back destination-only changes automatically.</p>
      <label>Dataset <UiInput v-model="dataset" :disabled="busy" placeholder="floatlab/app/data" /></label>
      <label>Destination <UiSelect v-model="node" :disabled="busy" :options="nodes.filter(item => item.id !== stacks.find(app => app.id === stack)?.primary_node).map(item => ({ value: item.id, label: item.name }))" /></label>
      <label>Schedule and retention <UiInput v-model="schedule" :disabled="busy" /></label>
      <details>
        <summary>Monitoring deadlines</summary>
        <p>Times are in seconds. Blank or zero values inherit the built-in rule.</p>
        <label v-for="[key, label] in deadlines" :key="key">{{ label }}
          <UiInput v-model="policy[key]" variant="field" type="number" min="0" step="1" :disabled="busy || !writable" @update:model-value="override = true" />
        </label>
        <UiButton variant="soft" :disabled="busy || !writable" @click="policy = {}; override = true">Use rule defaults</UiButton>
      </details>
      <UiPlateCard kind="backup" label="Save backup target" :disabled="busy || !writable || !dataset || !node || !schedule" @click="change('save')" />
      <UiButton :disabled="busy" @click="refresh">Refresh backups</UiButton>
      <ul>
        <li v-for="target in targets" :key="target.dataset + target.node_id">
          {{ target.dataset }} → {{ nodes.find(item => item.id === target.node_id)?.name ?? target.node_id }} · {{ target.schedule }} · {{ target.enabled ? 'Enabled' : target.cleanup_pending ? 'Cleanup pending' : 'Removed' }}
          <UiButton v-if="target.enabled && writable" variant="plain" :disabled="busy" @click="dataset = target.dataset; node = target.node_id; loadPolicy()">Edit target</UiButton>
          <UiButton v-if="target.enabled && api.request" variant="plain" :disabled="busy" @click="verify(target)">Verify replica</UiButton>
          <section v-if="verification && verification.dataset === target.dataset && verification.dest_node_id === target.node_id" class="verification" aria-label="Replica verification">
            <strong role="status">{{ verification.verified ? 'Snapshot and destination properties verified' : 'Replica verification failed' }}</strong>
            <dl>
              <dt>Held snapshot</dt><dd>{{ verification.snapshot }}</dd>
              <dt>Source GUID</dt><dd>{{ verification.source_guid }}</dd>
              <dt>Destination GUID</dt><dd>{{ verification.dest_guid || 'Snapshot missing' }}</dd>
              <dt>Destination</dt><dd>{{ verification.dest_dataset }}</dd>
              <dt>Read-only</dt><dd>{{ verification.readonly ? 'Yes' : 'No' }}</dd>
              <dt>Mountpoint</dt><dd>{{ verification.mountpoint }} (expected none)</dd>
              <dt>Backup source</dt><dd>{{ verification.backup_source || 'Unset' }} (expected {{ verification.source_node_id }})</dd>
            </dl>
          </section>
          <p v-if="target.error" role="alert">{{ target.error }}</p>
          <UiDropdown v-if="target.enabled" :label="`Backup actions for ${target.dataset}`" :heading="target.dataset" :items="[{id: 'run', label: 'Replicate now', disabled: busy || !writable}, {id: 'remove', label: 'Remove target', disabled: busy || !writable}]" @select="name => change(name as 'run' | 'remove', target)">
            <template #trigger="{ toggle, open, controls }"><UiPlateCard kind="backup" v-bind="transferStatus(history.filter(job => job.dest_node_id === target.node_id && job.dataset === target.dataset), 'Scheduled')" :host="nodes.find(item => item.id === target.node_id)?.name ?? target.node_id" :host-health="nodes.find(item => item.id === target.node_id)?.status" aria-haspopup="menu" :aria-expanded="open" :aria-controls="controls" @click="toggle" /></template>
          </UiDropdown>
        </li>
      </ul>
      <p v-if="!targets.length && !busy">No backup targets configured</p>
      <ul aria-label="Replication history"><li v-for="job in history" :key="String(job.id)"><UiPlateCard kind="backup" v-bind="transferStatus([job])" :host="nodes.find(item => item.id === job.dest_node_id)?.name ?? String(job.dest_node_id ?? '')" disabled /> {{ job.dataset }}<span v-if="job.error"> · {{ job.error }}</span></li></ul>
      <StandaloneRestore v-if="restoreApi && selectedStack" :key="stack" :api="restoreApi" :nodes="nodes" :stack="selectedStack" @restored="emit('restored')" @unauthorized="emit('unauthorized')" />
    </template>
    <p v-if="busy" role="status">Checking backups…</p>
    <p v-if="error" role="alert">{{ error }}</p>
  </section>
</template>
<style scoped>
.backup-targets { display: grid; gap: 12px; }
.verification dl { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: var(--space-2); overflow-wrap: anywhere; }
.verification dd { margin: 0; }
summary { cursor: pointer; }
details label { margin-block: var(--space-2); }
label { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
</style>
