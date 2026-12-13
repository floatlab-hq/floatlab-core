<script setup lang="ts">
import { ref } from 'vue'
import type { components, HttpApi, operations, Stack } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import { mutate, useManagementRequest } from './management'
import './activity.css'

type Preview = components['schemas']['DeploymentRecoveryPreview']
type Accepted = operations['recoverDeployment']['responses'][202]['content']['application/json']
const props = defineProps<{ api: HttpApi; stack: Stack }>()
const emit = defineEmits<{ unauthorized: []; updated: [] }>()
const { busy, error, notice, run } = useManagementRequest(() => emit('unauthorized'))
const preview = ref<Preview>()
const confirmation = ref('')
const path = '/stacks/' + encodeURIComponent(props.stack.id) + '/recovery'
const actions = { reuse: 'Reuse', retain: 'Keep unused', create: 'Create', blocked: 'Blocked' }

function clear() {
  preview.value = undefined
  confirmation.value = ''
}

function inspect() {
  return run(async () => {
    clear()
    preview.value = await props.api.request(path) as Preview
  })
}

function recover() {
  const plan = preview.value
  if (!plan || plan.blockers.length || confirmation.value !== plan.name) return
  return run(async () => {
    clear()
    const result = await mutate(props.api, path, 'POST', { token: plan.token, confirm_name: plan.name }) as Accepted
    notice.value = `Created snapshot ${result.snapshot}. Follow retry ${result.operation_id} in Activity.`
    emit('updated')
  })
}
</script>

<template>
  <section class="activity-view" aria-label="Deployment recovery">
    <div class="actions">
      <strong>Deployment recovery</strong>
      <UiButton size="small" :disabled="busy" @click="inspect">{{ preview ? 'Check again' : 'Inspect recovery' }}</UiButton>
      <UiButton v-if="preview" size="small" @click="clear">Cancel</UiButton>
    </div>
    <p v-if="busy" role="status">Contacting the app owner…</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <template v-if="preview">
      <p>{{ preview.name }} failed during {{ preview.failed_during }} on {{ preview.node_id }}.</p>
      <ul aria-label="Dataset plan">
        <li v-for="dataset in preview.datasets" :key="dataset.name">
          <strong>{{ actions[dataset.action] }} {{ dataset.name }}</strong>
          <small>Mountpoint {{ dataset.mountpoint }}</small>
        </li>
      </ul>
      <p v-for="reason in preview.blockers" :key="reason" role="alert">{{ reason }}</p>
      <form v-if="!preview.blockers.length" @submit.prevent="recover">
        <p>FloatLab will snapshot the project and all child datasets on the primary, then retry the saved Compose deployment. The snapshot stays available if the retry fails.</p>
        <label>Type {{ preview.name }} to confirm
          <UiInput v-model="confirmation" autocomplete="off" required />
        </label>
        <UiButton type="submit" variant="primary" :disabled="confirmation !== preview.name">Snapshot and retry</UiButton>
      </form>
    </template>
  </section>
</template>
