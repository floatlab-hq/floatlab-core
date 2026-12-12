<script setup lang="ts">
import { onMounted, ref } from 'vue'
import type { AuditEntry, LogLine, components } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import { choices, detailFields, filtered, resources, resourceName, timestamp, useActivity, type ActivityProps } from './activity'
import './activity.css'

type MetricSeries = components['schemas']['MetricSeries']
const props = defineProps<Pick<ActivityProps, 'api' | 'stacks'> & { view: 'audit' | 'logs' | 'metrics' | 'events' }>()
const emit = defineEmits<{ unauthorized: [] }>()
const { run, read, signal, error, busy } = useActivity(props.api, () => emit('unauthorized'))
const query = ref('')
const start = ref('')
const end = ref('')
const limit = ref('')
const range = ref('1h')
const step = ref('')
const audit = ref({ actor: '', action: '', resource_id: '' })
const auditLog = ref<AuditEntry[]>([])
const logs = ref<LogLine[]>([])
const metrics = ref<MetricSeries[]>([])
const searched = ref(false)
const events = ref<{ name: string; received: string; fields: [string, string][] }[]>([])
const connected = ref(false)
let stream: InstanceType<typeof window.AbortController> | undefined
function search() {
  void run(async () => {
    searched.value = false
    const window = { query: query.value, start: timestamp(start.value), end: timestamp(end.value) }
    if (props.view === 'audit') {
      auditLog.value = await read(filtered('/logs/audit', { ...audit.value, since: window.start, limit: limit.value }))
    } else if (props.view === 'logs') {
      logs.value = await read(filtered('/logs/search', { ...window, limit: limit.value }))
    } else {
      const result = await read<{ series: MetricSeries[] }>(filtered('/stats/query', { ...window, range: range.value, step: step.value }))
      metrics.value = result.series
    }
    searched.value = true
  })
}
function listen() {
  void run(async () => {
    connected.value = false
    stream = new window.AbortController()
    const active = window.AbortSignal.any([stream.signal, signal])
    let buffer = ''
    try {
      await props.api.request('/events', {
        signal: active, headers: { accept: 'text/event-stream' },
        async onChunk(chunk) {
          if (active.aborted) return
          connected.value = true
          const frames = (buffer + chunk).split(/\r?\n\r?\n/)
          buffer = frames.pop()!
          for (const frame of frames) {
            const lines = frame.split(/\r?\n/)
            const name = lines.find(line => line.startsWith('event:'))?.slice(6).trim()
            const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trim()).join('\n')
            if (!data) continue
            const fields = detailFields(data).map(([key, value]): [string, string] => key === 'stack_id' ? ['App', resourceName(props.stacks, value)!] : [key, value])
            events.value.unshift({ name: name || 'Event', received: new Date().toLocaleString(), fields })
          }
          events.value.splice(100)
        },
      })
    } catch (cause) {
      if (!active.aborted) throw cause
    }
  })
}
onMounted(() => {
  if (props.view === 'audit') search()
  if (props.view === 'events') listen()
})
</script>

