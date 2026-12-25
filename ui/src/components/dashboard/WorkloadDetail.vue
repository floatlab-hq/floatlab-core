<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, idempotencyKey, type operations, type StackStatus, type Container, type FloatLabApi, type HostNetworkApi, type HttpApi, type LogLine, type Node, type Stack, type StackMetricSeries } from '@floatlab/client'
import { isMap, isSeq, parseDocument } from 'yaml'
import { writeNetworkPool, type Assignment } from '../../compose/placement'
import type { TerminalApi } from '../../api/client'
import { formatStorage } from '../../dashboard/format-storage'
import DeploymentRecovery from './DeploymentRecovery.vue'
import { mutate, useManagementRequest } from './management'
import ContainerConsole from './ContainerConsole.vue'
import StackActivity from './StackActivity.vue'
import StackSnapshots from './StackSnapshots.vue'
import StackStorage from './StackStorage.vue'
import ComposeEditor from '../ComposeEditor.vue'
import DetailPanel from '../DetailPanel.vue'
import UiCheckbox from '../UiCheckbox.vue'
import UiButton from '../UiButton.vue'
import UiDropdown from '../UiDropdown.vue'
import UiInput from '../UiInput.vue'
import UiPlateCard from '../UiPlateCard.vue'
import UiSelect from '../UiSelect.vue'
import UiTabs from '../UiTabs.vue'
import AppSymbol from './AppSymbol.vue'
import AppPlateActions from './AppPlateActions.vue'
import ComposePlacement from './ComposePlacement.vue'
import { appItem, composeNetwork } from '../../dashboard/live'
import type { DirectoryApp } from '../../dashboard/types'
const props = withDefaults(defineProps<{ stack: Stack; api: FloatLabApi & Partial<HttpApi & TerminalApi & Pick<HostNetworkApi, 'listNetworkPools'>>; nodes?: Node[]; app?: DirectoryApp; initialTab?: string }>(), { nodes: () => [], app: undefined, initialTab: 'containers' })
const emit = defineEmits<{ close: []; command: [args: string[], run?: boolean]; action: [action: string]; updated: []; unauthorized: []; remove: [stack: Stack, purge: boolean] }>()
const http = computed(() => props.api.request ? props.api as HttpApi : undefined)
const tab = ref('containers')
const consoleId = ref('')
const removal = ref<'delete' | 'purge'>()
const tabs = computed(() => [
  { id: 'containers', label: 'Containers' }, { id: 'logs', label: 'Logs' }, { id: 'metrics', label: 'Metrics' },
  { id: 'compose', label: 'Compose' }, { id: 'inspect', label: 'Inspect' },
  ...http.value ? [{ id: 'activity', label: 'Activity' }, { id: 'storage', label: 'Storage' }, { id: 'snapshots', label: 'Snapshots' }] : [],
  ...props.stack.replica ? [] : [{ id: 'edit', label: 'Edit Compose' }, { id: 'upgrade', label: 'Upgrade images' }],
])
const containers = ref<Container[]>([])
const error = ref('')
const loading = ref(true)
const tabError = ref('')
const tabLoading = ref(false)
const logs = ref<LogLine[]>([])
const metrics = ref<StackMetricSeries[]>([])
const inspected = ref<Stack>()
const compose = ref<string>()
const draft = ref('')
const composeValid = ref(false)
const savedWithoutApply = ref(false)
const applyError = ref('')
const applyProgress = ref('')
const composeConflict = ref(false)
const fallbackPlacement = computed<Assignment[]>(() => {
  const name = (id: string) => props.nodes.find(node => node.id === id)?.name ?? id
  const nodes: Assignment[] = [{ name: name(props.stack.primary_node), role: 'primary' }]
  if (props.stack.secondary_node) nodes.push({ name: name(props.stack.secondary_node), role: 'secondary' })
  return nodes
})
const range = ref('1h')
const logContainer = ref('all')
const inspectContainer = ref('app')
const images = ref<Record<string, string>>({})
const saving = ref(false)
type Preview = operations['previewComposeMigration']['responses'][200]['content']['application/json']
type Migration = operations['applyComposeMigration']['responses'][200]['content']['application/json']
const placement = ref<Preview>()
const { busy: migrating, run: runMigration, error: migrationError, notice: migrationNotice } = useManagementRequest(() => emit('unauthorized'))
const migrationPath = computed(() => '/stacks/' + encodeURIComponent(props.stack.id) + '/compose/migration')
function previewMigration() {
  const api = http.value
  if (!api) return
  return runMigration(async () => {
    placement.value = undefined
    const preview = await api.request(migrationPath.value) as Preview
    if (preview.stack_id !== props.stack.id) throw new Error('Unexpected app in placement preview')
    if (preview.required) placement.value = preview
    else migrationNotice.value = 'No placement conversion needed.'
  })
}
function applyMigration() {
  const api = http.value
  const revision = placement.value?.revision
  if (!api || !revision || saving.value || draft.value !== compose.value) return
  return runMigration(async () => {
    placement.value = undefined
    saving.value = true
    try {
      const result = await mutate(api, migrationPath.value, 'POST', { revision }) as Migration
      migrationNotice.value = 'Placement converted. Original saved to ' + result.backup_path
      compose.value = undefined
      emit('updated')
      await loadTab()
    } finally { saving.value = false }
  })
}
const item = computed(() => {
  const app = props.app ?? appItem(props.stack, props.nodes)
  return saving.value ? { ...app, actionPending: true } : app
})
const message = ref('')
const imageWarnings = ref<string[]>([])
const visibleImageWarnings = computed(() => [...new Set([...(props.stack.image_warnings ?? []), ...imageWarnings.value])])
const upgradeOptions = [{ value: 'disabled', label: 'Disabled' }, { value: 'patch', label: 'Patch' }, { value: 'minor', label: 'Minor' }, { value: 'major', label: 'Major' }]
const policyDraft = ref<Record<string, string>>({})
const policyServices = computed(() => {
  try {
    const document = parseDocument(compose.value ?? '', { merge: true })
    const source = document.toJS() as { services?: Record<string, { image?: string; build?: unknown; 'x-fl-auto-upgrade'?: string; 'x-fl-managed-image'?: string }> } | null
    return Object.entries(source?.services ?? {}).flatMap(([name, service]) => {
      if (!service?.image || service.build) return []
      const fixed = service.image.includes('@') && service['x-fl-managed-image'] !== service.image
      return [{ name, fixed, policy: fixed ? 'disabled' : service['x-fl-auto-upgrade'] || 'patch', editable: isMap(document.getIn(['services', name], true)) }]
    })
  } catch { return [] }
})
const policyChanges = computed(() => policyServices.value.filter(service => !service.fixed && service.editable && policyDraft.value[service.name] && policyDraft.value[service.name] !== service.policy))
const services = computed(() => [...new Map(containers.value.map(container => [container.service ?? container.name, { name: container.service ?? container.name, image: container.image }])).values()])
const imageChanges = computed(() => Object.fromEntries(services.value.filter(service => images.value[service.name]?.trim() && images.value[service.name]!.trim() !== service.image).map(service => [service.name, images.value[service.name]!.trim()])))
const containerOptions = computed(() => [{ value: 'all', label: 'All containers' }, ...containers.value.map(container => ({ value: container.id, label: container.service ?? container.name }))])
const inspectFields = computed(() => {
  const host = (id?: string | null) => props.nodes.find(node => node.id === id)?.name ?? id
  if (inspectContainer.value !== 'app') {
    const item = containers.value.find(container => container.id === inspectContainer.value)
    if (!item) return
    return {
      'Container ID': item.id, Name: item.name, Service: item.service, Image: item.image, Host: host(item.node_id),
      Status: item.status, Health: item.health ?? 'Unknown', Started: item.started_at,
      CPU: item.cpu_pct != null ? `${item.cpu_pct}%` : undefined,
      Memory: item.mem_bytes != null ? formatStorage(item.mem_bytes) : undefined,
      'Memory limit': item.mem_limit != null ? formatStorage(item.mem_limit) : undefined,
    }
  }
  const stack = inspected.value
  if (!stack) return
  return {
    'App ID': stack.id, Name: stack.name, State: stack.state, 'Primary host': host(stack.primary_node),
    'Secondary host': host(stack.secondary_node) || 'None', Owner: host(stack.owner_node), Dataset: stack.dataset_path,
    Failover: stack.failover_mode, 'Trigger after': stack.auto_trigger_after, Created: stack.created_at, Updated: stack.updated_at,
    Source: stack.replica ? 'Peer' : 'Local', 'Stale data': stack.stale ? 'Yes' : undefined,
    'Last observed': stack.observed_at, Generation: stack.observed_generation, Revision: stack.observed_revision,
    'Image warnings': stack.image_warnings?.join(' · '),
  }
})
let active = true
let containerGeneration = 0
let tabGeneration = 0
let timer: ReturnType<typeof setInterval> | undefined
let applyTimer: ReturnType<typeof setTimeout> | undefined
let applyRequest: { original: string; value: string; key: string } | undefined
function openTab(value: string) {
  removal.value = value === 'delete' || value === 'purge' ? value : undefined
  if (!removal.value) tab.value = value
}
watch(() => props.initialTab, openTab, { immediate: true })
function cancelRemoval() {
  removal.value = undefined
  if (props.initialTab === 'delete' || props.initialTab === 'purge') emit('action', 'open')
}
function removeApp() {
  if (!removal.value || saving.value || props.stack.replica || props.app?.actionPending) return
  emit('remove', props.stack, removal.value === 'purge')
}
watch(() => props.stack, async () => {
  const generation = ++containerGeneration
  loading.value = true; error.value = ''
  try {
    const value = await props.api.listContainers(props.stack.id)
    if (active && generation === containerGeneration) {
      containers.value = value
      for (const container of value) images.value[container.service ?? container.name] ??= container.image
    }
  } catch (cause) { if (active && generation === containerGeneration) error.value = cause instanceof Error ? cause.message : 'Containers unavailable' }
  finally { if (active && generation === containerGeneration) loading.value = false }
  if (props.stack.replica && ['edit', 'upgrade'].includes(tab.value)) tab.value = 'containers'
}, { immediate: true })
async function loadTab() {
  const generation = ++tabGeneration
  tabError.value = ''; message.value = ''; tabLoading.value = true
  try {
    if (tab.value === 'logs') {
      const value = logContainer.value !== 'all' ? await props.api.getContainerLogs(logContainer.value, { tail: 200 }) : await props.api.getStackLogs(props.stack.id, { tail: 200 })
      if (active && generation === tabGeneration) logs.value = value
    } else if (tab.value === 'metrics') {
      const value = await props.api.getStackStats(props.stack.id, range.value)
      if (active && generation === tabGeneration) metrics.value = value
    } else if (['compose', 'edit', 'upgrade'].includes(tab.value) && compose.value === undefined) {
      const value = await props.api.getStackConfig(props.stack.id)
      if (active && generation === tabGeneration) { compose.value = value; draft.value = value }
    } else if (tab.value === 'inspect') {
      const value = await props.api.getStack(props.stack.id)
      if (active && generation === tabGeneration) inspected.value = value
    }
  } catch (cause) { if (active && generation === tabGeneration) tabError.value = cause instanceof Error ? cause.message : 'Information unavailable' }
  finally { if (active && generation === tabGeneration) tabLoading.value = false }
}
watch([tab, range, logContainer], () => { void loadTab() }, { immediate: true })

