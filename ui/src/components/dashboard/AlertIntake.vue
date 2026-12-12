<script setup lang="ts">
import { ref } from 'vue'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import UiTextarea from '../UiTextarea.vue'
import { choices, detailFields, resources, severities, timestamp, useActivity, type ActivityEvents, type ActivityProps } from './activity'
import './activity.css'

const props = defineProps<ActivityProps>()
const emit = defineEmits<ActivityEvents>()
const { run, read, change, busy, error, notice } = useActivity(props.api, () => emit('unauthorized'))
const source = ref('app')
const stackId = ref('')
const ruleId = ref('')
const rules = ref<{ value: string; label: string }[]>([])
const state = ref('')
const observed = ref('')
const at = ref('')
const name = ref('')
const nodeId = ref('')
const severity = ref('warning')
const message = ref('')
const generatorURL = ref('')
const labels = ref<[string, string][]>([])
const review = ref<{ path: string; body: object }>()
function reset() {
  stackId.value = ruleId.value = state.value = notice.value = error.value = ''
  rules.value = []
}
function loadRules() {
  rules.value = []
  ruleId.value = ''
  if (!stackId.value) return
  void run(async () => {
    // The app endpoint exposes one positional row per evaluation, starting with rule ID and name.
    const { rows } = await read<{ rows: [string, string, ...unknown[]][] | null }>('/stacks/' + encodeURIComponent(stackId.value) + '/alerts')
    rules.value = [...new Map((rows ?? []).map(([id, title]) => [id, title]))].map(([value, label]) => ({ value, label }))
  })
}
function preview() {
  error.value = notice.value = ''
  if (source.value === 'app') {
    review.value = {
      path: '/internal/alerts/transition',
      body: { rule_id: ruleId.value, state: state.value, observed: Number(observed.value), observed_at: timestamp(at.value) },
    }
    return
  }
  const identity = Object.fromEntries(labels.value.map(([key, value]) => [key.trim(), value]))
  const reserved = ['severity', 'alertname', 'stack_id', 'node_id']
  if (Object.keys(identity).length !== labels.value.length || Object.keys(identity).some(key => !key || reserved.includes(key))) {
    error.value = 'Use unique label names. Severity, alertname, stack_id and node_id have dedicated fields.'
    return
  }
  identity.alertname = name.value
  identity.severity = severity.value
  if (stackId.value) identity.stack_id = stackId.value
  if (nodeId.value) identity.node_id = nodeId.value
  review.value = {
    path: '/stats/webhook',
    body: { alerts: [{
      status: state.value, labels: identity, annotations: { summary: name.value, description: message.value },
      [state.value === 'resolved' ? 'endsAt' : 'startsAt']: timestamp(at.value), generatorURL: generatorURL.value,
    }] },
  }
}
function send() {
  void run(async () => {
    const { path, body } = review.value!
    await change(path, 'POST', body)
    review.value = undefined
    state.value = at.value = ''
    notice.value = 'Observation recorded.'
    emit('changed')
  })
}
</script>

<template>
  <section class="activity-view" aria-label="Alert intake">
    <h3>Alert intake</h3>
    <p>Advanced diagnostics for trusted alert producers. Recording a real observation changes lab history and may send notifications.</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <template v-if="review">
      <h3>Review {{ source === 'app' ? 'app transition' : 'metrics webhook' }}</h3>
      <dl>
        <template v-for="[key, value] in detailFields(review.body)" :key="key">
          <dt>{{ key.replace('alerts · 0 · ', '').replaceAll('_', ' ') }}</dt><dd>{{ value || '—' }}</dd>
        </template>
      </dl>
      <div class="actions">
        <UiButton variant="primary" :disabled="busy" @click="send">Record live observation</UiButton>
        <UiButton :disabled="busy" @click="review = undefined">Edit observation</UiButton>
      </div>
    </template>
    <form v-else @submit.prevent="preview">
      <label>Source
        <UiSelect v-model="source" :options="[{ value: 'app', label: 'App rule transition' }, { value: 'metrics', label: 'Metrics webhook' }]" :disabled="busy" required @change="reset" />
      </label>
      <div v-if="source === 'app'" class="fields">
        <label>App <UiSelect v-model="stackId" :options="resources(stacks)" required :disabled="busy" @change="loadRules" /></label>
        <label>App rule <UiSelect v-model="ruleId" :options="rules" required :disabled="busy || !rules.length" /></label>
        <label>Observed value <UiInput v-model="observed" variant="field" type="number" step="any" required /></label>
        <small v-if="stackId && !busy && !error && !rules.length">No rules configured for this app.</small>
      </div>
      <template v-else-if="source === 'metrics'">
        <p>Use this webhook only from a trusted producer network. Your deployment may restrict access. Use identical labels when resolving an alert.</p>
        <div class="fields">
          <label>Alert name <UiInput v-model="name" variant="field" required /></label>
          <label>Severity <UiSelect v-model="severity" :options="severities" required /></label>
          <label>App <UiSelect v-model="stackId" :options="resources(stacks)" /></label>
          <label>Host <UiSelect v-model="nodeId" :options="resources(nodes)" /></label>
          <label>Generator URL <UiInput v-model="generatorURL" variant="field" type="url" /></label>
        </div>
        <label>Description <UiTextarea v-model="message" required /></label>
        <div v-for="(label, index) in labels" :key="index" class="fields">
          <label>Label name <UiInput v-model="label[0]" variant="field" required /></label>
          <label>Value <UiInput v-model="label[1]" variant="field" required /></label>
          <UiButton @click="labels.splice(index, 1)">Remove label</UiButton>
        </div>
        <div class="actions"><UiButton variant="outline" @click="labels.push(['', ''])">Add label</UiButton></div>
      </template>
      <div class="fields">
        <label>State <UiSelect v-model="state" :options="choices(source === 'app' ? ['pending', 'firing', 'resolved'] : ['firing', 'resolved'])" required /></label>
        <label>Observed at (local time) <UiInput v-model="at" variant="field" type="datetime-local" required /></label>
      </div>
      <div class="actions"><UiButton type="submit" variant="outline" :disabled="busy || !source || (source === 'app' && !ruleId)">Review observation</UiButton></div>
    </form>
  </section>
</template>
