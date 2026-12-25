<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { IconDownload, IconFileImport, IconFilePlus } from '@tabler/icons-vue'
import { ApiError, CommandEngine, idempotencyKey, type DashboardApi, type FloatLabApi, type Node, type Stack, type NodeStats, type StorageStats, type Notification, type RaftHealth, type LogLine, type StackMetricSeries, type UpdateApi, type BackupApi, type BackupRestoreApi, type BackupTarget, type components } from '@floatlab/client'
import type { Alert, AlertsApi, LabDNSApi, LabDNSStatus, StackMoveApi, Operation, HostNetworkApi, NetworkPool, HttpApi, FailoverApi, FailoverPreview, FailoverRequest } from '@floatlab/client'
import { appItem, auditEvent, hostItem, labEvent, latest, workloadMetrics } from '../../dashboard/live'
import type { PoolSummary, StorageDataset } from '../../dashboard/types'
import { protectionStatus } from '../../dashboard/protection'
import { readPlacement } from '../../compose/placement'
import UiPlateCard from '../UiPlateCard.vue'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import UiSwitch from '../UiSwitch.vue'
import AppPlateActions from './AppPlateActions.vue'
import type { AuditEntry } from '@floatlab/client'
import DetailPanel from '../DetailPanel.vue'
import CommandConsole from '../CommandConsole.vue'
import LabDashboard from './LabDashboard.vue'
import CreateApp from './CreateApp.vue'
import AppCatalog from './AppCatalog.vue'
import WorkloadDetail from './WorkloadDetail.vue'
import LabEventLog from './LabEventLog.vue'
import UiNodePlate from './UiNodePlate.vue'
import LiveHostDetail from './LiveHostDetail.vue'
import type { LabApi } from '@floatlab/client'
import ActivityCenter from './ActivityCenter.vue'
import LabMembership from './LabMembership.vue'
import SystemSettings from './SystemSettings.vue'
import NetworkSettings from './NetworkSettings.vue'
import BackupTargets from './BackupTargets.vue'
import LabDNSSettings from './LabDNSSettings.vue'
import StackArchive from './StackArchive.vue'
import NotificationDestinations from './NotificationDestinations.vue'
import { notificationSettingsApi, type StackArchiveApi } from '@floatlab/client'
const props = defineProps<{ api: DashboardApi & FloatLabApi & Partial<UpdateApi & BackupApi & BackupRestoreApi & StackMoveApi & FailoverApi & HttpApi & StackArchiveApi & HostNetworkApi & LabApi & Pick<AlertsApi, 'listAlerts'> & LabDNSApi> }>()
const http = computed(() => props.api.request ? props.api as HttpApi : undefined)
const networkApi = computed(() => http.value && props.api.getHostNetwork ? props.api as HttpApi & HostNetworkApi : undefined)
const membershipApi = computed(() => http.value && props.api.getLabStatus ? props.api as HttpApi & LabApi : undefined)
const archiveApi = computed(() => props.api.exportStackArchive && props.api.importStackArchive ? props.api as StackArchiveApi & Partial<Pick<StackMoveApi, 'getOperation'>> : undefined)
const notificationApi = computed(() => props.api.request ? notificationSettingsApi(props.api as HttpApi) : undefined)
const updateApi = computed(() => props.api.listUpdateReleases && props.api.getUpdateStatus && props.api.runUpdateAction ? props.api as UpdateApi : undefined)
const restoreApi = computed(() => props.api.listBackups && props.api.getBackupConfig && props.api.restoreBackup ? props.api as BackupRestoreApi : undefined)
const backupApi = computed(() => props.api.listBackupTargets && props.api.putBackupTarget && props.api.removeBackupTarget && props.api.triggerReplication && props.api.listReplication ? props.api as BackupApi & Partial<BackupRestoreApi> : undefined)
const emit = defineEmits<{ logout: [] }>()
const nodes = ref<Node[]>([])
const stacks = ref<Stack[]>([])
const notifications = ref<Notification[]>([])
const activity = ref<AuditEntry[]>([])
const setupAlerts = ref<Alert[]>([])
const labDNS = ref<LabDNSStatus>()
const hasDNSAlert = computed(() => setupAlerts.value.some(alert => alert.rule_id === 'setup.dns'))
const raft = ref<RaftHealth>()
const stats = ref<Record<string, NodeStats>>({})
const storage = ref<Record<string, StorageStats>>({})
const appStorage = ref(new Map<string, number>())
const storageKey = (hostId: string, dataset: string) => JSON.stringify([hostId, dataset])
const logs = ref<Record<string, LogLine[]>>({})
const stackMetrics = ref<Record<string, StackMetricSeries[]>>({})
const loading = ref(false)
const errors = ref<string[]>([])
const selected = ref('')
const selectedApp = ref('')
const creating = ref(false)
const utility = ref('')
const commandConsole = ref<InstanceType<typeof CommandConsole>>()
const hosts = computed(() => nodes.value.map(node => hostItem(node, stacks.value, stats.value[node.id], storage.value[node.id])))
const protection = ref<Record<string, { targets: BackupTarget[]; jobs: Record<string, unknown>[]; error?: string; unavailable?: boolean }>>({})
const pendingActions = ref(new Set<string>())
type OperationProgress = { name: string; host: string; published?: boolean; address?: string; operationId?: string; state: Operation['state']; checkpoint?: string; error?: string }
const moves = ref<Record<string, OperationProgress>>({})
const failovers = ref<Record<string, OperationProgress>>({})
const installs = ref<Record<string, OperationProgress & { warnings: string }>>({})
function installed(name: string, warnings: string, operationId: string, id: string) {
  installs.value[id] = { name, warnings, operationId, state: 'pending', host: '' }
  if (utility.value === 'install-app') void close()
  void refresh()
  void pollOperation(id, 'install')
}
function installMessage(install: OperationProgress) {
  if (install.state === 'succeeded') return install.name + ' started' + (install.address ? ' · ' + install.address : '')
  if (install.state === 'failed') return install.name + ' installation failed'
  return 'Installing ' + install.name + '…'
}
const removals = ref<Record<string, OperationProgress & { purge: boolean }>>({})
const operations = { move: moves, failover: failovers, removal: removals, install: installs }
const pollingOperations = new Set<string>()
const moveDestination = ref('')
const movePool = ref('')
const movePools = ref<NetworkPool[]>([])
const moveSubmitError = ref('')
const moveRequestKeys = new Map<string, { request: string; key: string }>()
const failoverRequestKeys = new Map<string, { request: string; key: string }>()
const failoverPreview = ref<FailoverPreview>()
const legacyStandby = ref('')
const failoverError = ref('')
const failoverName = ref('')
const failoverPool = ref('')
const failoverPools = ref<NetworkPool[]>([])
const primaryFenced = ref(false)
let previewGeneration = 0
const moveHosts = (stack?: Stack) => stack ? nodes.value.filter(node => node.id !== stack.primary_node && node.status !== 'offline') : []
const canMove = (stack: Stack) => Boolean(props.api.moveStack && stack.state === 'RunningPrimary' && moveHosts(stack).length)
const canFailover = (stack: Stack) => Boolean(stack.secondary_node && stack.state === 'RunningPrimary' && props.api.previewFailover && props.api.triggerFailover)
const isPending = (progress?: OperationProgress) => progress?.state === 'pending' || progress?.state === 'running'
const operationPending = (id: string) => Object.values(operations).some(group => isPending(group.value[id]))
const moveCheckpoint: Record<string, string> = {
  seeding: 'Replicating while the app runs',
  'reserving-destination': 'Reserving resources on the destination host',
  'stopping-source': 'Stopping the app on the source host',
  'final-sync': 'Sending the final changes',
  'transferring-ownership': 'Transferring ownership',
  'starting-destination': 'Starting the app on the destination host',
}
function moveMessage(move: OperationProgress) {
  if (move.state === 'succeeded') return `${move.name} moved to ${move.host}${move.address ? ` · New IP address ${move.address}` : ''}`
  if (move.state === 'failed') return `Move of ${move.name} to ${move.host} failed`
  return `Moving ${move.name} to ${move.host} · ${moveCheckpoint[move.checkpoint ?? ''] ?? 'Preparing the move'}`
}
function failoverMessage(failover: OperationProgress) {
  if (failover.state === 'succeeded') return `${failover.name} recovered on ${failover.host}`
  if (failover.state === 'failed') return `Recovery of ${failover.name} failed`
  return `Recovering ${failover.name} on ${failover.host}${failover.operationId ? ` · Operation ${failover.operationId}` : ''}`
}
const restartMotion = ref<Record<string, 'restart'>>({})
const restartTimers = new Map<string, ReturnType<typeof setTimeout>>()
function acceptedMutation(path: string) {
  const match = /^\/stacks\/([^/]+)\/restart$/.exec(path)
  if (!active || !match) return
  const id = decodeURIComponent(match[1]!)
  clearTimeout(restartTimers.get(id))
  restartMotion.value[id] = 'restart'
  restartTimers.set(id, setTimeout(() => { delete restartMotion.value[id]; restartTimers.delete(id) }, 3200))
}
const apps = computed(() => stacks.value.map(stack => {
  const app = appItem(stack, nodes.value)
  return {
    ...app,
    replicaHosts: [...new Set([app.standby, ...(protection.value[stack.id]?.targets ?? []).filter(target => target.enabled).map(target => nodes.value.find(node => node.id === target.node_id)?.name ?? target.node_id)].filter(Boolean))],
    metrics: workloadMetrics(stackMetrics.value[stack.id] ?? [], stats.value[app.hostId ?? '']),
    archiveAvailable: Boolean(archiveApi.value),
    storageUsedBytes: app.hostId && app.dataset ? appStorage.value.get(storageKey(app.hostId, app.dataset)) : undefined,
    hostSwitch: canFailover(stack) ? 'triggerFailover' as const : app.hostSwitch === 'restoreStack' ? app.hostSwitch : undefined,
    actionPending: pendingActions.value.has(stack.id) || operationPending(stack.id),
    moveAvailable: canMove(stack),
    runtimeMotion: restartMotion.value[stack.id],
    protectionAvailable: Boolean(backupApi.value) && !protection.value[stack.id]?.unavailable,
    ...protectionStatus(stack, nodes.value, protection.value[stack.id]?.targets ?? [], protection.value[stack.id]?.jobs ?? [], protection.value[stack.id]?.error),
  }
}))
const destinations = computed(() => [
  ...hosts.value.map(({ id, name }) => ({ id, name, kind: 'host' as const })),
  ...apps.value.map(({ id, name }) => ({ id, name, kind: 'app' as const })),
])
const events = computed(() => [
  ...notifications.value.map(notification => ({ ts: notification.created_at, event: labEvent(notification, nodes.value) })),
  ...activity.value.map(entry => ({ ts: entry.ts, event: auditEvent(entry, stacks.value, nodes.value) })),
].sort((a, b) => Date.parse(b.ts) - Date.parse(a.ts)).slice(0, 50).map(value => value.event))
const selectedNode = computed(() => nodes.value.find(node => node.id === selected.value))
const selectedStack = computed(() => stacks.value.find(stack => stack.id === selectedApp.value))
const detailOpen = computed(() => Boolean(selectedNode.value || selectedStack.value || utility.value))
const selectedApps = computed(() => apps.value.filter(app => stacks.value.some(stack => stack.id === app.id && (stack.primary_node === selected.value || stack.secondary_node === selected.value))))
const selectedItem = computed(() => apps.value.find(app => app.id === selectedApp.value))
const selectedMove = computed(() => moves.value[selectedApp.value])
const selectedFailover = computed(() => failovers.value[selectedApp.value])
const failoverReady = computed(() => Boolean(primaryFenced.value && failoverPreview.value && (failoverPreview.value.mode === 'takeover' || (failoverName.value.trim() && failoverName.value.trim() !== selectedStack.value?.name))))
const eligibleMovePools = computed(() => movePools.value.filter(pool => pool.membership_resolved && pool.node_ids.includes(moveDestination.value)))
let active = true
let origin: HTMLElement | undefined
function rememberOpener() {
  const control = document.activeElement
  if (control instanceof HTMLElement && !control.closest('.split-detail')) origin = control
}
let timer: ReturnType<typeof setInterval> | undefined
let protectionTimer: ReturnType<typeof setInterval> | undefined
let operationTimer: ReturnType<typeof setInterval> | undefined
let protectionGeneration = 0
let protectionLoading = false
async function refreshProtection() {
  if (!active || protectionLoading || !backupApi.value) return
  protectionLoading = true
  const generation = ++protectionGeneration
  const api = backupApi.value
  await Promise.all(stacks.value.map(async stack => {
    try {
      const [targets, jobs] = await Promise.all([api.listBackupTargets(stack.id), api.listReplication(stack.id)])
      if (active && generation === protectionGeneration) protection.value[stack.id] = { targets, jobs }
    } catch (cause) {
      if (!active || generation !== protectionGeneration) return
      if (cause instanceof ApiError && cause.status === 401) { active = false; emit('logout'); return }
      protection.value[stack.id] = { targets: [], jobs: [], error: cause instanceof Error ? cause.message : 'Protection status unavailable', unavailable: cause instanceof ApiError && [404, 501].includes(cause.status) }
    }
  }))
  protectionLoading = false
}
function refreshActiveJobs() {
  if (document.visibilityState !== 'visible') return
  if (stacks.value.some(stack => ['Adding', 'Provisioning', 'Starting', 'Stopping', 'Terminating', 'Purging', 'Moving', 'FailingOver', 'Restoring', 'Updating', 'RollingBack'].includes(stack.state))) { void refresh(); return }
  if (Object.values(protection.value).some(value => value.jobs.some(job => ['running', 'idle', 'pending'].includes(String(job.state))))) void refreshProtection()
}
async function read<T>(label: string | undefined, request: Promise<T>, save: (value: T) => void) {
  try { const value = await request; if (active) save(value) }
  catch (cause) {
    if (!active) return
    if (cause instanceof ApiError && cause.status === 401) { active = false; emit('logout'); return }
    if (label) errors.value.push(`${label}: ${cause instanceof Error ? cause.message : 'Unavailable'}`)
  }
}
async function refreshAppStorage() {
  if (!props.api.request) return
  const end = Math.floor(Date.now() / 1000)
  const query = new window.URLSearchParams({
    query: 'fl_zfs_dataset_used_bytes', start: String(end - 300), end: String(end), step: '30s',
  })
  const request = props.api.request(`/stats/query?${query}`) as Promise<components['schemas']['QueryResult']>
  await read(undefined, request, result => {
    const usage = new Map<string, number>()
    for (const series of result?.series ?? []) {
      const { node_id: nodeId, dataset } = series.labels
      const bytes = latest(series)
      if (nodeId && dataset && bytes !== undefined && bytes >= 0) usage.set(storageKey(nodeId, dataset), bytes)
    }
    appStorage.value = usage
  })
}
async function refreshLabDNS() {
  if (!props.api.getLabDNS) return
  await read('Lab DNS', props.api.getLabDNS().catch(cause => {
    if (cause instanceof ApiError && (cause.code === 'lab_dns_unavailable' || cause.status === 404)) return undefined
    throw cause
  }), value => { labDNS.value = value })
}
async function refresh() {
  if (loading.value || !active) return
  loading.value = true; errors.value = []
  stackMetrics.value = {}; stats.value = {}; storage.value = {}; appStorage.value = new Map(); logs.value = {}; raft.value = undefined
  await Promise.all([
    read('Hosts', props.api.listNodes(), value => { nodes.value = value }),
    read('Apps', props.api.listStacks(), value => { stacks.value = value }),
    read('Events', props.api.listNotifications(), value => { notifications.value = value }),
    read('Activity', props.api.listAuditLog(), value => { activity.value = value }),
    read('Cluster', props.api.getRaftHealth(), value => { raft.value = value }),
    refreshAppStorage(),
    ...(props.api.listAlerts ? [read('Setup alerts', props.api.listAlerts('active', 'setup'), value => { setupAlerts.value = value })] : []),
    refreshLabDNS(),
  ])
  if (!active) return
  if ((selected.value && !selectedNode.value) || (selectedApp.value && !selectedStack.value)) await close()
  await refreshProtection()
  await Promise.all(nodes.value.map(node => Promise.all([
    read(`${node.name} metrics`, props.api.getNodeStats(node.id), value => { stats.value[node.id] = value }),
    read(`${node.name} storage`, props.api.getStorageStats(node.id), value => { storage.value[node.id] = value }),
  ])))
  await Promise.all(stacks.value.filter(stack => !stack.replica).map(stack => read(`${stack.name} metrics`, props.api.getStackStats(stack.id, '1h'), value => { stackMetrics.value[stack.id] = value })))
  const id = selected.value
  if (active && selectedNode.value) await read('Host logs', props.api.getNodeLogs(id), value => { logs.value[id] = value })
  if (active) loading.value = false
}
async function loadPool(node: Node) {
  if (!props.api.request || !node.zfs_pool) return
  const path = `/storage/pools/${encodeURIComponent(node.id)}/${encodeURIComponent(node.zfs_pool)}`
  let pool: PoolSummary | undefined
  await read(undefined, props.api.request(path) as Promise<PoolSummary>, value => { pool = value })
  return pool
}
async function loadDatasets(node: Node) {
  if (!props.api.request || !node.zfs_pool) return
  const path = `/storage/datasets?node_id=${encodeURIComponent(node.id)}`
  let datasets: StorageDataset[] | undefined
  await read(undefined, props.api.request(path) as Promise<StorageDataset[]>, value => {
    datasets = value.filter(dataset => dataset.node_id === node.id && dataset.pool === node.zfs_pool)
  })
  return datasets
}
async function inspect(id: string) {
  rememberOpener()
  selectedApp.value = ''
  utility.value = ''
  selected.value = id
  await read('Host logs', props.api.getNodeLogs(id), value => { logs.value[id] = value })
}
function inspectApp(id: string) {
  rememberOpener()
  selected.value = ''; selectedApp.value = id; utility.value = ''
}
async function openMove(id: string) {
  const stack = stacks.value.find(stack => stack.id === id)
  if (!stack || !canMove(stack) || pendingActions.value.has(id) || operationPending(id)) return
  inspectApp(id)
  utility.value = 'move'
  delete moves.value[id]
  moveDestination.value = ''; movePool.value = ''; moveSubmitError.value = ''; movePools.value = []
  if (selectedItem.value?.ports?.length && props.api.listNetworkPools) {
    await read('Network pools', props.api.listNetworkPools(), value => { movePools.value = value })
  }
}
async function submitRemoval(stack: Stack, purge: boolean) {
  if (!active || stack.replica || pendingActions.value.has(stack.id) || operationPending(stack.id)) return
  removals.value[stack.id] = { name: stack.name, host: stack.primary_node, state: 'pending', purge }
  const progress = removals.value[stack.id]!
  void close()
  try {
    const result = await props.api.deleteStack(stack.id, purge, idempotencyKey())
    if (!active) return
    if (result && typeof result === 'object' && 'operation_id' in result && typeof result.operation_id === 'string' && result.operation_id) {
      progress.operationId = result.operation_id
      await pollOperation(stack.id, 'removal')
    } else {
      progress.state = 'succeeded'
      void refresh()
    }
  } catch (cause) {
    if (!active) return
    if (cause instanceof ApiError && cause.status === 401) { active = false; emit('logout'); return }
    progress.state = 'failed'
    progress.error = cause instanceof Error ? cause.message : 'Could not remove app'
  }
}
async function pollOperation(id: string, mode: keyof typeof operations) {
  const progress = operations[mode].value[id]
  if (!active || !progress?.operationId || !isPending(progress) || pollingOperations.has(id)) return
  pollingOperations.add(id)
  try {
    const status = await props.api.getOperation(progress.operationId)
    if (!active) return
    progress.state = status.state
    progress.checkpoint = status.checkpoint
    progress.error = status.error
    if (!isPending(progress)) void refresh()
    if (status.state === 'succeeded' && (mode === 'install' || (mode === 'move' && progress.published)) && props.api.request) {
      const result = await props.api.request(`/stacks/${encodeURIComponent(id)}/status`).catch(() => undefined)
      if (active && result && typeof result === 'object' && 'stack_ip' in result && typeof result.stack_ip === 'string') {
        progress.address = result.stack_ip
      }
    }
  } catch (cause) {
    if (!active) return
    if (cause instanceof ApiError && cause.status === 401) { active = false; emit('logout'); return }
    progress.error = cause instanceof Error ? cause.message : 'Operation status unavailable'
  } finally { pollingOperations.delete(id) }
}
async function submitMove() {
  const stack = selectedStack.value
  const host = moveHosts(stack).find(node => node.id === moveDestination.value)
  if (!active || !stack || !host || !canMove(stack) || !props.api.moveStack || operationPending(stack.id)) return
  const pool = eligibleMovePools.value.find(pool => pool.name === movePool.value)
  const request = { destination_node_id: host.id, ...(pool ? { network_pool: pool.name } : {}) }
  const signature = JSON.stringify(request)
  let retry = moveRequestKeys.get(stack.id)
  if (retry?.request !== signature) {
    retry = { request: signature, key: idempotencyKey() }
    moveRequestKeys.set(stack.id, retry)
  }
  moveSubmitError.value = ''
  moves.value[stack.id] = { name: stack.name, host: host.name, published: Boolean(selectedItem.value?.ports?.length), state: 'pending' }
  try {
    const result = await props.api.moveStack(stack.id, request, retry.key)
    if (!active) return
    if (!result?.operation_id) throw new Error('The server returned no move operation ID')
    moveRequestKeys.delete(stack.id)
    moves.value[stack.id]!.operationId = result.operation_id
    await pollOperation(stack.id, 'move')
  } catch (cause) {
    if (!active) return
    if (cause instanceof ApiError && cause.status === 401) { active = false; emit('logout'); return }
    if (cause instanceof ApiError && cause.status !== 0) moveRequestKeys.delete(stack.id)
    delete moves.value[stack.id]
    const message = cause instanceof Error ? cause.message : 'Move could not be requested'
    if (utility.value === 'move' && selectedApp.value === stack.id) moveSubmitError.value = message
    else errors.value.push(`${stack.name} · ${message}`)
  }
}
async function openFailover(id: string) {
  const stack = stacks.value.find(stack => stack.id === id)
  if (!stack || !canFailover(stack) || !stack.secondary_node || !props.api.previewFailover || pendingActions.value.has(id) || operationPending(id)) return
  if (utility.value !== 'failover' || selectedApp.value !== id) inspectApp(id)
  utility.value = 'failover'
  delete failovers.value[id]
  legacyStandby.value = ''
  failoverPreview.value = undefined; failoverError.value = ''; failoverName.value = ''; failoverPool.value = ''; failoverPools.value = []; primaryFenced.value = false
  const generation = ++previewGeneration
  const current = () => active && generation === previewGeneration && selectedApp.value === id && utility.value === 'failover'
  try {
    const placements = readPlacement(stack.compose_file) ?? []
    const destinations = placements.filter(item => item.role === 'secondary')
      .map(item => nodes.value.find(node => node.name === item.name)?.id)
      .filter((node): node is string => node !== undefined)
    let preview: FailoverPreview | undefined
    let pools: NetworkPool[] | undefined
    let firstError: unknown
    for (const destination of new Set([...destinations, stack.secondary_node])) {
      try {
        const candidate = await props.api.previewFailover(id, destination)
        if (!current()) return
        if (candidate.requires_network) {
          if (candidate.eligible_network_pool_ids?.length === 0) throw new Error('The standby has no eligible network pool')
          if (props.api.listNetworkPools) {
            pools ??= await props.api.listNetworkPools()
            if (!current()) return
            failoverPools.value = pools.filter(pool => candidate.eligible_network_pool_ids?.includes(pool.id)
              ?? (pool.membership_resolved && pool.node_ids.length === 1 && pool.node_ids.includes(candidate.destination_node_id)))
          }
        }
        preview = candidate
        break
      } catch (cause) {
        if (cause instanceof ApiError && cause.status === 401) throw cause
        firstError ??= cause
      }
      if (!current()) return
    }
    if (!preview) throw firstError
    if (!current()) return
    failoverPreview.value = preview
  } catch (cause) {
    if (!current()) return
    if (cause instanceof ApiError && cause.status === 401) { active = false; emit('logout'); return }
    // Only the standalone controller supports a direct standby switch without a replica preview.
    if (!stack.replica && props.api.request && cause instanceof ApiError && cause.status === 409 && cause.code === 'standalone_failover') {
      legacyStandby.value = stack.secondary_node
      return
    }
    failoverError.value = cause instanceof Error ? cause.message : 'Recovery point unavailable'
  }
}
async function submitFailover() {
  const stack = selectedStack.value
  const preview = failoverPreview.value
  if (!active || !stack || operationPending(stack.id) || !props.api.triggerFailover || !primaryFenced.value) return
  let request: FailoverRequest | undefined
  if (preview) {
    if (!failoverReady.value) return
    request = { destination_node_id: preview.destination_node_id, primary_fenced: true, recovery_point: preview.recovery_point }
    if (preview.mode === 'clone') request.name = failoverName.value.trim()
    if (failoverPool.value) request.network_pool = failoverPool.value
  } else if (!legacyStandby.value || legacyStandby.value !== stack.secondary_node || stack.replica || !props.api.request) return
  const destination = request?.destination_node_id ?? legacyStandby.value
  const signature = JSON.stringify(request ?? { destination })
  let retry = failoverRequestKeys.get(stack.id)
  if (retry?.request !== signature) {
    retry = { request: signature, key: idempotencyKey() }
    failoverRequestKeys.set(stack.id, retry)
  }
  const host = nodes.value.find(node => node.id === destination)?.name ?? destination
  failoverError.value = ''
  failovers.value[stack.id] = { name: request?.name ?? stack.name, host, state: 'pending' }
  try {
    const result = request
      ? await props.api.triggerFailover(stack.id, request, retry.key)
      : await props.api.request!(`/stacks/${encodeURIComponent(stack.id)}/failover`, {
          method: 'POST', headers: { 'idempotency-key': retry.key }, body: JSON.stringify({ action: 'trigger' }),
        }) as { operation_id: string }
    if (!active) return
    if (!result?.operation_id) throw new Error('The server returned no failover operation ID')
    failoverRequestKeys.delete(stack.id)
    failovers.value[stack.id]!.operationId = result.operation_id
    await pollOperation(stack.id, 'failover')
  } catch (cause) {
    if (!active) return
    if (cause instanceof ApiError && cause.status === 401) { active = false; emit('logout'); return }
    if (cause instanceof ApiError && cause.status !== 0) failoverRequestKeys.delete(stack.id)
    delete failovers.value[stack.id]
    const message = cause instanceof Error ? cause.message : 'Recovery could not be requested'
    if (utility.value === 'failover' && selectedApp.value === stack.id) failoverError.value = message
    else errors.value.push(`${stack.name} · ${message}`)
  }
}
async function runAction(args: string[], id: string) {
  if (pendingActions.value.has(id) || operationPending(id)) return
  pendingActions.value.add(id)
  try {
    const engine = new CommandEngine(props.api, {
      interactive: false,
      confirm: async () => true,
      editCompose: async () => undefined,
      present: async () => {},
    })
    const { result } = await engine.dispatch(args)
    if (!active) return
    if (result.kind === 'error') {
      if (result.status === 401) { active = false; emit('logout'); return }
      errors.value.push(`${stacks.value.find(stack => stack.id === id)?.name ?? id}: ${result.message}`)
      return
    }
    if (args[2] === 'restartStack') acceptedMutation(`/stacks/${encodeURIComponent(id)}/restart`)
    await refresh()
  } finally { pendingActions.value.delete(id) }
}
async function bulkAction(action: string, ids: string[]) {
  if (!['start', 'stop', 'restartStack'].includes(action)) return
  const failures: string[] = []
  for (const id of ids) {
    const stack = stacks.value.find(stack => stack.id === id)
    if (!stack || !(action === 'start' ? ['Idle', 'Stopped', 'Failed', 'Exited', 'Terminated'] : ['RunningPrimary', 'RunningBackup', 'Failing']).includes(stack.state)) continue
    await runAction(action === 'restartStack' ? ['api', 'stacks', action, '--path-id', id] : [action, id], id)
    failures.push(...errors.value.filter(error => error.startsWith(`${stack.name}:`)))
  }
  errors.value = [...new Set([...errors.value, ...failures])]
}
async function dropMove(id: string, destination: string) {
  await openMove(id)
  if (utility.value === 'move' && selectedApp.value === id && moveHosts(stacks.value.find(stack => stack.id === id)!).some(node => node.id === destination)) moveDestination.value = destination
}
function workloadCommand(args: string[], run = true) {
  if (run && ['start', 'stop'].includes(args[0]!) && args[1]) { void runAction(args, args[1]); return }
  commandConsole.value?.launch(args, run)
}
function action(name: string, id?: string) {
  if (name === 'overview') { void close(); return }
  if (name === 'logout') { emit('logout'); return }
  if (name === 'command') { commandConsole.value?.show(); return }
  if (id && name === 'app-snapshot-create') { void runAction(['snapshot', 'create', id], id); return }
  if (id && ['app-snapshots', 'app-logs', 'app-delete', 'app-purge'].includes(name)) { inspectApp(id); utility.value = name.slice(4); return }
  if (id && name === 'app-move') { void openMove(id); return }
  if (id && name === 'app-export') { inspectApp(id); utility.value = 'export'; return }
  if (id && name === 'app-triggerFailover') { void openFailover(id); return }
  if (id && name === 'app-host') { const host = apps.value.find(app => app.id === id)?.hostId; if (host) void inspect(host); return }
  if (id && ['app-sync', 'app-backup-run'].includes(name)) {
    const args = ['api', 'store', 'triggerReplication', '--path-stack-id', id]
    const standby = stacks.value.find(stack => stack.id === id)?.secondary_node
    if (name === 'app-sync' && standby) args.push('--query-dest-node-id', standby)
    void runAction(args, id); return
  }
  if (id && ['app-backups', 'app-replication'].includes(name)) { inspectApp(id); utility.value = name.slice(4); return }
  if (id && ['app-start', 'app-stop'].includes(name)) { void runAction([name.slice(4), id], id); return }
  if (id && name === 'app-restartStack') { void runAction(['api', 'stacks', 'restartStack', '--path-id', id], id); return }
  if (id && name === 'app-restoreStack') { inspectApp(id); utility.value = 'restore'; return }
  if (name.startsWith('host-') && id) { void inspect(id); return }
  if (name.startsWith('app-') && id) { inspectApp(id); return }
  if (name === 'add-app') {
    utility.value = ''
    creating.value = true
    return
  }
  rememberOpener()
  selected.value = ''; selectedApp.value = ''; utility.value = name
}
async function close() { selected.value = ''; selectedApp.value = ''; utility.value = ''; await nextTick(); origin?.focus({ preventScroll: true }) }
function restoreFocus() { if (!creating.value) origin?.focus({ preventScroll: true }) }
async function closeCreate() { creating.value = false; await nextTick(); restoreFocus() }
// Keep one history entry for the mobile pane, even when changing tabs or tools.
let mobileEntry = false
watch(detailOpen, open => {
  if (open && window.matchMedia?.('(max-width: 900px)').matches) {
    window.history.pushState({ ...window.history.state, labDetail: true }, '')
    mobileEntry = true
  } else if (!open && mobileEntry) {
    mobileEntry = false
    if (window.history.state?.labDetail) window.history.back()
  }
})
function backToOverview() {
  if (!mobileEntry) return
  mobileEntry = false
  void close()
}
onMounted(() => window.addEventListener('popstate', backToOverview))
onBeforeUnmount(() => window.removeEventListener('popstate', backToOverview))
function visibleRefresh() { if (document.visibilityState === 'visible') void refresh() }
onMounted(() => { void refresh(); timer = setInterval(visibleRefresh, 30_000); protectionTimer = setInterval(refreshActiveJobs, 5_000); operationTimer = setInterval(() => {
  for (const id of Object.keys(installs.value)) void pollOperation(id, 'install')
  for (const id of Object.keys(moves.value)) void pollOperation(id, 'move')
  for (const id of Object.keys(failovers.value)) void pollOperation(id, 'failover')
  for (const id of Object.keys(removals.value)) void pollOperation(id, 'removal')
}, 2_000); document.addEventListener('visibilitychange', visibleRefresh) })
onBeforeUnmount(() => { active = false; protectionGeneration++; clearInterval(timer); clearInterval(protectionTimer); clearInterval(operationTimer); restartTimers.forEach(clearTimeout); restartTimers.clear(); document.removeEventListener('visibilitychange', visibleRefresh) })
</script>
<template>
  <main class="live-dashboard">
    <LabDashboard :selected-app="selectedApp" :selected-host="selected" :hosts="hosts" :apps="apps" :load-containers="id => api.listContainers(id)" :events="events" :events-open="utility === 'events'" lab-name="My lab" live :loading="loading" :detail-open="detailOpen" @bulk="bulkAction" @move="dropMove" @action="action" @closed="restoreFocus">
      <template #command><CommandConsole ref="commandConsole" :api="api" :destinations="destinations" inline @navigate="item => action(item.kind === 'host' ? 'host-inspect' : 'app-open', item.id)" @completed="refresh" @mutation="acceptedMutation" /></template>
      <template #messages>
        <div v-for="(install, id) in installs" :key="'install-' + id" :role="install.state === 'failed' ? 'alert' : 'status'">
          {{ installMessage(install) }}<span v-if="install.error"> · {{ install.error }}</span><span v-if="install.warnings"> · {{ install.warnings }}</span>
          <UiButton v-if="!isPending(install)" variant="plain" @click="delete installs[id]">Dismiss</UiButton>
        </div>
        <div v-if="errors.length" role="alert"><p v-for="error in errors" :key="error">{{ error }}</p></div>
        <section v-if="setupAlerts.length" aria-labelledby="setup-heading" class="setup-alerts">
          <h2 id="setup-heading">Lab setup</h2>
          <ul>
            <li v-for="alert in setupAlerts" :key="alert.id">
              <span>{{ alert.message }}</span>
              <UiButton v-if="alert.rule_id === 'setup.dns' && labDNS && api.configureLabDNS" variant="plain" @click="action('lab-dns')">DNS settings</UiButton>
              <UiButton v-if="alert.rule_id === 'setup.second_host' || alert.rule_id === 'setup.third_host'" variant="plain" @click="action('add-host')">Invite a host</UiButton>
            </li>
          </ul>
        </section>
        <div v-for="(removal, id) in removals" :key="'removal-' + id" :role="removal.state === 'failed' ? 'alert' : 'status'">
          {{ removal.purge ? 'Purge' : 'Termination' }} of {{ removal.name }} {{ removal.state === 'succeeded' ? (removal.operationId ? 'completed' : 'requested') : removal.state }}
          <span v-if="isPending(removal) && removal.checkpoint"> · {{ removal.checkpoint }}</span>
          <span v-if="removal.operationId"> · Operation {{ removal.operationId }}</span>
          <span v-if="removal.error"> · {{ removal.error }}</span>
          <UiButton v-if="!isPending(removal)" variant="plain" size="small" @click="delete removals[id]">Dismiss</UiButton>
        </div>
        <template v-for="(move, id) in moves" :key="'move-' + id">
          <div v-if="utility !== 'move' || selectedApp !== id" role="status">{{ moveMessage(move) }}<span v-if="move.error"> · {{ move.error }}</span></div>
        </template>
        <template v-for="(failover, id) in failovers" :key="'failover-' + id">
          <div v-if="utility !== 'failover' || selectedApp !== id" :role="failover.state === 'failed' ? 'alert' : 'status'">{{ failoverMessage(failover) }}<span v-if="failover.error"> · {{ failover.error }}</span></div>
        </template>
      </template>
      <template #empty-events>
        <p v-if="!events.length && !loading">{{ errors.some(error => /^(Events|Activity):/.test(error)) ? 'Events unavailable' : 'No recent events' }}</p>
      </template>
      <template #hosts-empty>
        <p v-if="!hosts.length && !loading">{{ errors.some(error => error.startsWith('Hosts:')) ? 'Hosts unavailable' : 'No registered hosts' }}</p>
      </template>
      <template #detail>
        <DetailPanel v-if="utility === 'add-host' || utility === 'members'" :title="utility === 'add-host' ? 'Add host' : 'Lab members'" @close="close">
          <LabMembership v-if="membershipApi" :key="utility" :api="membershipApi" :nodes="nodes" :adding="utility === 'add-host'" @changed="refresh" @unauthorized="emit('logout')" />
          <p v-else>Lab membership is unavailable from this client.</p>
        </DetailPanel>
        <DetailPanel v-if="utility === 'network'" title="Network settings" @close="close">
          <NetworkSettings v-if="networkApi" :api="networkApi" :nodes="nodes" :stacks="stacks" @changed="refresh" @unauthorized="emit('logout')" />
          <p v-else>Network settings are unavailable from this client.</p>
        </DetailPanel>
        <DetailPanel v-if="utility === 'system'" title="System settings" @close="close">
          <SystemSettings v-if="http" :api="http" :nodes="nodes" :stacks="stacks" :restore-api="restoreApi" @restored="refresh" @unauthorized="emit('logout')" />
          <p v-else>System settings are unavailable from this client.</p>
        </DetailPanel>
        <DetailPanel v-if="utility === 'settings' || utility === 'activity'" title="Activity & logs" @close="close">
          <ActivityCenter v-if="http" :key="utility" :initial-tab="utility === 'settings' ? 'rules' : 'alerts'" :api="http" :nodes="nodes" :stacks="stacks" @changed="refresh" @unauthorized="emit('logout')" />
          <p v-else>Activity is unavailable from this client.</p>
        </DetailPanel>
        <DetailPanel v-if="utility === 'choose-app'" title="Add app" @close="close">
          <div class="add-app-options">
            <UiButton variant="surface" aria-label="Install app" aria-describedby="install-app-description" :disabled="!api.request" @click="action('install-app')">
              <IconDownload :size="24" aria-hidden="true" />
              <strong>Install app</strong>
              <span id="install-app-description">Browse the app catalogue</span>
            </UiButton>
            <UiButton variant="surface" aria-label="Restore app" aria-describedby="restore-app-description" :disabled="!hosts.length || loading" @click="action('import-app')">
              <IconFileImport :size="24" aria-hidden="true" />
              <strong>Restore app</strong>
              <span id="restore-app-description">Upload a saved app archive</span>
            </UiButton>
            <UiButton variant="surface" aria-label="Create app" aria-describedby="create-app-description" :disabled="!hosts.length || loading" @click="action('add-app')">
              <IconFilePlus :size="24" aria-hidden="true" />
              <strong>Create app</strong>
              <span id="create-app-description">Start with a Compose file</span>
            </UiButton>
          </div>
        </DetailPanel>
        <DetailPanel v-if="utility === 'install-app' && !api.request" title="App library" @close="close">App library unavailable</DetailPanel>
        <AppCatalog v-if="utility === 'install-app' && api.request" :request="api.request" :nodes="nodes" @close="close" @accepted="installed" @unauthorized="emit('logout')" />
        <LabDNSSettings v-if="utility === 'lab-dns' && labDNS && api.configureLabDNS" :status="labDNS" :save="api.configureLabDNS" @close="close" @saved="labDNS = $event" @unauthorized="emit('logout')" />
        <DetailPanel v-if="utility === 'node-key'" title="Node key" @close="close"><dl class="node-key"><template v-for="host in hosts" :key="host.id"><dt><UiNodePlate :name="host.name" /></dt><dd>{{ host.name }}<span>{{ host.address || 'Address unavailable' }}</span></dd></template></dl><p v-if="!hosts.length">No registered hosts</p></DetailPanel>
        <DetailPanel v-if="utility === 'events'" title="Recent lab events" @close="close"><UiButton variant="surface" @click="action('activity')">Activity &amp; logs</UiButton><LabEventLog v-if="events.length" :events="events" readonly /><p v-else>{{ errors.some(error => /^(Events|Activity):/.test(error)) ? 'Events unavailable' : 'No recent events' }}</p></DetailPanel>
        <DetailPanel v-if="utility === 'notifications'" title="Notification destinations" @close="close"><NotificationDestinations v-if="notificationApi" :api="notificationApi" /><p v-else>Notification settings are unavailable from this client.</p></DetailPanel>
        <DetailPanel v-if="utility === 'import-app'" title="Import app archive" @close="close"><StackArchive v-if="archiveApi" :api="archiveApi" @imported="refresh" /><p v-else>Archive import is unavailable from this client.</p></DetailPanel>
        <DetailPanel v-if="utility === 'export' && selectedStack" title="Export app archive" @close="close"><StackArchive v-if="archiveApi" :key="selectedStack.id" :api="archiveApi" :stack="selectedStack" /><p v-else>Archive export is unavailable from this client.</p></DetailPanel>
        <DetailPanel v-if="selectedStack && utility === 'restore'" title="Restore primary" @close="close">
          <p>{{ selectedStack.name }} is running on its backup host. Current controllers require a coordinated takeover and reject direct restoration. Check the recovery points before planning a handoff.</p>
          <UiButton v-if="backupApi" variant="surface" @click="utility = 'backups'">Review recovery points</UiButton>
          <details>
            <summary>Older controllers</summary>
            <p>Only request a direct return to the primary if your controller supports it and the primary is ready. This can interrupt the app.</p>
            <UiButton :disabled="selectedStack.state !== 'RunningBackup' || selectedItem?.actionPending" @click="runAction(['api', 'stacks', 'restoreStack', '--path-id', selectedStack.id], selectedStack.id)">Request direct restore</UiButton>
          </details>
        </DetailPanel>
        <WorkloadDetail v-if="selectedStack && !['restore', 'backups', 'replication', 'move', 'failover', 'export'].includes(utility)" :key="selectedStack.id" :app="selectedItem" :initial-tab="utility || 'containers'" :stack="selectedStack" :api="api" :nodes="nodes" @unauthorized="emit('logout')" @close="close" @action="name => action(`app-${name}`, selectedStack?.id)" @command="workloadCommand" @updated="refresh" @remove="submitRemoval" />
        <DetailPanel v-if="utility === 'move'" :title="`Move ${selectedMove?.name ?? selectedStack?.name ?? 'app'}`" @close="close">
          <template v-if="selectedMove">
            <p role="status">{{ moveMessage(selectedMove) }}</p>
            <p v-if="selectedMove.error" :role="selectedMove.state === 'failed' ? 'alert' : 'status'">{{ selectedMove.error }}</p>
          </template>
          <form v-else class="move-form" @submit.prevent="submitMove">
            <label for="move-destination">Destination host</label>
            <UiSelect id="move-destination" v-model="moveDestination" :options="moveHosts(selectedStack).map(node => ({ value: node.id, label: node.name }))" required @change="movePool = ''" />
            <template v-if="eligibleMovePools.length">
              <label for="move-network-pool">Destination network pool (optional)</label>
              <UiSelect id="move-network-pool" v-model="movePool" :options="eligibleMovePools.map(pool => ({ value: pool.name, label: pool.name }))" />
            </template>
            <p>The app will briefly go offline during the move. Published services will get a new address.</p>
            <p v-if="moveSubmitError" role="alert">{{ moveSubmitError }}</p>
            <UiButton variant="primary" type="submit" :disabled="!moveDestination">Move app</UiButton>
          </form>
        </DetailPanel>
        <DetailPanel v-if="utility === 'failover'" :title="`Fail over ${selectedStack?.name ?? 'app'}`" @close="close">
          <template v-if="selectedFailover">
            <p role="status">{{ failoverMessage(selectedFailover) }}</p>
            <p v-if="selectedFailover.error" :role="selectedFailover.state === 'failed' ? 'alert' : 'status'">{{ selectedFailover.error }}</p>
          </template>
          <form v-else-if="legacyStandby" class="move-form" @submit.prevent="submitFailover">
            <p>Switch to {{ nodes.find(node => node.id === legacyStandby)?.name ?? legacyStandby }}. This standalone controller cannot verify a recovery point. Recent writes could be lost.</p>
            <label for="legacy-fenced">I confirm the primary is fenced</label>
            <UiSwitch id="legacy-fenced" v-model="primaryFenced" label="I confirm the primary is fenced" />
            <UiButton variant="primary" type="submit" :disabled="!primaryFenced || selectedStack?.replica || selectedStack?.secondary_node !== legacyStandby">Switch to standby</UiButton>
          </form>
          <form v-else-if="failoverPreview" class="move-form" @submit.prevent="submitFailover">
            <p>Recover on {{ nodes.find(node => node.id === failoverPreview?.destination_node_id)?.name ?? failoverPreview.destination_node_id }} from snapshot {{ failoverPreview.snapshot }} taken at {{ new Date(failoverPreview.snapshot_at).toLocaleString() }}.</p>
            <p>At preview time, {{ failoverPreview.potential_data_loss_seconds }} seconds of writes since the snapshot could be lost.</p>
            <template v-if="failoverPreview.mode === 'clone'">
              <label for="failover-name">New app name</label>
              <UiInput id="failover-name" v-model="failoverName" variant="field" required />
            </template>
            <p v-if="failoverPreview.requires_network">The recovered app will get a new IP address and MAC address.</p>
            <template v-if="failoverPools.length">
              <label for="failover-network-pool">Destination network pool (optional)</label>
              <UiSelect id="failover-network-pool" v-model="failoverPool" :options="failoverPools.map(pool => ({ value: pool.name, label: pool.name }))" />
            </template>
            <p>Power off the primary or otherwise prevent it from running the app before continuing.</p>
            <label for="primary-fenced">I confirm the primary is fenced</label>
            <UiSwitch id="primary-fenced" v-model="primaryFenced" label="I confirm the primary is fenced" />
            <UiButton variant="primary" type="submit" :disabled="!failoverReady">{{ failoverPreview.mode === 'clone' ? 'Start clone' : 'Take over app' }}</UiButton>
          </form>
          <p v-else-if="!failoverError" role="status">Verifying the replica…</p>
          <p v-if="failoverError" role="alert">{{ failoverError }}</p>
          <UiButton v-if="failoverError && selectedStack" type="button" @click="openFailover(selectedStack.id)">Refresh recovery point</UiButton>
        </DetailPanel>
        <DetailPanel v-if="selectedStack && utility === 'backups' && backupApi" title="Backups and recovery" @close="close"><BackupTargets :key="selectedStack.id" :api="backupApi" :nodes="nodes" :stacks="[selectedStack]" @restored="refresh" @unauthorized="emit('logout')" /></DetailPanel>
        <DetailPanel v-if="selectedStack && utility === 'replication'" title="Replication" @close="close">
          <AppPlateActions v-if="selectedItem" :app="selectedItem" kind="replication" @action="name => action(`app-${name}`, selectedStack?.id)" />
          <p v-if="protection[selectedStack.id]?.error" role="alert">{{ protection[selectedStack.id]?.error }}</p>
          <p v-if="!protection[selectedStack.id]?.jobs.length">No replication jobs</p>
          <ul class="replication-history"><li v-for="job in protection[selectedStack.id]?.jobs" :key="String(job.id)"><UiPlateCard kind="replication" :label="String(job.state)" :busy="['running', 'idle', 'pending'].includes(String(job.state))" :detail="String(job.error || job.started_at || job.created_at || '')" disabled /><span>{{ job.dataset }} → {{ nodes.find(node => node.id === job.dest_node_id)?.name ?? job.dest_node_id }}</span><p v-if="job.error" role="alert">{{ job.error }}</p></li></ul>
        </DetailPanel>
        <LiveHostDetail v-if="selectedNode" :key="selectedNode.id" :node="selectedNode" :host="hosts.find(host => host.id === selected)" :api="http" :network-api="networkApi" :update-api="updateApi" :apps="selectedApps" :load-pool="loadPool" :load-datasets="loadDatasets" :stats="stats[selected]" :logs="logs[selected]" :loading="loading" @command="(id, name) => action(`app-${name}`, id)" @changed="refresh" @open-app="inspectApp" @unauthorized="emit('logout')" @close="close" />
      </template>
      <template #footer-actions>
        <div class="dashboard-controls">
          <span v-if="raft?.dev_mode" role="status">Development mode</span>
          <UiButton v-if="labDNS && api.configureLabDNS && !hasDNSAlert" variant="plain" @click="action('lab-dns')">Lab DNS settings</UiButton>
        </div>
      </template>
    </LabDashboard>
    <CreateApp v-if="creating" :nodes="nodes" :api="api" @close="closeCreate" @created="refresh" @started="refresh" />
  </main>
