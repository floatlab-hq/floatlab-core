<script setup lang="ts">
import { ref, watch } from 'vue'
import { ApiError, type components, type BackupRestoreApi, type HttpApi, type Node, type Operation, type RaftHealth, type Stack } from '@floatlab/client'
import { formatStorage } from '../../dashboard/format-storage'
import StandaloneRestore from './StandaloneRestore.vue'
import UiTabs from '../UiTabs.vue'
import UiButton from '../UiButton.vue'
import UiSwitch from '../UiSwitch.vue'
import UiInput from '../UiInput.vue'
import { mutate, useManagementRequest } from './management'

type Schema = components['schemas']
const props = defineProps<{ api: HttpApi; restoreApi?: BackupRestoreApi; nodes: Node[]; stacks: Stack[] }>()
const emit = defineEmits<{ unauthorized: []; restored: [] }>()
const { run, error, busy, notice } = useManagementRequest(() => emit('unauthorized'))
const tab = ref('health')
const tabs = [
  { id: 'health', label: 'Health' }, { id: 'upgrades', label: 'App upgrades' },
  { id: 'storage', label: 'Storage' }, { id: 'failover', label: 'Failover' }, { id: 'operations', label: 'Operations' },
]
const health = ref<Schema['HealthStatus']>()
const readiness = ref<Schema['ReadinessStatus']>()
const raft = ref<RaftHealth>()
const start = ref('')
const end = ref('')
const pools = ref<Schema['ZfsPool'][]>([])
const faults = ref<Schema['ZfsFault'][]>([])
const includeCleared = ref(false)
const failovers = ref<(Schema['FailoverStatus'] & { lifecycle_state?: string })[]>([])
const operationId = ref('')
const operation = ref<Operation>()
const host = (id: string) => props.nodes.find(node => node.id === id)?.name ?? id
const app = (id: string) => props.stacks.find(stack => stack.id === id)?.name ?? id
const upgradePath = '/settings/workload-upgrades'

function refresh() {
  return run(async () => {
    switch (tab.value) {
      case 'health':
        health.value = await props.api.request('/health') as Schema['HealthStatus']
        raft.value = await props.api.request('/health/raft') as RaftHealth
        readiness.value = await props.api.request('/health/ready').catch(cause => {
          if (cause instanceof ApiError && cause.status === 503 && cause.details) return cause.details
          throw cause
        }) as Schema['ReadinessStatus']
        break
      case 'upgrades': {
        const result = await props.api.request(upgradePath) as Schema['WorkloadUpgradeSettings']
        start.value = result.window.slice(0, 5)
        end.value = result.window.slice(6)
        break
      }
      case 'storage':
        pools.value = await props.api.request('/storage/pools') as Schema['ZfsPool'][]
        faults.value = await props.api.request('/storage/faults?include_cleared=' + includeCleared.value) as Schema['ZfsFault'][]
        break
      case 'failover':
        failovers.value = await props.api.request('/failover/status') as Schema['FailoverStatus'][]
        break
      case 'operations':
        operation.value = undefined
        if (operationId.value.trim()) operation.value = await props.api.request('/operations/' + encodeURIComponent(operationId.value.trim())) as Operation
    }
  })
}
watch(tab, refresh, { immediate: true })

function saveWindow() {
  return run(async () => {
    if (!start.value || !end.value || start.value === end.value) throw new Error('Choose different start and end times.')
    await mutate(props.api, upgradePath, 'PUT', { window: start.value + '-' + end.value })
    notice.value = 'Upgrade window saved.'
  })
}
function checkPool(pool: Schema['ZfsPool']) {
  return run(async () => {
    const path = '/storage/pools/' + encodeURIComponent(pool.node_id) + '/' + encodeURIComponent(pool.name)
    Object.assign(pool, await props.api.request(path))
  })
}
</script>

