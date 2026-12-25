<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import type { Node, LogLine, NodeStats, components, HttpApi, HostNetworkApi, Stack, UpdateApi } from '@floatlab/client'
import { latest, percentage } from '../../dashboard/live'
import { formatStorage } from '../../dashboard/format-storage'
import type { HostItem, DirectoryApp, PoolSummary, StorageDataset } from '../../dashboard/types'
import DetailPanel from '../DetailPanel.vue'
import UiTabs from '../UiTabs.vue'
import HostRegistration from './HostRegistration.vue'
import HostNetworkSettings from './HostNetworkSettings.vue'
import ApplianceUpdates from './ApplianceUpdates.vue'
import UiButton from '../UiButton.vue'
import { useManagementRequest } from './management'
import AppDirectory from './AppDirectory.vue'
import { IconServer } from '@tabler/icons-vue'
import ResourceTrack from '../ResourceTrack.vue'
const props = defineProps<{
  node: Node
  host?: HostItem
  api?: HttpApi
  networkApi?: HostNetworkApi
  updateApi?: UpdateApi
  apps: DirectoryApp[]
  loadDatasets?: (node: Node) => Promise<StorageDataset[] | undefined>
  loadPool?: (node: Node) => Promise<PoolSummary | undefined>
  stats?: NodeStats
  logs?: LogLine[]
  loading?: boolean
}>()
const emit = defineEmits<{ close: []; changed: []; unauthorized: []; openApp: [id: string]; command: [id: string, action: string] }>()
const diagnostics = ref<components['schemas']['ServiceDiagnostics']>()
const eventSources = [['control_logs', 'Docker control logs'], ['journal', 'System journal']] as const
watch(() => props.node.id, () => { diagnostics.value = undefined })
function inspectServices() {
  const id = props.node.id
  return run(async () => {
    diagnostics.value = undefined
    const report = await props.api!.request('/nodes/' + encodeURIComponent(id) + '/diagnostics')
    if (props.node.id === id) diagnostics.value = report as components['schemas']['ServiceDiagnostics']
  })
}
const health = ref<components['schemas']['NodeHealth']>()
const assignments = ref<{ id: string; name: string; state: string; role: string }[]>()
const { busy, error, run } = useManagementRequest(() => emit('unauthorized'))
function checkHost(kind: 'health' | 'stacks') {
  return run(async () => {
    const data = await props.api!.request('/nodes/' + encodeURIComponent(props.node.id) + '/' + kind)
    if (kind === 'health') {
      health.value = data as components['schemas']['NodeHealth']
    } else {
      // Older controllers return assignment summaries instead of full stack views.
      const stacks = data as (Stack | { stack_id: string; stack_name: string; role: string; state: string })[]
      assignments.value = stacks.map(stack => 'stack_id' in stack
        ? { id: stack.stack_id, name: stack.stack_name, role: stack.role, state: stack.state }
        : { ...stack, role: stack.primary_node === props.node.id ? 'primary' : 'secondary' })
    }
  })
}
const tab = ref('overview')
const tabs = computed(() => [
  'overview', 'apps', 'storage', 'logs', 'metrics',
  ...(props.api ? ['diagnostics', 'settings'] : []),
  ...(props.networkApi ? ['network'] : []),
  ...(props.updateApi ? ['updates'] : []),
].map(id => ({ id, label: id[0]!.toUpperCase() + id.slice(1) })))
const pool = ref<PoolSummary>()
const poolLoading = ref(false)
watch(tab, async active => {
  if (active !== 'storage' || !props.loadPool || poolLoading.value) return
  poolLoading.value = true
  try {
    pool.value = await props.loadPool(props.node)
  } catch {
    pool.value = undefined
  } finally {
    poolLoading.value = false
  }
})
const datasetGroup = useId()
const datasets = ref<StorageDataset[]>()
const datasetsLoading = ref(false)
watch(tab, async active => {
  if (active !== 'storage' || !props.loadDatasets || datasetsLoading.value) return
  datasetsLoading.value = true
  try {
    datasets.value = await props.loadDatasets(props.node)
  } catch {
    datasets.value = undefined
  } finally {
    datasetsLoading.value = false
  }
})
type MetricPoint = components['schemas']['MetricPoint']
const metrics = computed(() => {
  const series = props.stats?.series
  if (!series) return []
  const cpu = latest(series.cpu_usage_percent)
  const used = latest(series.memory_used_bytes)
  const total = latest(series.memory_total_bytes)
  const capacity = new Map(series.memory_total_bytes?.points.map(point => [point.ts, point.value]))
  const memoryPoints = (series.memory_used_bytes?.points ?? []).flatMap(({ ts, value }) => {
    const usedPercent = percentage(value, capacity.get(ts))
    return usedPercent === undefined ? [] : [{ ts, value: usedPercent }]
  })
  const result = []
  if (cpu !== undefined) result.push({
    label: 'CPU usage', summary: `${cpu.toFixed(1)}%`, trend: metricTrend(series.cpu_usage_percent?.points ?? []),
  })
  if (used !== undefined) result.push({
    label: 'Memory used',
    summary: total === undefined ? formatStorage(used) : `${formatStorage(used)} / ${formatStorage(total)}`,
    trend: metricTrend(memoryPoints),
  })
  return result
})
const timeLabel = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })
function metricTrend(points: MetricPoint[]) {
  const samples = points.filter(point => Number.isFinite(point.value) && Number.isFinite(point.ts))
  const start = samples[0]?.ts
  const end = samples.at(-1)?.ts
  if (start === undefined || end === undefined || start >= end) return
  return {
    points: samples.map(({ ts, value }) => `${(ts - start) / (end - start) * 320},${100 - Math.max(0, Math.min(100, value))}`).join(' '),
    start: timeLabel.format(start),
    end: timeLabel.format(end),
  }
}
</script>
<template>
  <DetailPanel :title="node.name" @close="$emit('close')">
    <template #identity><IconServer :size="25" aria-hidden="true" /></template>
    <div v-if="host" class="host-resources">
      <div v-for="(value, name) in { CPU: host.cpu, Memory: host.memory, Disk: host.disk }" :key="name">
        {{ name }} <strong>{{ typeof value === 'number' ? Math.round(value) + '%' : value ?? '—' }}</strong>
        <ResourceTrack v-if="value !== undefined && Number.isFinite(parseFloat(String(value)))" slim :percent="parseFloat(String(value))" />
      </div>
    </div>
    <UiTabs v-model="tab" :tabs="tabs" label="Host detail">
      <template #default="{ active }">
        <template v-if="active === 'overview'">
          <dl>
            <dt>Node ID</dt><dd>{{ node.id }}</dd>
            <dt>Status</dt><dd>{{ node.status }}</dd><dt>Hostname</dt><dd>{{ node.hostname }}</dd>
            <dt>Role</dt><dd>{{ node.role }}</dd><dt>Addresses</dt><dd>{{ node.addresses.map(address => address.address).join(', ') || '—' }}</dd>
            <dt>OS</dt><dd>{{ node.os_version || '—' }}</dd><dt>Kernel</dt><dd>{{ node.kernel_version || '—' }}</dd>
          </dl>
          <UiButton v-if="api" variant="surface" :disabled="busy" @click="checkHost('health')">Check host health</UiButton>
          <dl v-if="health">
            <dt>Connection</dt><dd>{{ health.status }} · {{ health.latency_ms }} ms</dd>
            <template v-if="health.compatibility">
              <dt>Host version</dt><dd>{{ health.compatibility.host_version || 'Unknown' }} · {{ health.compatibility.status }}</dd>
              <dt>Required</dt><dd>{{ health.compatibility.required.min_host_version }} to below {{ health.compatibility.required.max_host_version }}</dd>
              <template v-if="health.compatibility.error"><dt>Issue</dt><dd>{{ health.compatibility.error }}</dd></template>
            </template>
          </dl>
        </template>
        <template v-else-if="active === 'apps'">
          <AppDirectory :apps="apps" compact @open="emit('openApp', $event)" @command="(id, action) => emit('command', id, action)" />
          <UiButton v-if="api" variant="surface" :disabled="busy" @click="checkHost('stacks')">Check app assignments</UiButton>
          <p v-if="assignments && !assignments.length">No apps assigned</p>
          <dl v-if="assignments?.length">
            <template v-for="item in assignments" :key="item.id">
              <dt><UiButton variant="plain" @click="emit('openApp', item.id)">{{ item.name }}</UiButton></dt>
              <dd>{{ item.role }} · {{ item.state }}</dd>
            </template>
          </dl>
        </template>
        <template v-else-if="active === 'diagnostics' && api">
          <UiButton variant="surface" :disabled="busy" @click="inspectServices">{{ busy ? 'Checking services…' : 'Check services' }}</UiButton>
          <template v-if="diagnostics">
            <h2>Services</h2>
            <dl>
              <template v-for="service in diagnostics.services" :key="service.name">
                <dt>{{ service.name }}</dt><dd>{{ service.state }}</dd>
              </template>
            </dl>
            <h2>Network</h2>
            <dl v-if="diagnostics.network">
              <dt>IPv4</dt><dd>{{ diagnostics.network.config.ipv4.mode }} {{ diagnostics.network.config.ipv4.address }}</dd>
              <dt>Live addresses</dt><dd>{{ diagnostics.network.live.addresses?.join(', ') || 'None' }}</dd>
              <dt>Gateways</dt><dd>{{ diagnostics.network.live.gateways?.join(', ') || 'None' }}</dd>
              <dt>Configured DNS</dt><dd>{{ diagnostics.network.config.dns_servers?.join(', ') || 'Automatic' }}</dd>
              <dt>Live DNS</dt><dd>{{ diagnostics.network.live.dns_servers?.join(', ') || 'None' }}</dd>
            </dl>
            <p v-else>Network configuration unavailable</p>
            <p>Up to 40 recent events per log. Sensitive details are omitted.</p>
            <details v-for="[key, title] in eventSources" :key="key">
              <summary>{{ title }}</summary>
              <pre v-if="diagnostics[key]?.length">{{ diagnostics[key].map(entry => `${entry.time} ${entry.service} · ${entry.event}`).join('\n') }}</pre>
              <p v-else>{{ diagnostics[key] ? 'No recent events' : 'Log unavailable' }}</p>
            </details>
          </template>
        </template>
        <HostRegistration v-else-if="active === 'settings' && api" :api="api" :node="node" @changed="emit('changed')" @removed="emit('close'); emit('changed')" @unauthorized="emit('unauthorized')" />
        <HostNetworkSettings v-else-if="active === 'network' && networkApi" :key="node.id" :api="networkApi" :node="node" @changed="emit('changed')" @unauthorized="emit('unauthorized')" />
        <ApplianceUpdates v-else-if="active === 'updates' && updateApi" :api="updateApi" :node-id="node.id" />
        <template v-else-if="active === 'storage'">
          <h2>{{ pool?.name || node.zfs_pool || 'ZFS pool' }}</h2>
          <dl v-if="pool">
            <dt>Health</dt><dd>{{ pool.state }}</dd>
            <dt>Capacity</dt><dd>{{ formatStorage(pool.size_bytes) }}</dd>
            <dt>Used</dt><dd>{{ formatStorage(pool.alloc_bytes) }}</dd>
            <dt>Free</dt><dd>{{ formatStorage(pool.free_bytes) }}</dd>
          </dl>
          <p v-else-if="poolLoading" role="status">Loading storage…</p>
          <p v-else>Storage metrics unavailable</p>
          <section aria-label="Datasets">
            <h3>Datasets</h3>
            <p v-if="datasetsLoading" role="status">Loading datasets…</p>
            <p v-else-if="!datasets">Dataset inventory unavailable</p>
            <p v-else-if="!datasets.length">No managed datasets on this pool.</p>
            <details v-for="dataset in datasets" :key="dataset.name" :name="datasetGroup" class="dataset-row">
              <summary>
                <span>{{ dataset.name }}</span>
                <small>{{ formatStorage(dataset.used_bytes) }} used</small>
              </summary>
              <dl>
                <dt>Used</dt><dd>{{ formatStorage(dataset.used_bytes) }}</dd>
                <dt>Available</dt><dd>{{ formatStorage(dataset.avail_bytes) }}</dd>
                <dt v-if="dataset.quota_bytes != null">Quota</dt><dd v-if="dataset.quota_bytes != null">{{ formatStorage(dataset.quota_bytes) }}</dd>
                <dt v-if="dataset.mountpoint">Mount point</dt><dd v-if="dataset.mountpoint">{{ dataset.mountpoint }}</dd>
              </dl>
            </details>
          </section>
        </template>
        <template v-else-if="active === 'metrics'">
          <p v-if="!metrics.length">{{ loading ? 'Loading metrics…' : 'No node metrics available' }}</p>
          <template v-else>
            <p>Last hour</p>
            <figure v-for="metric in metrics" :key="metric.label" class="node-metric">
              <figcaption><strong>{{ metric.label }}</strong><span>{{ metric.summary }}</span></figcaption>
              <template v-if="metric.trend">
                <svg viewBox="0 0 320 100" preserveAspectRatio="none" role="img" :aria-label="`${metric.label} history over the last hour`">
                  <polyline :points="metric.trend.points" />
                </svg>
                <div class="metric-time"><span>{{ metric.trend.start }}</span><span>{{ metric.trend.end }}</span></div>
              </template>
              <p v-else>Not enough samples for a trend.</p>
            </figure>
          </template>
        </template>
        <template v-else>
          <pre v-if="logs?.length">{{ logs.map(line => `${line.ts} ${line.stream}: ${line.msg}`).join('\n') }}</pre>
          <p v-else>{{ loading ? 'Loading logs…' : logs ? 'No recent logs' : 'Logs unavailable' }}</p>
        </template>
      </template>
    </UiTabs>
    <p v-if="error" role="alert">{{ error }}</p>
    <details v-if="$slots.default" class="maintenance">
      <summary>Appliance updates</summary>
      <slot />
    </details>
  </DetailPanel>
