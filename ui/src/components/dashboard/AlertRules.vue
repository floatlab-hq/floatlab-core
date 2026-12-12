<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { AlertRule, AlertRuleUpdate } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import UiSwitch from '../UiSwitch.vue'
import AlertIntake from './AlertIntake.vue'
import { detailFields, filtered, resources, resourceName, severities, useActivity, type ActivityProps, type ActivityEvents } from './activity'
import './activity.css'

const props = defineProps<ActivityProps>()
const emit = defineEmits<ActivityEvents>()
const { busy, error, notice, run, read, change } = useActivity(props.api, () => emit('unauthorized'))
const rules = ref<AlertRule[]>([])
const filters = ref({ node_id: '', stack_id: '', enabled: '' })
const rule = ref<AlertRule>()
const draft = ref<AlertRule & { stack_id: string; node_id: string }>()
const annotations = ref<[string, string][]>([])
const thresholds = ref<Record<string, string>>({})
const confirming = ref(false)
const intake = ref(false)
const path = (id: string) => '/alert-rules/' + encodeURIComponent(id)
const durations = [
  { key: 'for_duration', label: 'Trigger after' },
  { key: 'critical_for_duration', label: 'Critical after' },
  { key: 'recovery_duration', label: 'Recover after' },
] as const
const editableDurations = computed(() => durations.filter(({ key }) => rule.value?.built_in ? Boolean(rule.value[key]) : key !== 'critical_for_duration'))
async function load() {
  rules.value = await read(filtered('/alert-rules', filters.value))
}
function close() {
  rule.value = draft.value = undefined
  confirming.value = false
  notice.value = error.value = ''
}
function edit(id?: string) {
  void run(async () => {
    close()
    const current = id ? await read<AlertRule>(path(id)) : undefined
    rule.value = current
    draft.value = current ? { ...current, node_id: current.node_id ?? '', stack_id: current.stack_id ?? '' } : {
      id: '', node_id: '', stack_id: '', name: '', condition: '', severity: 'warning', enabled: true, for_duration: '0s',
      max_sample_age: '2m', recovery_duration: '1m', recovery_condition: '', freshness_query: '',
    }
    annotations.value = Object.entries(current?.annotations ?? {})
    thresholds.value = Object.fromEntries(Object.entries(current?.thresholds ?? {}).map(([key, value]) => [key, String(value)]))
  })
}
function changes(value: AlertRule) {
  const body: AlertRuleUpdate = { enabled: value.enabled }
  for (const { key } of editableDurations.value) {
    if (!value.built_in || value[key] !== rule.value?.[key]) body[key] = value[key]
  }
  if (value.built_in) {
    const updates = Object.entries(thresholds.value).filter(([key, n]) => Number(n) !== rule.value?.thresholds?.[key])
    if (updates.length) body.thresholds = Object.fromEntries(updates.map(([key, n]) => [key, Number(n)]))
    return body
  }
  const labels = Object.fromEntries(annotations.value.map(([key, text]) => [key.trim(), text]))
  if (Object.keys(labels).length !== annotations.value.length || '' in labels) throw new Error('Each annotation needs a unique name.')
  return {
    ...body, annotations: labels, name: value.name, condition: value.condition, severity: value.severity,
    freshness_query: value.freshness_query, recovery_condition: value.recovery_condition, max_sample_age: value.max_sample_age,
    ...(!value.id && value.stack_id && { stack_id: value.stack_id }),
    ...(!value.id && value.node_id && { node_id: value.node_id }),
  }
}
function submit(remove = false) {
  void run(async () => {
    const value = draft.value!
    if (remove) {
      if (value.built_in) await change(path(value.id) + '/reset', 'POST')
      else await change(path(value.id), 'DELETE')
    } else {
      await change(value.id ? path(value.id) : '/alert-rules', value.id ? 'PUT' : 'POST', changes(value))
    }
    close()
    emit('changed')
    notice.value = remove ? value.built_in ? 'Defaults restored.' : 'Rule deleted.' : 'Rule saved.'
    await load()
  })
}
onMounted(() => run(load))
</script>

