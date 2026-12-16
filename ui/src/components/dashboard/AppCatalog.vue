<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, idempotencyKey, type HttpApi, type Node, type operations } from '@floatlab/client'
import { IconBox } from '@tabler/icons-vue'
import DetailPanel from '../DetailPanel.vue'
import UiButton from '../UiButton.vue'
import UiCheckbox from '../UiCheckbox.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'

const props = defineProps<{ request: (...args: Parameters<HttpApi['request']>) => Promise<unknown>; nodes: Node[] }>()
const emit = defineEmits<{ close: []; accepted: [name: string, warnings: string, operationId: string, stackId: string]; unauthorized: [] }>()
type CatalogApps = operations['listCatalogApps']['responses'][200]['content']['application/json']
type CatalogInstall = operations['installCatalogApp']['responses'][202]['content']['application/json']
const apps = ref<CatalogApps>([])
const app = ref('')
const query = ref('')
const failedIcons = ref(new Set<string>())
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
const externalIP = ref(false)
watch(app, appId => {
  name.value = appId
  externalIP.value = false
})
watch(externalIP, () => { installError.value = '' })
const results = computed(() => {
  const terms = query.value.toLowerCase().trim().split(/\s+/)
  return apps.value.filter(entry => {
    const searchable = [entry.id, entry.title, entry.tagline, entry.description, entry.category].join(' ').toLowerCase()
    return terms.every(term => searchable.includes(term))
  })
})
const selected = computed(() => results.value.find(entry => entry.id === app.value))
type Network = operations['previewCatalogNetwork']['responses'][200]['content']['application/json']
const network = ref<Network>()
const pool = ref('')
const networkError = ref('')
const refreshNetwork = ref(0)
const destination = computed(() => app.value && nodeId.value
  ? '/app-catalog/' + encodeURIComponent(app.value) + '/' + encodeURIComponent(nodeId.value)
  : '')
const poolOptions = computed(() => network.value?.pools.map(item => ({
  value: item.name,
  label: item.name + ' · ' + item.start_ip + ' – ' + item.end_ip + (item.name === network.value?.default_pool ? ' (host default)' : ''),
})) ?? [])
const valid = computed(() => Boolean(selected.value && name.value.trim() && destination.value && network.value &&
  (!externalIP.value || network.value.pools.some(option => option.name === pool.value))))