</template>
<style scoped>
.dashboard-controls { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; }
.live-dashboard { background: var(--void); width: 100%; margin: 0; padding: 0; min-height: 100dvh; }

.node-key { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 16px; }
.node-key dd { margin: 0; overflow-wrap: anywhere; }
.node-key dd span { display: block; margin-top: 4px; color: var(--text-placeholder); font-size: var(--text-meta); }
.replication-history { list-style: none; padding: 0; }
.replication-history li { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 8px 0; border-bottom: 1px solid var(--line); }
.add-app-options { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 10rem), 1fr)); gap: var(--space-3); }
.add-app-options .button { display: grid; align-content: start; justify-content: stretch; justify-items: start; gap: var(--space-2); padding: var(--space-4); text-align: left; white-space: normal; }
.add-app-options svg { color: var(--omarchy-accent); }
.add-app-options strong { color: var(--text-primary); }
.move-form { display: grid; gap: 8px; justify-items: start; }
[role="alert"] { color: var(--status-error); }
.setup-alerts h2 { font-size: var(--text-control); margin-bottom: var(--space-2); }
.setup-alerts ul { margin: 0; padding-left: var(--space-5); }
.setup-alerts li { margin-bottom: var(--space-1); }
.setup-alerts .button { margin-left: var(--space-2); }
</style>