<template>
  <section class="activity-view" aria-label="Alert rules">
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <template v-if="intake">
      <div class="actions"><UiButton variant="outline" @click="intake = false">Back to rules</UiButton></div>
      <AlertIntake :api="api" :stacks="stacks" :nodes="nodes" @changed="emit('changed')" @unauthorized="emit('unauthorized')" />
    </template>
    <template v-else-if="!draft">
      <form @submit.prevent="run(load)">
        <div class="fields">
          <label>App <UiSelect v-model="filters.stack_id" :options="resources(stacks)" /></label>
          <label>Host <UiSelect v-model="filters.node_id" :options="resources(nodes)" /></label>
          <label>State <UiSelect v-model="filters.enabled" :options="[{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }]" /></label>
        </div>
        <div class="actions">
          <UiButton type="submit" variant="outline" :disabled="busy">Refresh rules</UiButton>
          <UiButton variant="primary" :disabled="busy" @click="edit()">New rule</UiButton>
          <UiButton :disabled="busy" @click="close(); intake = true">Advanced alert intake</UiButton>
        </div>
      </form>
      <p v-if="busy" role="status">Loading rules…</p>
      <p v-else-if="!rules.length && !error">No matching rules.</p>
      <ul>
        <li v-for="item in rules" :key="item.id">
          <div class="actions">
            <strong>{{ item.name }}</strong>
            <span>{{ item.built_in ? item.overridden ? 'Overridden' : 'Built in' : 'Custom' }} · {{ item.enabled ? 'Enabled' : 'Disabled' }}</span>
            <UiButton variant="outline" :aria-label="'Edit ' + item.name" :disabled="busy" @click="edit(item.id)">Edit</UiButton>
          </div>
          <small>{{ item.annotations?.description || item.condition }}</small>
        </li>
      </ul>
    </template>
    <form v-else @submit.prevent="submit()">
      <h3>{{ rule?.name || 'New alert rule' }}</h3>
      <p v-if="rule">Rule ID · {{ rule.id }}</p>
      <div class="actions"><span>Enabled</span><UiSwitch v-model="draft.enabled" label="Rule enabled" /></div>
      <template v-if="draft.built_in">
        <p>{{ draft.annotations?.description || draft.condition }}</p>
        <p v-if="draft.freshness_query">Trigger · {{ draft.condition }}<br>Recovery · {{ draft.recovery_condition }}<br>Freshness · {{ draft.freshness_query }}</p>
        <div class="fields">
          <label v-for="(_, key) in thresholds" :key="key">
            {{ key.replaceAll('_', ' ') }} {{ draft.threshold_unit }}
            <UiInput v-model="thresholds[key]" variant="field" type="number" :min="key.endsWith('_failures') ? 1 : 0" :max="draft.threshold_unit === 'ratio' ? 1 : draft.threshold_unit === 'percent' ? 100 : undefined" :step="key.endsWith('_failures') ? '1' : 'any'" required />
          </label>
        </div>
      </template>
      <template v-else>
        <div class="fields">
          <label>Name <UiInput v-model="draft.name" variant="field" required /></label>
          <label>Severity <UiSelect v-model="draft.severity" :options="severities" required /></label>
          <template v-if="!rule">
            <label>App (optional) <UiSelect v-model="draft.stack_id" :options="resources(stacks)" /></label>
            <label>Host (optional) <UiSelect v-model="draft.node_id" :options="resources(nodes)" /></label>
          </template>
        </div>
        <p v-if="rule && (rule.stack_id || rule.node_id)">Scope · {{ resourceName(stacks, rule.stack_id) }} {{ resourceName(nodes, rule.node_id) }}</p>
        <label>Trigger condition (MetricsQL) <UiInput v-model="draft.condition" variant="field" required placeholder="cpu_usage_percent > 90" /></label>
        <label>Recovery condition <UiInput v-model="draft.recovery_condition" variant="field" :required="draft.enabled || !rule" placeholder="cpu_usage_percent < 85" /></label>
        <label>Source timestamps <UiInput v-model="draft.freshness_query" variant="field" :required="draft.enabled || !rule" placeholder="timestamp(cpu_usage_percent)" /></label>
        <label>Maximum sample age <UiInput v-model="draft.max_sample_age" variant="field" required /></label>
        <h3>Notification annotations</h3>
        <div v-for="(pair, index) in annotations" :key="index" class="fields">
          <label>Key <UiInput v-model="pair[0]" variant="field" required /></label>
          <label>Value <UiInput v-model="pair[1]" variant="field" /></label>
          <UiButton @click="annotations.splice(index, 1)">Remove annotation</UiButton>
        </div>
        <div class="actions"><UiButton variant="outline" @click="annotations.push(['', ''])">Add annotation</UiButton></div>
      </template>
      <div v-if="editableDurations.length" class="fields">
        <label v-for="{ key, label } in editableDurations" :key="key">
          {{ label }} <UiInput v-model="draft[key]" variant="field" placeholder="e.g. 5m" :required="draft.built_in" />
        </label>
      </div>
      <template v-if="confirming">
        <p>{{ draft.built_in ? 'Discard all overrides and restore defaults?' : 'Delete this custom rule permanently?' }}</p>
        <div class="actions">
          <UiButton :disabled="busy" @click="submit(true)">Confirm</UiButton>
          <UiButton :disabled="busy" @click="confirming = false">Cancel</UiButton>
        </div>
      </template>
      <div v-else class="actions">
        <UiButton type="submit" variant="primary" :disabled="busy">Save rule</UiButton>
        <UiButton :disabled="busy" @click="close">Cancel</UiButton>
        <UiButton v-if="rule" :disabled="busy" @click="confirming = true">{{ draft.built_in ? 'Reset rule' : 'Delete rule' }}</UiButton>
      </div>
      <template v-if="rule?.evaluations?.length">
        <h3>Recent evaluations</h3>
        <ul>
          <li v-for="(evaluation, index) in rule.evaluations" :key="index">
            <strong>{{ evaluation.state }} · {{ evaluation.observed ?? evaluation.reason ?? 'No observation' }}</strong>
            <time v-if="evaluation.evaluated_at">{{ new Date(evaluation.evaluated_at).toLocaleString() }}</time>
            <p v-if="evaluation.error" role="alert">{{ evaluation.error }}</p>
            <dl>
              <template v-for="(value, key) in evaluation.labels" :key="key"><dt>{{ key }}</dt><dd>{{ value }}</dd></template>
              <template v-for="[name, value] in detailFields(evaluation.evidence)" :key="'evidence-' + name"><dt>{{ name }}</dt><dd>{{ value }}</dd></template>
            </dl>
          </li>
        </ul>
      </template>
    </form>
  </section>
</template>
