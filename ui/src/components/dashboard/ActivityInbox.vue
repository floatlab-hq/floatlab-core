<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { Alert, Notification } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiPlateCard from '../UiPlateCard.vue'
import UiSelect from '../UiSelect.vue'
import UiTextarea from '../UiTextarea.vue'
import { choices, filtered, resourceName, resources, severities, timestamp, useActivity, type ActivityProps, type ActivityEvents } from './activity'
import './activity.css'

const props = defineProps<ActivityProps & { view: 'alerts' | 'notifications' }>()
const emit = defineEmits<ActivityEvents>()
const { busy, error, notice, run, read, change } = useActivity(props.api, () => emit('unauthorized'))
const notifications = computed(() => props.view === 'notifications')
const path = '/' + props.view
const states = choices(notifications.value ? ['unread', 'read', 'silenced', 'resolved'] : ['active', 'silenced', 'resolved'])
const filter = ref({ state: '', severity: '', stack_id: '', node_id: '', kind: '', since: '', limit: '' })
const entries = ref<(Alert | Notification)[]>([])
const selected = ref<Alert | Notification>()
const until = ref('')
const deleting = ref(false)
const creating = ref(false)
const newMessage = () => ({ title: '', body: '', severity: 'info', kind: '', alert_id: '', node_id: '', stack_id: '' })
const draft = ref(newMessage())
const subject = (item: Alert | Notification) => 'title' in item ? item.title : item.message
const itemPath = (id: string) => path + '/' + encodeURIComponent(id)
function close() {
  selected.value = undefined
  deleting.value = creating.value = false
  until.value = error.value = notice.value = ''
}
async function load() {
  entries.value = await read(filtered(path, { ...filter.value, since: timestamp(filter.value.since) }))
}
function inspect(id: string) {
  void run(async () => {
    selected.value = await read(itemPath(id))
    notice.value = ''
  })
}
function save(action: 'read' | 'resolve' | 'delete' | 'silence' | 'create') {
  void run(async () => {
    if (action === 'create') {
      await change(path, 'POST', Object.fromEntries(Object.entries(draft.value).filter(([, value]) => value.trim())))
      draft.value = newMessage()
    } else {
      const url = itemPath(selected.value!.id)
      if (action === 'delete') await change(url, 'DELETE')
      else await change(url + '/' + action, 'POST', action === 'silence' ? { until: timestamp(until.value) } : undefined)
    }
    close()
    emit('changed')
    notice.value = action === 'create' ? 'Notification created.' : action === 'delete' ? 'Deleted.' : 'Changes saved.'
    await load()
  })
}
onMounted(() => run(load))
</script>