<template>
  <section class="activity-view" :aria-label="view">
    <p v-if="error" role="alert">{{ error }}</p>
    <template v-if="view === 'events'">
      <div class="actions">
        <strong role="status">{{ busy ? connected ? 'Listening for live events' : 'Connecting…' : 'Stream stopped' }}</strong>
        <UiButton v-if="busy" variant="outline" @click="stream?.abort()">Stop listening</UiButton>
        <UiButton v-else variant="outline" @click="listen">Reconnect</UiButton>
      </div>
      <small>Shows up to 100 recent app changes and notifications received while listening.</small>
      <ul>
        <li v-for="(event, index) in events" :key="index">
          <div class="actions"><strong>{{ event.name }}</strong><time>{{ event.received }}</time></div>
          <dl><template v-for="[name, value] in event.fields" :key="name"><dt>{{ name }}</dt><dd>{{ value }}</dd></template></dl>
        </li>
      </ul>
    </template>
    <template v-else>
      <form @submit.prevent="search">
        <div v-if="view === 'audit'" class="fields">
          <label>Actor <UiInput v-model="audit.actor" variant="field" /></label>
          <label>Action prefix <UiInput v-model="audit.action" variant="field" placeholder="stack.start" /></label>
          <label>App <UiSelect v-model="audit.resource_id" :options="resources(stacks)" /></label>
        </div>
        <label v-else>
          {{ view === 'metrics' ? 'MetricsQL query' : 'LogsQL query' }}
          <UiInput v-model="query" variant="field" :placeholder="view === 'metrics' ? 'node_memory_MemAvailable_bytes' : 'error'" required />
        </label>
        <div class="fields">
          <label>{{ view === 'audit' ? 'Since' : 'Start' }} <UiInput v-model="start" variant="field" type="datetime-local" /></label>
          <label v-if="view !== 'audit'">End <UiInput v-model="end" variant="field" type="datetime-local" :min="start" /></label>
          <template v-if="view === 'metrics'">
            <label>Default range <UiSelect v-model="range" :options="choices(['1h', '6h', '24h', '7d'])" /></label>
            <label>Step <UiInput v-model="step" variant="field" placeholder="e.g. 30s" /></label>
          </template>
          <label v-else>Limit <UiInput v-model="limit" variant="field" type="number" min="1" :max="view === 'audit' ? 1000 : 5000" :placeholder="view === 'audit' ? '100' : '500'" /></label>
        </div>
        <div class="actions">
          <UiButton type="submit" variant="primary" :disabled="busy">{{ view === 'audit' ? 'Refresh audit log' : view === 'metrics' ? 'Query metrics' : 'Search logs' }}</UiButton>
          <small v-if="view === 'logs'">Searches the last hour by default.</small>
        </div>
      </form>
      <p v-if="busy" role="status">Loading results…</p>
      <template v-if="searched">
        <p v-if="!auditLog.length && !logs.length && !metrics.length">No matching results.</p>
        <ul v-else-if="view === 'audit'">
          <li v-for="entry in auditLog" :key="entry.id">
            <div class="actions"><strong>{{ entry.action }} · {{ entry.outcome }}</strong><time>{{ new Date(entry.ts).toLocaleString() }}</time></div>
            <span>{{ entry.actor }} · {{ resourceName(stacks, entry.resource_id) || entry.resource_type }}</span>
            <dl v-if="entry.details || entry.detail">
              <template v-for="[key, value] in detailFields(entry.details ?? entry.detail)" :key="key"><dt>{{ key }}</dt><dd>{{ value }}</dd></template>
            </dl>
          </li>
        </ul>
        <ul v-else-if="view === 'logs'">
          <li v-for="(line, index) in logs" :key="index">
            <div class="actions"><strong>{{ line.stream }} {{ line.level }}</strong><time>{{ line.ts }}</time></div>
            <p>{{ line.msg }}</p>
            <small v-for="(value, key) in line.labels" :key="key">{{ key }} · {{ value }}</small>
          </li>
        </ul>
        <ul v-else>
          <li v-for="(series, index) in metrics" :key="index">
            <strong>{{ series.name }}</strong>
            <dl><template v-for="(value, key) in series.labels" :key="key"><dt>{{ key }}</dt><dd>{{ value }}</dd></template></dl>
            <details v-if="series.points.length">
              <summary>Latest · {{ series.points.at(-1)?.value }} ({{ series.points.length }} samples)</summary>
              <table>
                <thead><tr><th>Time</th><th>Value</th></tr></thead>
                <tbody><tr v-for="point in series.points" :key="point.ts"><td>{{ new Date(point.ts).toLocaleString() }}</td><td>{{ point.value }}</td></tr></tbody>
              </table>
            </details>
            <p v-else>No samples.</p>
          </li>
        </ul>
      </template>
    </template>
  </section>
</template>

<style scoped>
summary { cursor: pointer; color: var(--omarchy-accent); }
table { width: 100%; text-align: left; margin-top: var(--space-2); }
td, th { padding: var(--space-1); border-bottom: 1px solid var(--line); }
</style>