</template>
<style scoped>
.host-resources { display: grid; grid-template-columns: repeat(3, minmax(0,1fr)); gap: 16px; margin-bottom: 24px; color: var(--dim); }
.host-resources strong { display: block; margin: 4px 0 12px; font: 500 18px var(--font-mono); color: var(--text-primary); }
.host-resources div:nth-child(2) { --meter-color: var(--omarchy-blue); }
.host-resources div:last-child { --meter-color: var(--omarchy-yellow); }
.maintenance { margin-top: 24px; border-top: 1px solid var(--line); }
summary { padding-block: 16px; font-weight: 600; cursor: pointer; }
dt { color: var(--dim); }
dl { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 12px; overflow-wrap: anywhere; }
dd { margin: 0; } pre { white-space: pre-wrap; overflow-wrap: anywhere; }
.dataset-row { margin-block: var(--space-2); padding: var(--space-2) var(--space-3); border: 1px solid var(--line); border-radius: var(--radius); background: var(--surface-default); }
.dataset-row summary { cursor: pointer; overflow-wrap: anywhere; }
.dataset-row summary small { margin-inline-start: var(--space-2); color: var(--text-secondary); white-space: nowrap; }
.dataset-row dl { margin-bottom: 0; }
.node-metric { margin: var(--space-3) 0; padding: var(--space-3); border: 1px solid var(--line); border-radius: var(--radius); }
.node-metric figcaption, .metric-time { display: flex; flex-wrap: wrap; justify-content: space-between; gap: var(--space-2); }
.metric-time { color: var(--text-secondary); font-size: var(--text-meta); }
.node-metric svg { display: block; width: 100%; height: 64px; margin-top: var(--space-3); background: var(--surface-recessed); }
.node-metric polyline { fill: none; stroke: var(--omarchy-accent); stroke-width: 2; vector-effect: non-scaling-stroke; }
</style>
