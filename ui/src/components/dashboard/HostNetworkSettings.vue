<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, idempotencyKey, type HostNetworkApi, type HostNetworkChange, type HostNetworkConfig, type HostNetworkStatus, type NetworkPool, type Node } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'

const props = defineProps<{ api: HostNetworkApi; node: Node }>()
const emit = defineEmits<{ changed: []; unauthorized: [] }>()
const status = ref<HostNetworkStatus>()
const config = ref<HostNetworkConfig>()
const pools = ref<NetworkPool[]>([])
const poolError = ref('')
const change = ref<HostNetworkChange>()
const trial = ref<HTMLElement>()
const pending = computed(() => change.value?.state === 'applying' || change.value?.state === 'awaiting_confirmation')
const ready = computed(() => change.value?.state === 'awaiting_confirmation')
const busy = ref(false)
const error = ref('')
const message = ref('')
const reviewing = ref(false)
let retry: { signature: string; key: string } | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let active = true
const adapters = computed(() => status.value?.live.adapters ?? [])
const eligible = computed(() => adapters.value.filter(item => item.eligible))
const poolOptions = computed(() => {
  const options = pools.value.filter(pool => pool.membership_resolved && pool.node_ids.includes(props.node.id))
    .map(pool => ({ value: pool.id, label: pool.name + ' · ' + pool.cidr }))
  const current = config.value?.default_pool_id
  if (current && !options.some(option => option.value === current)) options.push({ value: current, label: current + ' (unavailable)' })
  return options
})
function adapterOptions(current: string[]) {
  const used = [...config.value!.excluded_macs, ...config.value!.bonds.flatMap(item => item.members)]
  const options = eligible.value.filter(item => !used.includes(item.permanent_mac) || current.includes(item.permanent_mac))
    .map(item => ({ value: item.permanent_mac, label: item.name + ' · ' + item.permanent_mac }))
  for (const value of current) {
    if (!options.some(option => option.value === value)) options.push({ value, label: value + ' (unavailable)' })
  }
  return options
}
const invalidBond = computed(() => config.value?.bonds.some(bond => bond.members.length < 2))
const noUplink = computed(() => !eligible.value.some(adapter => !config.value?.excluded_macs.includes(adapter.permanent_mac)))

function summary(value: HostNetworkConfig) {
  const { ipv4, dns_servers, default_pool_id, excluded_macs, bonds } = value
  return {
    IPv4: ipv4.mode === 'dhcp' ? 'DHCP' : [ipv4.address, ipv4.netmask, ipv4.gateway].join(' · '),
    DNS: dns_servers.join(', ') || 'No override',
    Pool: pools.value.find(pool => pool.id === default_pool_id)?.name || default_pool_id || 'None',
    Exclusions: excluded_macs.join(', ') || 'None',
    Bonds: bonds.map(bond => bond.name + ' (' + bond.members.join(', ') + ')').join(', ') || 'None',
  }
}
const differences = computed(() => {
  const before = change.value?.previous ?? status.value?.config
  const after = change.value?.candidate ?? config.value
  if (!before || !after) return []
  const previous = summary(before)
  const candidate = summary(after)
  return (Object.keys(previous) as (keyof typeof previous)[])
    .filter(key => previous[key] !== candidate[key])
    .map(key => ({ key, previous: previous[key], candidate: candidate[key] }))
})