const network = ref<StackStatus>()
const callers = ref<Stack[]>([])
const callerError = ref(false)
async function refreshNetwork() {
  const id = props.stack.id
  if (!props.api.getStackStatus || props.stack.replica) return
  const value = await props.api.getStackStatus(id).catch(() => undefined)
  if (active && props.stack.id === id) network.value = value
}
watch(() => [props.stack.id, props.stack.replica], () => {
  network.value = undefined
  void refreshNetwork()
}, { immediate: true })
watch(tab, async value => {
  if (value !== 'edit') return
  callerError.value = false
  try {
    const stacks = await props.api.listStacks()
    if (active) callers.value = stacks.filter(s => s.id !== props.stack.id)
  } catch { callerError.value = true }
}, { immediate: true })
const allowPath = ['x-fl-stack', 'network', 'allow_from']
const allowed = computed(() => {
  const doc = parseDocument(draft.value)
  const header = doc.get('x-fl-stack')
  if (doc.errors.length || !isMap(header) || header.anchor) return
  const policy = header.get('network')
  if (policy !== undefined && (!isMap(policy) || policy.anchor)) return
  const list = doc.getIn(allowPath)
  if (list === undefined) return [] as string[]
  if (!isSeq(list) || list.anchor) return
  const ids: unknown[] = list.toJSON()
  return ids.every((v): v is string => typeof v === 'string') ? ids : undefined
})
function selectCaller(id: string, grant: boolean) {
  if (!allowed.value) return
  const doc = parseDocument(draft.value)
  const ids = allowed.value.filter(value => value !== id)
  if (grant) ids.push(id)
  doc.setIn(allowPath, doc.createNode(ids))
  draft.value = doc.toString()
}

