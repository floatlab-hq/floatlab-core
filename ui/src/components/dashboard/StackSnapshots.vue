<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { components, HttpApi, Operation, Stack } from '@floatlab/client'
import { formatStorage } from '../../dashboard/format-storage'
import UiButton from '../UiButton.vue'
import UiCheckbox from '../UiCheckbox.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import { useActivity, type ActivityEvents } from './activity'
import { mutate } from './management'
import './activity.css'

type Snapshot = Partial<components['schemas']['Snapshot']> & { name: string; dataset: string; used?: number }
const props = defineProps<{ api: HttpApi; stack: Stack }>()
const emit = defineEmits<ActivityEvents>()
const { busy, error, run, read, signal } = useActivity(props.api, () => emit('unauthorized'))
const stackId = encodeURIComponent(props.stack.id)
const datasetPath = '/storage/datasets/' + stackId
const scope = ref('app')
const datasetOnly = computed(() => scope.value === 'dataset')
const path = computed(() => (datasetOnly.value ? datasetPath : '/stacks/' + stackId) + '/snapshots')
const dataset = ref<components['schemas']['ZfsDataset']>()
const snapshots = ref<Snapshot[]>([])
const label = ref('')
const recursive = ref(false)
const destroyNewer = ref(false)
const confirm = ref<{ action: 'restore' | 'delete'; name: string }>()
const allowed = computed(() => ['Idle', 'Stopped'].includes(props.stack.state) || (!datasetOnly.value && ['RunningPrimary', 'RunningBackup'].includes(props.stack.state)))
const operationId = ref('')
const notice = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
onBeforeUnmount(() => clearTimeout(timer))

async function load() {
  confirm.value = undefined
  snapshots.value = []
  dataset.value = undefined
  if (!scope.value) return
  snapshots.value = await read<Snapshot[] | null>(path.value + (datasetOnly.value ? '?limit=500' : '')) ?? []
  if (datasetOnly.value) dataset.value = await read(datasetPath)
}
onMounted(() => run(load))