<template>
  <UiTabs v-model="tab" label="System settings" :tabs="tabs.map(item => ({ ...item, disabled: busy && item.id !== tab }))">
    <UiButton v-if="tab !== 'operations'" variant="surface" :disabled="busy" @click="refresh">Refresh</UiButton>
    <p v-if="busy" role="status">Working…</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <template v-if="tab === 'health'">
      <dl v-if="health">
        <dt>Management</dt><dd>{{ health.status }} · {{ health.version }} {{ health.git_commit }}</dd>
        <dt>Uptime</dt><dd>{{ health.uptime_seconds }} seconds</dd>
        <template v-if="health.required_host">
          <dt>Host versions</dt><dd>{{ health.required_host.min_host_version }} to below {{ health.required_host.max_host_version }}</dd>
        </template>
      </dl>
      <template v-if="readiness">
        <h3>{{ readiness.ready ? 'Ready' : 'Not ready' }}</h3>
        <dl>
          <template v-for="(check, name) in readiness.checks" :key="name">
            <dt>{{ name }}</dt><dd :class="{ failed: !check.ok }">{{ check.ok ? 'Healthy' : 'Failed' }} {{ check.error }}</dd>
          </template>
        </dl>
      </template>
      <template v-if="raft">
        <h3>Raft</h3>
        <dl>
          <dt>State</dt><dd>{{ raft.state }}</dd>
          <dt>Leader</dt><dd>{{ raft.leader || 'No leader' }}</dd>
          <dt>Peers</dt><dd>{{ raft.peers?.join(', ') || 'No peers' }}</dd>
          <dt>Commit / applied / log</dt><dd>{{ raft.commit_index }} / {{ raft.applied_index ?? '—' }} / {{ raft.last_log_index }}</dd>
        </dl>
      </template>
    </template>
    <form v-else-if="tab === 'upgrades'" @submit.prevent="saveWindow">
      <h3>Automatic app upgrades</h3>
      <p>Upgrades can start daily in the primary appliance’s time zone, up to but excluding the end time. The window can cross midnight.</p>
      <label>Start <UiInput v-model="start" variant="field" type="time" required :disabled="busy" /></label>
      <label>End <UiInput v-model="end" variant="field" type="time" required :disabled="busy" /></label>
      <UiButton type="submit" variant="primary" :disabled="busy || !start || !end">Save window</UiButton>
    </form>
    <template v-else-if="tab === 'storage'">
      <details v-if="restoreApi">
        <summary>Restore from backup without an existing app</summary>
        <StandaloneRestore :api="restoreApi" :nodes="nodes" @restored="emit('restored')" @unauthorized="emit('unauthorized')" />
      </details>
      <h3>ZFS pools</h3>
      <p v-if="!busy && !error && !pools.length">No pools reported by reachable hosts.</p>
      <section v-for="pool in pools" :key="pool.node_id + '/' + pool.name">
        <strong>{{ host(pool.node_id) }} · {{ pool.name }} · {{ pool.state }}</strong>
        <p>{{ formatStorage(pool.alloc_bytes) }} of {{ formatStorage(pool.size_bytes) }} used · {{ formatStorage(pool.free_bytes) }} free</p>
        <p v-for="device in pool.vdevs" :key="device.name">{{ device.name }} · {{ device.type }} · {{ device.state }}</p>
        <p v-if="pool.scrub">Scrub {{ pool.scrub.state }} · {{ formatStorage(pool.scrub.repaired_bytes) }} repaired · {{ pool.scrub.errors }} errors</p>
        <UiButton variant="soft" :disabled="busy" @click="checkPool(pool)">Check devices and scrub</UiButton>
      </section>
      <h3>Storage faults</h3>
      <label>Include cleared faults <UiSwitch v-model="includeCleared" label="Include cleared faults" :disabled="busy" @update:model-value="refresh" /></label>
      <p v-if="!busy && !error && !faults.length">No matching faults</p>
      <section v-for="fault in faults" :key="fault.id">
        <strong>{{ fault.severity }} · {{ host(fault.node_id) }} · {{ fault.pool }} {{ fault.vdev }}</strong>
        <p>{{ fault.message }}</p>
        <p>Detected {{ fault.detected_at }} · {{ fault.cleared_at ? 'Cleared ' + fault.cleared_at : 'Active' }}</p>
      </section>
    </template>
    <template v-else-if="tab === 'failover'">
      <p v-if="!busy && !error && !failovers.length">No failover records</p>
      <section v-for="item in failovers" :key="item.stack_id">
        <strong>{{ app(item.stack_id) }} · {{ item.state }}</strong>
        <p>{{ item.lifecycle_state }} {{ item.current_step_name }} · {{ item.triggered_by }} {{ item.started_at }}</p>
        <p v-if="item.error" role="alert">{{ item.error }}</p>
      </section>
    </template>
    <form v-else @submit.prevent="refresh">
      <label>Operation ID <UiInput v-model="operationId" variant="field" required :disabled="busy" /></label>
      <UiButton type="submit" :disabled="busy || !operationId.trim()">Check operation</UiButton>
      <dl v-if="operation">
        <dt>Operation</dt><dd>{{ operation.operation_id }}</dd>
        <dt>Action</dt><dd>{{ operation.action }} · {{ operation.actor }}</dd>
        <template v-if="operation.stack_id"><dt>App</dt><dd>{{ app(operation.stack_id) }}</dd></template>
        <dt>State</dt><dd>{{ operation.state }} {{ operation.checkpoint }}</dd>
        <dt>Updated</dt><dd>{{ operation.updated_at }}</dd>
      </dl>
      <p v-if="operation?.error" role="alert">{{ operation.error }}</p>
    </form>
  </UiTabs>
</template>
<style scoped>
summary { cursor: pointer; margin-block: var(--space-4); color: var(--omarchy-accent); }
h3 { margin-top: var(--space-5); font-size: var(--text-subheading); }
dl { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: var(--space-3); overflow-wrap: anywhere; }
dd { margin: 0; color: var(--text-primary); }
label { display: flex; gap: var(--space-3); flex-wrap: wrap; align-items: center; margin-block: var(--space-3); }
section { overflow-wrap: anywhere; padding-block: var(--space-3); border-bottom: 1px solid var(--line); }
.failed, [role="alert"] { color: var(--status-error); }
</style>