const repairPools = ref<{ value: string; label: string }[]>([])
const needsPool = computed(() => tab.value === 'edit' && props.stack.state === 'Failed' && !props.stack.replica &&
  compose.value && composeNetwork(compose.value).ports.length && !parseDocument(compose.value).has('x-fl-network-pool'))
watch(() => needsPool.value ? props.stack.primary_node : undefined, async (host, _, onCleanup) => {
  repairPools.value = []
  if (!host || !props.api.listNetworkPools) return
  let cancelled = false
  onCleanup(() => { cancelled = true })
  const pools = await props.api.listNetworkPools().catch(() => [])
  if (!cancelled) repairPools.value = pools.filter(pool => pool.membership_resolved && pool.node_ids.includes(host))
    .map(pool => ({ value: pool.name, label: pool.name + ' · ' + pool.start_ip + ' – ' + pool.end_ip }))
}, { immediate: true })
const repairPool = computed({
  get: () => String(parseDocument(draft.value).get('x-fl-network-pool') ?? '').replaceAll('$$', () => '$'),
  set: (value: string) => { draft.value = writeNetworkPool(draft.value, value) },
})

const validDraft = computed(() => !saving.value && !props.stack.replica && !props.app?.actionPending && compose.value !== undefined && composeValid.value && draft.value.trim() !== '' && !composeConflict.value)
const canSave = computed(() => validDraft.value && draft.value !== compose.value)
const canApply = computed(() => canSave.value || (validDraft.value && savedWithoutApply.value))

