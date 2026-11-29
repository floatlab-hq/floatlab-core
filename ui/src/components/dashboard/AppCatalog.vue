<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, idempotencyKey, type HttpApi, type Node, type operations } from '@floatlab/client'
import DetailPanel from '../DetailPanel.vue'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'

const props = defineProps<{ request: HttpApi['request']; nodes: Node[] }>()
const emit = defineEmits<{ close: []; accepted: [name: string, warnings: string]; unauthorized: [] }>()
type CatalogApps = operations['listCatalogApps']['responses'][200]['content']['application/json']
type CatalogInstall = operations['installCatalogApp']['responses'][202]['content']['application/json']
const apps = ref<CatalogApps>([])
const app = ref('')
const name = ref('')
const nodeId = ref('')
const loading = ref(true)
const catalogError = ref('')
const submitting = ref(false)
const installError = ref('')
const requestScope = new window.AbortController()
let attempt: { path: string; body: string; key: string } | undefined
const hostOptions = computed(() => props.nodes.filter(node => node.status !== 'offline').map(node => ({ value: node.id, label: node.name })))
watch(hostOptions, options => {
  if (!options.some(option => option.value === nodeId.value)) nodeId.value = options[0]?.value ?? ''
}, { immediate: true })
watch(app, appId => { name.value = appId })
const valid = computed(() => Boolean(app.value && name.value.trim() && nodeId.value))

async function load() {
  loading.value = true
  catalogError.value = ''
  try {
    const response = await props.request('/app-catalog', { signal: requestScope.signal })
    if (!Array.isArray(response)) throw new Error('FloatLab returned an invalid app catalog')
    apps.value = response
    app.value = apps.value[0]?.id ?? ''
  } catch (error) {
    if (requestScope.signal.aborted) return
    if (error instanceof ApiError && error.status === 401) emit('unauthorized')
    else catalogError.value = error instanceof Error ? error.message : 'Could not load the FloatLab app catalog'
  } finally { loading.value = false }
}

async function install() {
  if (!valid.value || submitting.value) return
  submitting.value = true
  installError.value = ''
  const appName = name.value.trim()
  const path = `/app-catalog/${encodeURIComponent(app.value)}/${encodeURIComponent(nodeId.value)}/start`
  const body = JSON.stringify({ name: appName })
  if (attempt?.path !== path || attempt.body !== body) attempt = { path, body, key: idempotencyKey() }
  try {
    const result = await props.request(path, { method: 'POST', headers: { 'Idempotency-Key': attempt.key }, body }) as CatalogInstall
    emit('accepted', appName, result?.image_warnings ?? '')
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) emit('unauthorized')
    else {
      if (!(error instanceof ApiError) || error.status !== 0) attempt = undefined
      installError.value = error instanceof Error ? error.message : 'Could not request installation'
    }
  } finally { submitting.value = false }
}

onMounted(load)
onBeforeUnmount(() => requestScope.abort())
</script>

<template>
  <DetailPanel title="Install app" @close="emit('close')">
    <p v-if="loading" role="status">Loading app catalog…</p>
    <div v-else-if="catalogError">
      <p role="alert">{{ catalogError }}</p>
      <UiButton type="button" @click="load">Retry</UiButton>
    </div>
    <p v-else-if="!apps.length" role="status">The catalog has no apps available.</p>
    <form v-else class="catalog-form" @submit.prevent="install">
      <label for="catalog-app">Catalog app</label>
      <UiSelect id="catalog-app" v-model="app" :options="apps.map(entry => ({ value: entry.id, label: entry.id }))" :disabled="submitting" required />
      <label for="catalog-name">App name</label>
      <UiInput id="catalog-name" v-model="name" :disabled="submitting" required autocomplete="off" />
      <label for="catalog-node">Install on</label>
      <UiSelect id="catalog-node" v-model="nodeId" :options="hostOptions" :disabled="submitting" required />
      <p v-if="!hostOptions.length" role="status">An available node is required to install an app.</p>
      <p v-if="installError" role="alert">{{ installError }}</p>
      <UiButton variant="primary" type="submit" :disabled="!valid || submitting">{{ submitting ? 'Requesting install…' : 'Install and start' }}</UiButton>
    </form>
  </DetailPanel>
</template>

<style scoped>
.catalog-form { display: grid; gap: 8px; max-width: 420px; }
.catalog-form p { margin: 0; font-size: var(--text-status); }
.catalog-form button { justify-self: start; margin-top: 8px; }
</style>