function poll() {
  void run(async () => {
    const result = await read<Operation>('/operations/' + encodeURIComponent(operationId.value))
    if (signal.aborted) return
    if (result.state === 'failed' || result.state === 'succeeded') {
      operationId.value = ''
      notice.value = ''
      if (result.state === 'failed') {
        error.value = result.error || 'Snapshot operation failed.'
        return
      }
      notice.value = 'Snapshot operation completed.'
      emit('changed')
      await load()
      return
    }
    notice.value = result.checkpoint || result.state
    timer = setTimeout(poll, 2000)
  })
}
function submit() {
  if (props.stack.replica || operationId.value) return
  const target = confirm.value
  if (target?.action === 'restore' && !allowed.value) return
  if (!target && datasetOnly.value && !label.value.trim()) return
  void run(async () => {
    notice.value = ''
    let endpoint = path.value
    let body
    if (target) {
      endpoint += '/' + encodeURIComponent(target.name)
      if (target.action === 'restore') {
        endpoint += '/restore'
        if (datasetOnly.value) body = { destroy_newer: destroyNewer.value }
      }
    } else if (datasetOnly.value) body = { label: label.value.trim(), recursive: recursive.value }
    const method = target?.action === 'delete' ? 'DELETE' : 'POST'
    const response = await mutate(props.api, endpoint, method, body) as { operation_id?: string } | undefined
    if (signal.aborted) return
    confirm.value = undefined
    label.value = ''
    if (!response?.operation_id) {
      notice.value = 'Snapshot request accepted.'
      emit('changed')
      await load()
      return
    }
    operationId.value = response.operation_id
    notice.value = 'Snapshot operation queued.'
    timer = setTimeout(poll, 1000)
  })
}
function review(action: 'restore' | 'delete', name: string) {
  error.value = notice.value = ''
  destroyNewer.value = false
  confirm.value = { action, name }
}
function held(snapshot: Snapshot) {
  return Boolean(snapshot.holds?.length || snapshot.hold_targets?.length || snapshot.transfer_targets?.length)
}
</script>
<template>
  <section class="activity-view" aria-label="Snapshots">
    <div class="actions">
      <UiSelect v-model="scope" :disabled="busy || !!operationId" aria-label="Snapshot scope" :options="[{ value: 'app', label: 'Whole app' }, { value: 'dataset', label: 'Root dataset' }]" @change="notice = ''; run(load)" />
      <UiButton variant="surface" :disabled="busy || !!operationId || !scope" @click="run(load)">Refresh snapshots</UiButton>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }} {{ operationId }}</p>
    <div v-if="operationId && error" class="actions"><UiButton variant="surface" :disabled="busy" @click="poll">Check operation</UiButton></div>
    <template v-if="scope">
      <template v-if="datasetOnly">
        <dl v-if="dataset">
          <dt>Dataset</dt><dd>{{ dataset.name }}</dd>
          <dt>Mount point</dt><dd>{{ dataset.mountpoint || '—' }}</dd>
          <dt>Used</dt><dd>{{ formatStorage(dataset.used_bytes) }} · {{ formatStorage(dataset.avail_bytes) }} available</dd>
          <dt>Quota</dt><dd>{{ dataset.quota_bytes ? formatStorage(dataset.quota_bytes) : 'None' }}</dd>
        </dl>
        <p>Roll back the root dataset only. Stop the app before rolling back.</p>
      </template>
      <p v-else>App snapshots include child datasets and Compose. Restoring requires a snapshot with recovery metadata.</p>
      <form v-if="!stack.replica && !confirm && !operationId" aria-label="Create snapshot" @submit.prevent="submit">
        <template v-if="datasetOnly">
          <label>Snapshot label <UiInput v-model="label" variant="field" required pattern="[A-Za-z0-9][A-Za-z0-9_.:\-]*" :disabled="busy" /></label>
          <label class="actions"><UiCheckbox v-model="recursive" :disabled="busy" /> Include child datasets</label>
        </template>
        <div class="actions"><UiButton type="submit" variant="primary" :disabled="busy || (datasetOnly && !label.trim())">{{ datasetOnly ? 'Create dataset snapshot' : 'Create app snapshot' }}</UiButton></div>
      </form>
      <p v-if="busy && !operationId" role="status">Loading…</p>
      <p v-else-if="!snapshots.length && !error && !operationId">No snapshots</p>
      <ul>
        <li v-for="snapshot in snapshots" :key="snapshot.dataset + '@' + snapshot.name">
          <strong>{{ snapshot.name }}</strong>
          <small>{{ snapshot.dataset }} · {{ snapshot.created_at }} · {{ snapshot.used_bytes == null && snapshot.used == null ? 'Size unavailable' : formatStorage(snapshot.used_bytes ?? snapshot.used!) + ' unique' }} {{ snapshot.purpose || snapshot.kind }}</small>
          <p v-if="held(snapshot)">In use by {{ [...(snapshot.holds ?? []), ...(snapshot.hold_targets ?? []), ...(snapshot.transfer_targets ?? [])].join(', ') }}</p>
          <template v-if="!stack.replica && snapshot.dataset === stack.dataset_path && !operationId">
            <form v-if="confirm?.name === snapshot.name" aria-label="Confirm snapshot change" @submit.prevent="submit">
              <strong v-if="confirm.action === 'delete'">Permanently delete {{ snapshot.name }}?</strong>
              <template v-else>
                <strong>Restore {{ snapshot.name }}?</strong>
                <p>{{ datasetOnly ? 'Current root dataset contents will be replaced.' : 'Current app data and Compose will be replaced. A running app will restart.' }}</p>
                <label v-if="datasetOnly" class="actions"><UiCheckbox v-model="destroyNewer" :disabled="busy" /> Permanently destroy newer snapshots</label>
              </template>
              <div class="actions">
                <UiButton type="submit" variant="primary" :disabled="busy || (confirm.action === 'restore' && !allowed)">Confirm {{ confirm.action }}</UiButton>
                <UiButton :disabled="busy" @click="confirm = undefined">Cancel</UiButton>
              </div>
            </form>
            <div v-else class="actions">
              <UiButton variant="surface" :disabled="busy || !allowed" @click="review('restore', snapshot.name)">{{ datasetOnly ? 'Roll back dataset…' : 'Restore app…' }}</UiButton>
              <UiButton variant="plain" :disabled="busy || held(snapshot)" @click="review('delete', snapshot.name)">Delete…</UiButton>
            </div>
          </template>
        </li>
      </ul>
    </template>
  </section>
</template>