async function pollApply(id: string) {
  try {
    const result = await props.api.getOperation(id)
    if (!active) return
    applyError.value = ''
    if (result.state === 'failed') {
      saving.value = false
      applyProgress.value = ''
      applyError.value = result.error || 'Could not apply Compose'
      emit('updated')
      return
    }
    if (result.state === 'succeeded') {
      applyProgress.value = 'Changes applied. Reloading Compose…'
      const value = await props.api.getStackConfig(props.stack.id)
      if (!active) return
      compose.value = value
      draft.value = value
      savedWithoutApply.value = false
      policyDraft.value = {}
      applyProgress.value = props.stack.state === 'Failed' ? 'Compose applied. Choose Start to retry the app.' : 'Compose applied.'
      saving.value = false
      emit('updated')
      return
    }
  } catch (cause) {
    if (active) applyError.value = cause instanceof Error ? cause.message : 'Could not read apply status'
  }
  if (active) applyTimer = setTimeout(() => { void pollApply(id) }, 2_000)
}

async function saveCompose(apply: boolean) {
  if (!(apply ? canApply.value : canSave.value) || compose.value === undefined) return
  saving.value = true
  applyError.value = ''
  applyProgress.value = 'Validating Compose…'
  imageWarnings.value = []
  const original = compose.value
  const value = draft.value
  try {
    await props.api.validateCompose({ stack_id: props.stack.id, compose_file: value, deployment: apply })
    if (!active) return
    if (!apply) {
      const saved = await props.api.updateCompose(props.stack.id, value, idempotencyKey(), original)
      if (!active) return
      compose.value = draft.value = saved.compose_file
      savedWithoutApply.value = true
      imageWarnings.value = saved.image_warnings ?? []
      policyDraft.value = {}
      applyRequest = undefined
      applyProgress.value = 'Compose saved. Running containers are unchanged.'
      saving.value = false
      emit('updated')
      return
    }
    if (applyRequest?.value !== value || applyRequest.original !== original) applyRequest = { original, value, key: idempotencyKey() }
    const accepted = await props.api.applyCompose(props.stack.id, value, applyRequest.key, original)
    if (!active) return
    applyRequest = undefined
    imageWarnings.value = accepted.image_warnings ?? []
    applyProgress.value = 'Applying Compose…'
    void pollApply(accepted.operation_id)
  } catch (cause) {
    if (!active) return
    if (!(cause instanceof ApiError) || cause.status !== 0) applyRequest = undefined
    composeConflict.value = cause instanceof ApiError && cause.code === 'compose_changed'
    saving.value = false
    applyProgress.value = ''
    applyError.value = cause instanceof Error ? cause.message : 'Could not save Compose'
  }
}

async function reloadSavedCompose() {
  if (saving.value) return
  saving.value = true
  try {
    const saved = await props.api.getStackConfig(props.stack.id)
    if (!active) return
    compose.value = saved
    composeConflict.value = false
    applyError.value = ''
    applyProgress.value = 'Saved Compose reloaded. Review it before applying your draft.'
  } catch (cause) {
    if (active) applyError.value = cause instanceof Error ? cause.message : 'Could not load saved Compose'
  } finally { if (active) saving.value = false }
}