<template>
  <section class="activity-view" :aria-label="notifications ? 'Notification inbox' : 'Lab alerts'">
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <form v-if="creating" @submit.prevent="save('create')">
      <h3>New notification</h3>
      <label>Title <UiInput v-model="draft.title" variant="field" required /></label>
      <label>Message <UiTextarea v-model="draft.body" required /></label>
      <div class="fields">
        <label>Severity <UiSelect v-model="draft.severity" :options="severities" required /></label>
        <label>Category <UiInput v-model="draft.kind" variant="field" placeholder="e.g. maintenance" /></label>
        <label>App <UiSelect v-model="draft.stack_id" :options="resources(stacks)" /></label>
        <label>Host <UiSelect v-model="draft.node_id" :options="resources(nodes)" /></label>
        <label>Related alert ID <UiInput v-model="draft.alert_id" variant="field" /></label>
      </div>
      <p>New notifications can be sent to configured destinations.</p>
      <div class="actions">
        <UiButton type="submit" variant="primary" :disabled="busy || !draft.title.trim() || !draft.body.trim()">Create notification</UiButton>
        <UiButton :disabled="busy" @click="close">Cancel</UiButton>
      </div>
    </form>
    <template v-else-if="selected">
      <div class="actions"><UiButton variant="outline" :disabled="busy" @click="close">Back to {{ view }}</UiButton></div>
      <h3>{{ subject(selected) }}</h3>
      <p v-if="'body' in selected">{{ selected.body }}</p>
      <dl>
        <dt>ID</dt><dd>{{ selected.id }}</dd>
        <dt>State</dt><dd>{{ selected.state }} · {{ selected.severity }}</dd>
        <dt>Created</dt><dd>{{ new Date(selected.created_at).toLocaleString() }}</dd>
        <template v-if="selected.kind"><dt>Category</dt><dd>{{ selected.kind }}</dd></template>
        <template v-if="selected.stack_id"><dt>App</dt><dd>{{ resourceName(stacks, selected.stack_id) }}</dd></template>
        <template v-if="selected.node_id"><dt>Host</dt><dd>{{ resourceName(nodes, selected.node_id) }}</dd></template>
        <template v-if="selected.silenced_until"><dt>Silenced until</dt><dd>{{ new Date(selected.silenced_until).toLocaleString() }}</dd></template>
        <template v-if="selected.resolved_at"><dt>Resolved</dt><dd>{{ new Date(selected.resolved_at).toLocaleString() }}</dd></template>
        <template v-if="'rule_id' in selected">
          <dt>Rule</dt><dd>{{ selected.rule_id }}</dd>
          <template v-if="selected.resolution_reason"><dt>Reason</dt><dd>{{ selected.resolution_reason }}</dd></template>
          <template v-if="selected.evaluation_state"><dt>Evaluation</dt><dd>{{ selected.evaluation_state }}</dd></template>
          <template v-for="(value, key) in selected.resource" :key="key"><dt>{{ key.replaceAll('_', ' ') }}</dt><dd>{{ value }}</dd></template>
          <template v-for="(value, key) in selected.labels" :key="'label-' + key"><dt>{{ key }}</dt><dd>{{ value }}</dd></template>
        </template>
        <template v-else-if="selected.alert_id"><dt>Related alert</dt><dd>{{ selected.alert_id }}</dd></template>
      </dl>
      <template v-if="deleting">
        <p>Delete this {{ notifications ? 'notification' : 'alert and its linked notifications' }} permanently?</p>
        <div class="actions">
          <UiButton :disabled="busy" @click="save('delete')">Confirm deletion</UiButton>
          <UiButton :disabled="busy" @click="deleting = false">Cancel</UiButton>
        </div>
      </template>
      <template v-else>
        <form v-if="selected.state !== 'resolved'" @submit.prevent="save('silence')">
          <label>Silence until (local time) <UiInput v-model="until" type="datetime-local" variant="field" required /></label>
          <div class="actions"><UiButton type="submit" variant="outline" :disabled="busy || !(Date.parse(until) > Date.now())">Silence</UiButton></div>
        </form>
        <div class="actions">
          <UiButton v-if="notifications && (selected.state === 'unread' || selected.state === 'silenced')" :disabled="busy" @click="save('read')">Mark as read</UiButton>
          <UiButton v-if="notifications && selected.state !== 'resolved'" :disabled="busy" @click="save('resolve')">Resolve</UiButton>
          <UiButton v-if="notifications || selected.state === 'resolved'" :disabled="busy" @click="deleting = true">Delete</UiButton>
        </div>
      </template>
    </template>
    <template v-else>
      <form @submit.prevent="run(load)">
        <div class="fields">
          <label>State <UiSelect v-model="filter.state" :options="states" /></label>
          <label>Severity <UiSelect v-model="filter.severity" :options="severities" /></label>
          <label>App <UiSelect v-model="filter.stack_id" :options="resources(stacks)" /></label>
          <template v-if="notifications">
            <label>Since <UiInput v-model="filter.since" type="datetime-local" variant="field" /></label>
            <label>Limit <UiInput v-model="filter.limit" type="number" min="1" max="500" placeholder="50" variant="field" /></label>
          </template>
          <template v-else>
            <label>Host <UiSelect v-model="filter.node_id" :options="resources(nodes)" /></label>
            <label>Category <UiInput v-model="filter.kind" variant="field" /></label>
          </template>
        </div>
        <div class="actions">
          <UiButton type="submit" variant="outline" :disabled="busy">Refresh {{ view }}</UiButton>
          <UiButton v-if="notifications" :disabled="busy" @click="close(); creating = true">New notification</UiButton>
        </div>
      </form>
      <p v-if="busy" role="status">Loading {{ view }}…</p>
      <p v-else-if="!entries.length && !error">No matching {{ view }}.</p>
      <ul>
        <li v-for="entry in entries" :key="entry.id">
          <div class="actions">
            <UiPlateCard :label="entry.severity" :tone="entry.severity === 'critical' ? 'error' : entry.severity === 'warning' ? 'warning' : 'default'" disabled />
            <span>{{ entry.state }}</span>
            <time>{{ new Date(entry.created_at).toLocaleString() }}</time>
            <span>{{ resourceName(stacks, entry.stack_id) || resourceName(nodes, entry.node_id) }}</span>
          </div>
          <div class="actions">
            <strong>{{ subject(entry) }}</strong>
            <UiButton variant="outline" :aria-label="'Inspect ' + subject(entry)" :disabled="busy" @click="inspect(entry.id)">Inspect</UiButton>
          </div>
        </li>
      </ul>
    </template>
  </section>
</template>