watch([destination, refreshNetwork], async ([path], _, onCleanup) => {
  network.value = undefined
  pool.value = networkError.value = installError.value = ''
  if (!path) return
  const controller = new window.AbortController()
  onCleanup(() => controller.abort())
  try {
    const result = await props.request(path + '/network', { signal: controller.signal }) as Network
    if (controller.signal.aborted) return
    network.value = result
    if (!result.requires_network) externalIP.value = false
    pool.value = result.default_pool ?? ''
  } catch (error) {
    if (controller.signal.aborted) return
    if (error instanceof ApiError && error.status === 401) emit('unauthorized')
    else networkError.value = error instanceof Error ? error.message : 'Could not check network pools'
  }
})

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
  const path = destination.value + '/start'
  const body = JSON.stringify({
    name: appName,
    external_ip: externalIP.value,
    ...(externalIP.value ? { network_pool: pool.value } : {}),
  })
  if (attempt?.path !== path || attempt.body !== body) attempt = { path, body, key: idempotencyKey() }
  try {
    const result = await props.request(path, { method: 'POST', headers: { 'Idempotency-Key': attempt.key }, body }) as CatalogInstall
    if (!result?.stack_id || !result.operation_id) throw new Error('Installation response is missing the stack or operation ID')
    emit('accepted', appName, result.image_warnings ?? '', result.operation_id, result.stack_id)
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
    <div v-else class="catalog">
      <label for="catalog-search">Search apps</label>
      <UiInput id="catalog-search" v-model="query" type="search" :disabled="submitting" autocomplete="off" />
      <ul v-if="results.length" class="catalog-results" aria-label="Catalog apps">
        <li v-for="entry in results" :key="entry.id">
          <UiButton variant="surface" class="catalog-result" :aria-pressed="app === entry.id" :disabled="submitting" @click="app = entry.id">
            <img v-if="entry.icon && !failedIcons.has(entry.icon)" class="catalog-icon" :src="entry.icon" alt="" width="32" height="32" loading="lazy" referrerpolicy="no-referrer" @error="failedIcons.add(entry.icon)" />
            <IconBox v-else class="catalog-icon" :size="32" aria-hidden="true" />
            <span class="catalog-result-text">
              <strong>{{ entry.title || entry.id }}</strong>
              <small v-if="entry.tagline || entry.description">{{ entry.tagline || entry.description }}</small>
            </span>
          </UiButton>
        </li>
      </ul>
      <p v-else role="status">No apps match your search.</p>
      <form v-if="selected" class="catalog-form" @submit.prevent="install">
        <h2>{{ selected.title || selected.id }}</h2>
        <p v-if="selected.description">{{ selected.description }}</p>
        <label for="catalog-name">App name</label>
        <UiInput id="catalog-name" v-model="name" :disabled="submitting" required autocomplete="off" />
        <label for="catalog-node">Install on</label>
        <UiSelect id="catalog-node" v-model="nodeId" :options="hostOptions" :disabled="submitting" required />
        <p v-if="!hostOptions.length" role="status">An available node is required to install an app.</p>
        <p v-if="networkError" role="alert">{{ networkError }}</p>
        <p v-else-if="nodeId && !network" role="status">Checking network pools…</p>
        <fieldset v-if="network" class="network-access" :disabled="submitting">
          <legend>Network access</legend>
          <label class="network-type"><UiCheckbox id="catalog-private-ipv6" :model-value="true" disabled /> Private IPv6</label>
          <p>Included with every app. Lab hosts can reach declared ports.</p>
          <label v-if="network.requires_network" class="network-type"><UiCheckbox id="catalog-external-ip" v-model="externalIP" /> External IP</label>
          <p v-if="network.requires_network && !externalIP">Leave unchecked for private access only. No IPv4 pool is needed.</p>
          <template v-if="network.requires_network && externalIP">
            <label for="catalog-pool">External IP pool</label>
            <UiSelect id="catalog-pool" v-model="pool" required :disabled="!network.pools.length" :options="poolOptions" />
            <p v-if="!network.pools.length" role="alert">No addresses available. Configure a pool, select another host or uncheck External IP.</p>
            <p v-else>FloatLab will publish the app’s ports on an IPv4 address from this pool.</p>
          </template>
        </fieldset>
        <UiButton v-if="networkError || (network?.requires_network && externalIP)" variant="plain" type="button" :disabled="submitting" @click="refreshNetwork++">Refresh pools</UiButton>
        <p v-if="installError" role="alert">{{ installError }}</p>
        <UiButton variant="primary" type="submit" :disabled="!valid || submitting">{{ submitting ? 'Requesting install…' : 'Install and start' }}</UiButton>
      </form>
    </div>
  </DetailPanel>
</template>

<style scoped>
.catalog, .catalog-form { display: grid; gap: var(--space-2); }
.catalog { max-width: 640px; }
.catalog-results { display: grid; gap: var(--space-1); max-height: 20rem; margin: 0; padding: 2px; overflow-y: auto; list-style: none; }
.catalog-result.button { justify-content: flex-start; gap: var(--space-3); width: 100%; padding-block: var(--space-2); text-align: left; }
.catalog-result[aria-pressed='true'] { box-shadow: inset 0 0 0 1px var(--omarchy-accent); }
.catalog-icon { flex: none; object-fit: contain; }
.catalog-result-text { min-width: 0; display: grid; gap: var(--space-1); white-space: normal; overflow-wrap: anywhere; }
.catalog-result-text strong { color: var(--text-primary); font-size: var(--text-item); }
.catalog-result-text small { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.catalog-form { margin-top: var(--space-2); max-width: 480px; }
.network-access { display: grid; gap: var(--space-2); min-width: 0; margin: 0; padding: 0; border: 0; }
.network-access legend { padding: 0; margin-bottom: var(--space-2); }
.network-type { display: flex; align-items: center; gap: var(--space-2); }
.catalog-form h2 { margin: 0; font-size: var(--text-subheading); }
.catalog p { margin: 0; font-size: var(--text-status); line-height: var(--line-body); overflow-wrap: anywhere; }
.catalog-form button { justify-self: start; margin-top: var(--space-2); }
</style>