async function save(kind: 'images' | 'policies') {
  if (saving.value || props.stack.replica) return
  if (kind === 'images' && !Object.keys(imageChanges.value).length) return
  if (kind === 'policies' && !policyChanges.value.length) return
  saving.value = true; tabError.value = ''; message.value = ''
  try {
    if (kind === 'policies') {
      const original = compose.value
      const document = parseDocument(original ?? '')
      for (const service of policyChanges.value) document.setIn(['services', service.name, 'x-fl-auto-upgrade'], policyDraft.value[service.name])
      const value = document.toString()
      await props.api.validateCompose({ stack_id: props.stack.id, compose_file: value })
      const saved = await props.api.updateCompose(props.stack.id, value, idempotencyKey(), original)
      if (active) {
        compose.value = saved.compose_file
        imageWarnings.value = saved.image_warnings ?? []
        if (draft.value === original) draft.value = saved.compose_file
        policyDraft.value = {}
        message.value = 'Upgrade settings saved.'
      }
    } else {
      await props.api.upgradeStack(props.stack.id, imageChanges.value, idempotencyKey())
      if (active) message.value = 'Image upgrade accepted.'
    }
    if (active) emit('updated')
  } catch (cause) { if (active) tabError.value = cause instanceof Error ? cause.message : 'Could not save changes' }
  finally { if (active) saving.value = false }
}
function showContainer(id: string, target: 'logs' | 'inspect') {
  if (target === 'logs') logContainer.value = id
  else inspectContainer.value = id
  tab.value = target
}
function appAction(action: string) {
  if (action === 'logs') { logContainer.value = 'all'; tab.value = 'logs' }
  else if (action === 'delete' || action === 'purge' || action === 'snapshots') openTab(action)
  else emit('action', action)
}
onMounted(() => { timer = setInterval(() => { if (document.visibilityState === 'visible' && tab.value === 'containers') void refreshNetwork()
  if (document.visibilityState === 'visible' && ['logs', 'metrics'].includes(tab.value) && !tabLoading.value) void loadTab() }, 5_000) })
