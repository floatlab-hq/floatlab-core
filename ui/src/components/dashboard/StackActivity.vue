<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ApiError, type HttpApi, type Node, type Operation, type Stack } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiSelect from '../UiSelect.vue'
import { detailFields, resourceName, useActivity, type ActivityEvents } from './activity'
import './activity.css'

type StackState = { state: string; NodeID?: string; PreviousState?: string; LockedBy?: string; UpdatedAt?: string }
type Status = { state: string; stack_ip: string; active_operation?: Operation; containers?: unknown[] }
type AppEvent = { id: string; type: string; actor: string; outcome: string; occurred_at: string; operation_id?: string; error?: string; details?: unknown; containers?: unknown }
type Step = { step: number; name: string; state: string; started_at: string; completed_at?: string; detail?: string }
// The stack alert endpoint returns positional SQL rows in this order.
type AlertRow = [string, string, string, string, string, number, string, string, string, number, string?, number?, string?, string?]
function alertRule([id, name, metric, selector, comparator, threshold, duration, severity, message, active, state, observed, observedAt, labels]: AlertRow) {
  return { id, name, metric, selector, comparator, threshold, duration, severity, message, active, state, observed, observedAt, labels }
}

const props = defineProps<{ api: HttpApi; stack: Stack; nodes: Node[] }>()
const emit = defineEmits<ActivityEvents>()
const { busy, error, run, read, change } = useActivity(props.api, () => emit('unauthorized'))
const stackId = encodeURIComponent(props.stack.id)
const base = '/stacks/' + stackId
const views = [
  { value: 'status', label: 'Runtime status' }, { value: 'events', label: 'Lifecycle events' },
  { value: 'alerts', label: 'App alerts' }, { value: 'failover', label: 'Failover history' },
]
const view = ref('status')
const status = ref<Status>()
const state = ref<StackState>()
const events = ref<AppEvent[]>([])
const cursor = ref('')
const rules = ref<ReturnType<typeof alertRule>[]>([])
const steps = ref<Step[]>([])
const confirmAbort = ref(false)
const aborted = ref(false)