function report(cause: unknown) {
  if (cause instanceof ApiError && cause.status === 401) emit('unauthorized')
  else error.value = cause instanceof Error ? cause.message : 'Cannot reach the host'
}
async function run(action: () => Promise<void>) {
  if (busy.value || !active) return
  clearTimeout(timer)
  busy.value = true
  error.value = ''
  try {
    await action()
  } catch (cause) {
    if (active) report(cause)
  } finally {
    busy.value = false
    if (active && pending.value) timer = setTimeout(() => transact('check'), 2000)
  }
}
async function loadPools() {
  poolError.value = ''
  try {
    pools.value = await props.api.listNetworkPools()
  } catch (cause) {
    if (!active) return
    if (cause instanceof ApiError && cause.status === 401) emit('unauthorized')
    else poolError.value = 'Default pool options unavailable. Refresh to try again.'
  }
}
async function load() {
  const result = await props.api.getHostNetwork(props.node.id)
  if (!active) return
  status.value = result
  change.value = result.change
  reviewing.value = false
  const current = result.change?.candidate ?? result.config
  config.value = {
    ...current,
    ipv4: { ...current.ipv4 },
    excluded_macs: [...current.excluded_macs],
    bonds: current.bonds.map(bond => ({ ...bond, members: [...bond.members] })),
    dns_servers: [...current.dns_servers],
  }
  // Confirmation and rollback stay available even if the pool store is offline.
  void loadPools()
}
async function receive(result: HostNetworkChange) {
  if (!active) return
  reviewing.value = false
  change.value = result
  if (pending.value) return
  change.value = undefined
  message.value = result.state === 'confirmed' ? 'Network settings confirmed' : result.state === 'rolled_back' ? 'Network changes rolled back' : 'Network change failed'
  if (result.error) message.value += ' · ' + result.error
  emit('changed')
  status.value = undefined
  await load()
}
function transact(action: 'check' | 'confirm' | 'rollback') {
  const id = change.value?.id
  if (!id) return
  return run(async () => {
    const api = props.api
    const result = action === 'check' ? await api.getHostNetworkChange(props.node.id, id)
      : action === 'confirm' ? await api.confirmHostNetworkChange(props.node.id, id)
        : await api.rollbackHostNetworkChange(props.node.id, id)
    await receive(result)
  })
}
function apply() {
  if (!reviewing.value || !config.value || !status.value || change.value) return
  const revision = status.value.revision
  const draft = config.value
  const request: HostNetworkConfig = {
    ...draft,
    ipv4: draft.ipv4.mode === 'dhcp' ? { mode: 'dhcp' } : { ...draft.ipv4 },
    dns_servers: draft.dns_servers.map(value => value.trim()),
    default_pool_id: draft.default_pool_id || undefined,
  }
  const signature = JSON.stringify([revision, request])
  if (retry?.signature !== signature) retry = { signature, key: idempotencyKey() }
  const key = retry.key
  return run(async () => {
    message.value = ''
    const result = await props.api.applyHostNetwork(props.node.id, revision, request, key)
    retry = undefined
    await receive(result)
    await nextTick()
    trial.value?.focus()
  })
}
onMounted(() => run(load))
onBeforeUnmount(() => { active = false; clearTimeout(timer) })
</script>