onBeforeUnmount(() => { active = false; clearInterval(timer); clearTimeout(applyTimer); containerGeneration++; tabGeneration++ })
const containerLabels = { running: 'Running', stopped: 'Stopped', starting: 'Starting', paused: 'Paused', error: 'Error' }
</script>
<template>
  <DetailPanel :title="stack.name" @close="emit('close')">
    <template #identity><AppSymbol :name="stack.name" :logo="item.logo" /></template>
    <div class="workload-meta">
      <span v-if="stack.state === 'RunningBackup'" role="status">Serving from standby</span>
      <span v-if="item.host">{{ item.host }}</span>
      <code v-if="network?.stack_ip || (item.address && item.address !== '—')">{{ network?.stack_ip || item.address }}</code>
      <code v-if="item.ports?.length">Ports {{ item.ports.join(', ') }}</code>
    </div>
    <div class="workload-plates" aria-label="App state and protection">
      <div v-for="kind in ['runtime', 'replication', 'backup'] as const" :key="kind">
        <span>{{ kind }}</span>
        <AppPlateActions :app="item" :kind="kind" @action="appAction" />
      </div>
    </div>
    <DeploymentRecovery v-if="stack.state === 'Failed' && http" :key="stack.id" :stack="stack" :api="http" @unauthorized="emit('unauthorized')" @updated="emit('updated')" />
    <p v-if="stack.replica">Cached peer view. {{ stack.state === 'Failed' && http ? 'Recovery requests go to the primary node.' : "Make changes on the app's primary node." }}</p>
    <form v-else-if="removal" aria-label="Confirm app removal" @submit.prevent="removeApp">
      <strong>{{ removal === 'purge' ? `Permanently purge ${stack.name} and its ZFS data?` : `Terminate ${stack.name}?` }}</strong>
      <p>{{ removal === 'purge' ? 'All project datasets and snapshots on the project hosts will be destroyed. This cannot be undone.' : 'Containers, networks, volumes and the published IP will be removed. Project datasets and configuration will be kept.' }}</p>
      <div class="workload-actions">
        <UiButton type="submit" variant="primary" :disabled="item.actionPending">{{ removal === 'purge' ? 'Purge app data' : 'Terminate app' }}</UiButton>
        <UiButton variant="surface" :disabled="saving" @click="cancelRemoval">Cancel</UiButton>
      </div>
    </form>
    <UiTabs v-model="tab" :tabs="tabs" label="App detail">
      <p v-if="tabError" role="alert">{{ tabError }} <UiButton v-if="!['edit', 'upgrade'].includes(tab)" variant="plain" @click="loadTab">Retry</UiButton></p>
      <p v-if="message" role="status">{{ message }}</p>
      <ul v-if="visibleImageWarnings.length && ['edit', 'upgrade'].includes(tab)" aria-label="Image resolution warnings">
        <li v-for="warning in visibleImageWarnings" :key="warning">{{ warning }}</li>
      </ul>
      <template v-if="tab === 'containers'">
        <section v-if="network?.private_network_status" aria-label="Private network">
          <h3>Private IPv6 · {{ network.private_network_status }}</h3>
          <code v-if="network.private_ipv6">{{ network.private_ipv6 }}</code>
          <p v-if="network.private_prefix">{{ network.private_prefix }}</p>
          <p v-for="port in network.private_ports" :key="port.protocol + port.port">
            {{ port.port }}/{{ port.protocol }} → {{ port.service }}:{{ port.target }}
          </p>
          <p v-if="network.private_network_error" role="status">{{ network.private_network_error }}</p>
        </section>
        <p v-if="error" role="alert">{{ error }}</p>
        <p v-else-if="loading">Loading containers…</p>
        <p v-else-if="!containers.length">No containers</p>
        <section v-for="container in containers" :key="container.id" class="container-detail" :aria-label="container.name">
          <h3>{{ container.service ?? container.name }}</h3>
          <p>{{ container.image }} · {{ container.status }}<template v-if="container.health"> · {{ container.health }}</template></p>
          <div class="workload-actions">
            <UiButton variant="surface" @click="showContainer(container.id, 'logs')">View logs</UiButton>
            <UiButton variant="surface" @click="showContainer(container.id, 'inspect')">Inspect</UiButton>
            <template v-if="!stack.replica">
              <UiDropdown :label="`${container.name} state`" :heading="container.service ?? container.name" :summary="container.status" :items="[{ id: 'start', label: 'Start container', disabled: ['running', 'starting', 'paused'].includes(container.status) }, ...(['running', 'paused'].includes(container.status) ? [{ id: 'pause', label: container.status === 'paused' ? 'Resume container' : 'Pause container', disabled: true, title: 'Pause and resume are not supported by the appliance API yet' }] : []), { id: 'stop', label: 'Stop container', disabled: !['running', 'starting', 'paused'].includes(container.status) }]" @select="name => emit('command', [name, stack.id, container.id])">
                <template #trigger="{ toggle, open, controls }"><UiPlateCard compact :label="containerLabels[container.status]" :busy="container.status === 'starting'" :tone="container.status === 'error' ? 'error' : 'default'" :active="container.status === 'running'" :disabled="item.actionPending" :aria-label="`${container.name} state actions`" aria-haspopup="menu" :aria-expanded="open" :aria-controls="controls" @click="toggle" /></template>
              </UiDropdown>
              <UiButton variant="surface" :disabled="container.status !== 'running'" :aria-expanded="consoleId === container.id" @click="consoleId = consoleId === container.id ? '' : container.id">Run command…</UiButton>
            </template>
            <UiPlateCard v-else compact :label="containerLabels[container.status]" :active="container.status === 'running'" disabled />
          </div>
          <ContainerConsole v-if="!stack.replica && container.status === 'running' && consoleId === container.id" :api="api" :container="container" @close="consoleId = ''" />
        </section>
      </template>
      <StackActivity v-else-if="tab === 'activity' && http" :api="http" :stack="stack" :nodes="nodes" @changed="emit('updated')" @unauthorized="emit('unauthorized')" />
      <StackStorage v-else-if="tab === 'storage' && http" :key="stack.id" :api="http" :stack="stack" :nodes="nodes" @changed="emit('updated')" @unauthorized="emit('unauthorized')" />
      <StackSnapshots v-else-if="tab === 'snapshots' && http" :api="http" :stack="stack" @changed="emit('updated')" @unauthorized="emit('unauthorized')" />
      <template v-else-if="tab === 'logs'">
        <div class="tab-controls"><UiSelect v-model="logContainer" :options="containerOptions" aria-label="Log source" /><UiButton variant="surface" :disabled="tabLoading" @click="loadTab">Refresh logs</UiButton></div>
        <pre v-if="logs.length" class="log-output">{{ logs.map(line => `${line.ts} ${line.stream}: ${line.msg}`).join('\n') }}</pre>
        <p v-else-if="!tabError">{{ tabLoading ? 'Loading logs…' : 'No recent logs' }}</p>
      </template>
      <template v-else-if="tab === 'metrics'">
        <div class="tab-controls"><UiSelect v-model="range" :options="['1h', '6h', '24h', '7d'].map(value => ({ value, label: value }))" aria-label="Metrics range" required /><UiButton variant="surface" :disabled="tabLoading" @click="loadTab">Refresh metrics</UiButton></div>
        <dl v-if="metrics.length" class="metric-values"><template v-for="series in metrics" :key="series.label"><dt>{{ series.label }}</dt><dd>{{ series.points.at(-1)?.value ?? '—' }} {{ series.unit }}</dd></template></dl>
        <p v-else-if="!tabError">{{ tabLoading ? 'Loading metrics…' : 'No metrics available' }}</p>
      </template>
      <template v-else-if="tab === 'compose'">
        <section v-if="http && !stack.replica" aria-label="Placement migration">
          <UiButton variant="surface" :disabled="migrating || saving || tabLoading" @click="previewMigration">Check legacy placement</UiButton>
          <template v-if="placement">
            <p>Convert placement to named hosts in x-fl-stack.nodes. The host saves a private backup first. Containers keep running.</p>
            <ul><li v-for="change in placement.changes" :key="change.field">{{ change.field }} ({{ change.node_id }}) → {{ change.node_name }} · {{ change.role }}</li></ul>
            <p v-if="draft !== compose">Save or discard your Compose edits before converting.</p>
            <UiButton variant="primary" :disabled="migrating || saving || draft !== compose || !placement.revision" @click="applyMigration">Back up and convert placement</UiButton>
            <UiButton variant="plain" @click="placement = undefined">Cancel</UiButton>
          </template>
          <p v-if="migrating" role="status">Checking placement…</p>
          <p v-if="migrationError" role="alert">{{ migrationError }}</p>
          <p v-if="migrationNotice" role="status">{{ migrationNotice }}</p>
        </section>
        <pre v-if="compose !== undefined">{{ compose || 'No Compose configuration' }}</pre><p v-else-if="!tabError">Loading Compose…</p>
      </template>
      <template v-else-if="tab === 'inspect'">
        <UiSelect v-model="inspectContainer" :options="[{ value: 'app', label: 'App' }, ...containerOptions.slice(1)]" aria-label="Inspect target" />
        <dl v-if="inspectFields" class="inspection">
          <template v-for="(value, label) in inspectFields" :key="label">
            <template v-if="value != null && value !== ''"><dt>{{ label }}</dt><dd>{{ value }}</dd></template>
          </template>
        </dl>
        <p v-else-if="!tabError">{{ tabLoading ? 'Loading inspection…' : 'Select an available container or the app.' }}</p>
      </template>
      <section v-else-if="tab === 'edit' && !stack.replica" class="compose-edit" aria-label="Compose configuration">
        <template v-if="needsPool">
          <label v-if="repairPools.length" for="repair-pool">External IP pool</label>
          <UiSelect v-if="repairPools.length" id="repair-pool" v-model="repairPool" :options="repairPools" :disabled="saving" />
          <p v-else>For published ports, set x-fl-network-pool to a pool on the primary host or configure its default pool.</p>
        </template>
        <fieldset v-if="allowed" :disabled="saving">
          <legend>Private network access</legend>
          <p>Lab hosts can connect. Select other apps that can reach all declared private ports.</p>
          <p v-if="callerError" role="status">Could not load apps. Edit allow_from in Compose.</p>
          <label v-for="caller in callers" :key="caller.id" class="private-caller">
            <UiCheckbox :model-value="allowed.includes(caller.id)" @update:model-value="selectCaller(caller.id, $event)" />
            {{ caller.name }} · {{ nodes.find(n => n.id === caller.primary_node)?.name ?? caller.primary_node }}
          </label>
          <label v-for="id in allowed.filter(value => !callers.some(c => c.id === value))" :key="id" class="private-caller">
            <UiCheckbox :model-value="true" @update:model-value="selectCaller(id, $event)" /> {{ id }}
          </label>
        </fieldset>
        <div class="compose-layout">
          <ComposeEditor id="app-compose-editor" v-model="draft" :disabled="saving || compose === undefined" @validity="composeValid = $event" @keydown.esc.stop />
          <ComposePlacement :model-value="compose ?? ''" :nodes="nodes" :fallback="fallbackPlacement" read-only />
        </div>
        <p v-if="applyError" role="alert">{{ applyError }}</p>
        <p v-if="applyProgress" role="status">{{ applyProgress }}</p>
        <div class="workload-actions">
          <UiButton variant="surface" :disabled="!canSave" @click="saveCompose(false)">Save Compose</UiButton>
          <UiButton variant="surface" :disabled="!canApply" @click="saveCompose(true)">{{ savedWithoutApply && draft === compose ? 'Apply saved Compose' : 'Save & Apply' }}</UiButton>
          <UiButton v-if="composeConflict" variant="plain" :disabled="saving" @click="reloadSavedCompose">Reload saved Compose</UiButton>
        </div>
        <UiButton v-if="compose === undefined && !tabLoading" variant="plain" @click="loadTab">Retry loading Compose</UiButton>
      </section>
      <template v-else-if="tab === 'upgrade' && !stack.replica">
        <form aria-label="Manual image upgrade" @submit.prevent="save('images')">
          <p>Set replacement images for the services you want to upgrade.</p><p v-if="error" role="alert">{{ error }}</p><p v-else-if="!services.length">{{ loading ? 'Loading images…' : 'No container images available' }}</p>
          <label v-for="service in services" :key="service.name" class="image-field">{{ service.name }}<UiInput v-model="images[service.name]" :aria-label="`Image for ${service.name}`" variant="field" required :disabled="saving" /></label>
          <UiButton variant="surface" type="submit" :disabled="saving || !Object.keys(imageChanges).length">{{ saving ? 'Upgrading…' : 'Upgrade images' }}</UiButton>
        </form>
        <form v-if="policyServices.length" class="upgrade-policy" aria-label="Automatic upgrades" @submit.prevent="save('policies')">
          <h3>Automatic upgrades</h3>
          <p>Disabled services alert you when an upgrade is available.</p>
          <label v-for="service in policyServices" :key="service.name" class="image-field">
            {{ service.name }}<span v-if="service.fixed">Fixed digest</span>
            <UiSelect
              :model-value="policyDraft[service.name] || service.policy"
              :options="upgradeOptions"
              :aria-label="`Automatic upgrades for ${service.name}`"
              :disabled="saving || service.fixed || !service.editable"
              required
              @update:model-value="value => { if (typeof value === 'string') policyDraft[service.name] = value }"
            />
          </label>
          <UiButton variant="surface" type="submit" :disabled="saving || !policyChanges.length">Save upgrade settings</UiButton>
        </form>
        <UiButton v-if="compose === undefined && !tabLoading" variant="plain" @click="loadTab">Retry loading upgrade settings</UiButton>
      </template>
    </UiTabs>
  </DetailPanel>