function load(after = '') {
  confirmAbort.value = false
  if (!view.value) return
  void run(async () => {
    if (view.value === 'events') {
      const page = await read<{ items: AppEvent[]; next_cursor: string }>(base + '/events' + (after ? '?after=' + encodeURIComponent(after) : ''))
      events.value = after ? events.value.concat(page.items) : page.items
      cursor.value = page.next_cursor
    } else if (view.value === 'alerts') {
      const result = await read<{ rows: AlertRow[] | null }>(base + '/alerts')
      rules.value = (result.rows ?? []).map(alertRule)
    } else if (view.value === 'failover') {
      try { steps.value = await read('/failover/' + stackId + '/log') }
      catch (cause) {
        if (!(cause instanceof ApiError && cause.status === 404)) throw cause
        steps.value = []
      }
    } else {
      state.value = undefined
      status.value = undefined
      status.value = await read(base + '/status')
      state.value = await read(base + '/state')
    }
  })
}
function abort() {
  void run(async () => {
    await change('/failover/' + stackId + '/abort', 'POST')
    confirmAbort.value = false
    aborted.value = true
    emit('changed')
  })
}
onMounted(() => load())
</script>
<template>
  <section class="activity-view" aria-label="App activity">
    <div class="actions">
      <UiSelect v-model="view" :options="views" aria-label="Activity view" :disabled="busy" @change="load()" />
      <UiButton variant="surface" :disabled="busy || !view" @click="load()">Refresh</UiButton>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="busy" role="status">Loading…</p>
    <template v-if="view === 'status' && status">
      <dl>
        <dt>Lifecycle</dt><dd>{{ state?.state || status.state || stack.state }}</dd>
        <dt>Address</dt><dd>{{ status.stack_ip || 'No published address' }}</dd>
        <dt>Containers</dt><dd>{{ status.containers?.length ?? 'Unavailable' }}</dd>
        <template v-if="state?.PreviousState"><dt>Previous state</dt><dd>{{ state.PreviousState }}</dd></template>
        <template v-if="state?.NodeID"><dt>Execution host</dt><dd>{{ resourceName(nodes, state.NodeID) }}</dd></template>
        <template v-if="state?.UpdatedAt"><dt>Last change</dt><dd>{{ state.UpdatedAt }}</dd></template>
        <template v-if="state?.LockedBy"><dt>Locked by</dt><dd>{{ state.LockedBy }}</dd></template>
      </dl>
      <h3>Active operation</h3>
      <dl v-if="status.active_operation">
        <dt>Operation</dt><dd>{{ status.active_operation.action }} · {{ status.active_operation.operation_id }}</dd>
        <dt>Progress</dt><dd>{{ status.active_operation.state }} {{ status.active_operation.checkpoint }}</dd>
        <dt>Started by</dt><dd>{{ status.active_operation.actor }}</dd>
      </dl>
      <p v-else>No operation in progress</p>
    </template>
    <template v-else-if="view === 'events'">
      <p v-if="!events.length && !busy && !error">No lifecycle events</p>
      <ul>
        <li v-for="event in events" :key="event.id">
          <strong>{{ event.type }} · {{ event.outcome }}</strong>
          <time>{{ event.occurred_at }} · {{ event.actor }}</time>
          <p v-if="event.error" role="alert">{{ event.error }}</p>
          <dl>
            <template v-if="event.operation_id"><dt>Operation</dt><dd>{{ event.operation_id }}</dd></template>
            <template v-for="[label, value] in detailFields(event.details)" :key="label"><dt>{{ label }}</dt><dd>{{ value }}</dd></template>
            <template v-for="[label, value] in detailFields(event.containers)" :key="'container-' + label"><dt>Container {{ label }}</dt><dd>{{ value }}</dd></template>
          </dl>
        </li>
      </ul>
      <div v-if="cursor" class="actions"><UiButton variant="surface" :disabled="busy" @click="load(cursor)">Load more events</UiButton></div>
    </template>
    <template v-else-if="view === 'alerts'">
      <p v-if="!rules.length && !busy && !error">No app alerts configured</p>
      <ul>
        <li v-for="(rule, index) in rules" :key="rule.id + index">
          <strong>{{ rule.name }} · {{ rule.active ? rule.state || 'Waiting' : 'Disabled' }} · {{ rule.severity }}</strong>
          <p>{{ rule.message }}</p>
          <dl>
            <dt>Condition</dt><dd>{{ rule.metric }} {{ rule.comparator }} {{ rule.threshold }} for {{ rule.duration }}</dd>
            <template v-if="rule.observed != null"><dt>Observed</dt><dd>{{ rule.observed }} · {{ rule.observedAt }}</dd></template>
            <template v-for="[label, value] in detailFields(rule.selector)" :key="'selector-' + label"><dt>Selector {{ label }}</dt><dd>{{ value }}</dd></template>
            <template v-for="[label, value] in detailFields(rule.labels)" :key="label"><dt>{{ label }}</dt><dd>{{ value }}</dd></template>
          </dl>
        </li>
      </ul>
    </template>
    <template v-else-if="view === 'failover'">
      <p v-if="aborted" role="status">Failover cancellation accepted.</p>
      <div v-else-if="stack.state === 'FailingOver' && !stack.replica" class="actions">
        <template v-if="confirmAbort">
          <strong>Abort failover for {{ stack.name }}?</strong>
          <UiButton variant="primary" :disabled="busy" @click="abort">Confirm abort</UiButton>
          <UiButton :disabled="busy" @click="confirmAbort = false">Cancel</UiButton>
        </template>
        <UiButton v-else variant="surface" :disabled="busy" @click="confirmAbort = true">Abort failover…</UiButton>
      </div>
      <p v-if="!steps.length && !busy && !error">No failover history</p>
      <ul>
        <li v-for="step in steps" :key="step.step">
          <strong>{{ step.step }}. {{ step.name }} · {{ step.state }}</strong>
          <time>{{ step.started_at }} {{ step.completed_at ? '– ' + step.completed_at : '' }}</time>
          <dl v-if="step.detail"><template v-for="[label, value] in detailFields(step.detail)" :key="label"><dt>{{ label }}</dt><dd>{{ value }}</dd></template></dl>
        </li>
      </ul>
    </template>
  </section>
</template>