<template>
  <section class="host-network" aria-label="Host network settings">
    <div class="actions">
      <UiButton :disabled="busy" @click="run(load)">Refresh network</UiButton>
      <span v-if="busy" role="status">Contacting host…</span>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="message" role="status">{{ message }}</p>
    <section v-if="change" ref="trial" tabindex="-1" aria-label="Network change">
      <h3>Network change · {{ change.id }}</h3>
      <p v-if="ready" role="status">Check connectivity. Confirm by {{ new Date(change.deadline).toLocaleTimeString() }} or the host will roll back automatically.</p>
      <p v-else-if="pending" role="status">Applying network settings…</p>
      <p v-if="change.error" role="alert">{{ change.error }}</p>
      <div class="actions">
        <UiButton v-if="ready" variant="primary" :disabled="busy" @click="transact('confirm')">Confirm network</UiButton>
        <UiButton variant="outline" :disabled="busy" @click="transact('rollback')">Roll back</UiButton>
        <UiButton :disabled="busy" @click="transact('check')">Check change</UiButton>
      </div>
    </section>
    <template v-if="status && config">
      <h3>{{ change ? 'Last network reading' : 'Live network' }}</h3>
      <dl>
        <dt>Primary</dt><dd>{{ status.live.primary_addresses?.join(', ') || '—' }}</dd>
        <dt>Addresses</dt><dd>{{ status.live.addresses?.join(', ') || '—' }}</dd>
        <dt>Gateways</dt><dd>{{ status.live.gateways?.join(', ') || '—' }}</dd>
        <dt>DNS</dt><dd>{{ status.live.dns_servers?.join(', ') || '—' }}</dd>
        <dt>Bridge MAC</dt><dd>{{ status.live.bridge_mac || '—' }}</dd>
        <template v-for="item in adapters" :key="item.name">
          <dt>{{ item.name }}</dt>
          <dd>
            {{ item.up ? 'Up' : 'Down' }} · {{ item.mac }} {{ item.master }} {{ item.eligible ? '' : '· Ineligible' }}
            <span v-if="item.permanent_mac && item.permanent_mac !== item.mac"> · Permanent {{ item.permanent_mac }}</span>
          </dd>
        </template>
      </dl>
      <form @submit.prevent="reviewing = true">
        <fieldset :disabled="busy || reviewing || Boolean(change)">
          <legend>{{ change ? 'Proposed settings' : 'LAN configuration' }}</legend>
          <label>IPv4 mode<UiSelect v-model="config.ipv4.mode" :options="[{ value: 'dhcp', label: 'DHCP' }, { value: 'static', label: 'Static' }]" required /></label>
          <template v-if="config.ipv4.mode === 'static'">
            <label>IPv4 address<UiInput v-model="config.ipv4.address" variant="field" required /></label>
            <label>Netmask<UiInput v-model="config.ipv4.netmask" variant="field" required /></label>
            <label>Gateway<UiInput v-model="config.ipv4.gateway" variant="field" required /></label>
          </template>
          <label>Default IPv4 pool (optional)<UiSelect v-model="config.default_pool_id" :options="poolOptions" /></label>
          <p v-if="poolError" role="alert">{{ poolError }}</p>
          <h3>DNS servers</h3>
          <p v-if="!config.dns_servers.length">No override. DHCP can provide DNS.</p>
          <div v-for="(_, i) in config.dns_servers" :key="i" class="actions">
            <UiInput v-model="config.dns_servers[i]" :aria-label="'DNS server ' + (i + 1)" variant="field" required />
            <UiButton @click="config.dns_servers.splice(i, 1)">Remove DNS server</UiButton>
          </div>
          <UiButton variant="outline" @click="config.dns_servers.push('')">Add DNS server</UiButton>
          <h3>Ethernet adapters</h3>
          <label>Exclude from LAN<UiSelect v-model="config.excluded_macs" multiple :options="adapterOptions(config.excluded_macs)" /></label>
          <p v-if="noUplink" role="alert">Keep at least one eligible adapter on the LAN.</p>
          <fieldset v-for="(bond, i) in config.bonds" :key="i">
            <label>Bond name<UiInput v-model="bond.name" variant="field" required maxlength="15" pattern="[A-Za-z][A-Za-z0-9_\-]{0,14}" /></label>
            <label>802.3ad members (choose at least two)<UiSelect v-model="bond.members" multiple :options="adapterOptions(bond.members)" required /></label>
            <UiButton @click="config.bonds.splice(i, 1)">Remove bond</UiButton>
          </fieldset>
          <UiButton variant="outline" :disabled="adapterOptions([]).length < 2" @click="config.bonds.push({ name: '', mode: '802.3ad', members: [] })">Add bond</UiButton>
          <UiButton v-if="!reviewing && !change" type="submit" variant="primary" :disabled="invalidBond || noUplink">Review changes</UiButton>
        </fieldset>
        <dl v-if="reviewing || change" aria-label="Changes from confirmed settings">
          <template v-for="entry in differences" :key="entry.key">
            <dt>{{ entry.key }}</dt><dd>{{ entry.previous }} → {{ entry.candidate }}</dd>
          </template>
        </dl>
        <template v-if="reviewing">
          <p>Changing this network may disconnect you. Reconnect and confirm within 60 seconds or the host will roll back.</p>
          <div class="actions">
            <UiButton variant="primary" :disabled="busy" @click="apply">Apply network changes</UiButton>
            <UiButton :disabled="busy" @click="reviewing = false">Back to editing</UiButton>
          </div>
        </template>
      </form>
    </template>
  </section>
</template>

<style scoped>
.host-network { padding-block: var(--space-4); overflow-wrap: anywhere; }
h3, legend { font-size: var(--text-subheading); color: var(--text-primary); }
dl { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: var(--space-2); }
dd { margin: 0; }
.actions { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; margin-block: var(--space-2); }
fieldset, label { display: grid; gap: var(--space-2); }
fieldset { padding: var(--space-3) 0; border: 0; min-width: 0; margin: 0; }
fieldset > button { justify-self: start; }
[role="alert"] { color: var(--status-error); }
</style>