</template>
<style scoped>
.workload-meta { display: flex; align-items: center; gap: 6px 16px; flex-wrap: wrap; color: var(--dim); margin: -12px 0 18px; }
.workload-meta:empty { display: none; }
.workload-meta code { font: 12px var(--font-mono); }
.container-detail h3 { font-size: 15px; margin: 4px 0; }
.container-detail p { color: var(--dim); margin: 4px 0 16px; }
.workload-actions { align-items: center; }
.private-caller { display: flex; align-items: center; gap: 8px; overflow-wrap: anywhere; }
.workload-plates, .workload-actions, .tab-controls { display: flex; flex-wrap: wrap; gap: 8px; }
.workload-plates { gap: 14px; }
.workload-plates > div { display: grid; gap: 4px; }
.workload-plates > div > span:first-child { text-transform: capitalize; font-size: 12px; color: var(--dim); }
.workload-plates, .tab-controls { margin-bottom: 16px; }
.container-detail + .container-detail { border-top: 1px solid var(--line); }
.container-detail { padding: 12px 0; overflow-wrap: anywhere; }
pre { max-height: 480px; overflow: auto; padding: 12px; background: var(--surface-canvas); font-size: var(--text-meta); white-space: pre-wrap; overflow-wrap: anywhere; }
.metric-values { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 12px; }
.inspection { display: grid; grid-template-columns: minmax(7rem, 25%) minmax(0, 1fr); gap: var(--space-3); overflow-wrap: anywhere; }
.inspection dt { font-size: var(--text-meta); }
[aria-label="Confirm app removal"] { padding: var(--space-3); border: 1px solid var(--status-warning); margin-bottom: var(--space-3); }
dd { margin: 0; }
form, .compose-edit { display: grid; gap: 12px; }
.compose-layout { display: grid; grid-template-columns: minmax(0, 1fr) minmax(10rem, 26%); align-items: start; gap: 12px; }
fieldset { min-width: 0; }
@container (max-width: 660px) { .compose-layout { grid-template-columns: minmax(0, 1fr); } }
.image-field { display: grid; gap: 6px; }
.upgrade-policy { margin-top: 24px; }
p { overflow-wrap: anywhere; }
[role="alert"] { color: var(--status-error); }
</style>
