<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useManagementRequest } from './management'
import { idempotencyKey, type components, type HostNetworkApi, type HttpApi, type NetworkPool, type NetworkPoolWrite, type Node, type Stack } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import UiTabs from '../UiTabs.vue'

type Network = components['schemas']['Network']
type Prefix = components['schemas']['PrefixPool']
type Allocation = components['schemas']['IpReservation']
const props = defineProps<{ api: HttpApi & HostNetworkApi; nodes: Node[]; stacks: Stack[] }>()
const emit = defineEmits<{ changed: []; unauthorized: [] }>()
const sections = [
  { id: 'ipv4', label: 'IPv4 pools', action: 'Add IPv4 pool' },
  { id: 'prefix', label: 'IPv6 pools', action: 'Add prefix pool' },
  { id: 'allocations', label: 'Allocations', action: 'Reserve IPv6 address' },
  { id: 'networks', label: 'Networks', action: 'Add network' },
]
const tab = ref('ipv4')
const section = computed(() => sections.find(item => item.id === tab.value)!)
const pools = ref<NetworkPool[]>([])
const prefixes = ref<Prefix[]>([])
const allocations = ref<Allocation[]>([])
const networks = ref<Network[]>([])
const detail = ref<Network>()
const filter = ref('')
const { run, busy, error, notice } = useManagementRequest(() => emit('unauthorized'))
const editing = ref(false)
const editingId = ref('')
const remove = ref<{ id: string; label: string }>()
const pool = ref<NetworkPoolWrite>()
const name = ref('')
const cidr = ref('')
const owner = ref('')
const service = ref('')
const address = ref('')
const prefix = ref('')
const apps = computed(() => props.stacks.map(app => ({ label: app.name, value: app.id })))
const eligible = computed(() => prefixes.value.filter(item => !item.stack_id || item.stack_id === owner.value))
const hostName = (id: string) => props.nodes.find(host => host.id === id)?.name ?? id
const appName = (id?: string | null) => id ? props.stacks.find(app => app.id === id)?.name ?? id : 'Shared'
const hosts = computed(() => [...new Set([...props.nodes.map(host => host.id), ...pool.value?.node_ids ?? []])].map(value => ({ value, label: hostName(value) })))
const collection = computed(() => tab.value === 'prefix' ? '/network/pools' : tab.value === 'networks' ? '/networks' : '/network/allocations')
let retry: { signature: string; key: string } | undefined

async function load() {
  detail.value = undefined
  if (tab.value === 'ipv4') pools.value = await props.api.listNetworkPools()
  if (tab.value === 'prefix') prefixes.value = await props.api.request('/network/pools') as Prefix[]
  if (tab.value === 'networks') networks.value = await props.api.request('/networks') as Network[]
  if (tab.value === 'allocations') {
    allocations.value = []
    const query = filter.value ? '?stack_id=' + encodeURIComponent(filter.value) : ''
    allocations.value = await props.api.request('/network/allocations' + query) as Allocation[]
    prefixes.value = await props.api.request('/network/pools') as Prefix[]
  }
}
function inspect(id: string) {
  return run(async () => {
    detail.value = detail.value?.id === id ? undefined : await props.api.request('/networks/' + encodeURIComponent(id)) as Network
  })
}
function cancel() {
  editing.value = false
  remove.value = undefined
  retry = undefined
  error.value = ''
}
watch(tab, () => {
  cancel()
  void run(load)
}, { immediate: true })

function edit(item?: NetworkPool) {
  cancel()
  notice.value = ''
  editing.value = true
  editingId.value = item?.id ?? ''
  pool.value = item
    ? { name: item.name, cidr: item.cidr, start_ip: item.start_ip, end_ip: item.end_ip, node_ids: [...item.node_ids] }
    : { name: '', cidr: '', start_ip: '', end_ip: '', node_ids: [] }
  name.value = cidr.value = service.value = prefix.value = address.value = ''
  owner.value = tab.value === 'allocations' ? filter.value : ''
}

function save() {
  const deleting = remove.value
  const id = deleting?.id ?? editingId.value
  const body = deleting ? undefined : tab.value === 'ipv4' ? pool.value
    : tab.value === 'allocations'
      ? { stack_id: owner.value, service: service.value.trim(), prefix_pool: prefix.value, address: address.value.trim() || undefined }
      : { name: name.value.trim(), [tab.value === 'prefix' ? 'prefix' : 'cidr']: cidr.value.trim(), stack_id: owner.value || undefined }
  const signature = JSON.stringify([tab.value, id, body])
  if (retry?.signature !== signature) retry = { signature, key: idempotencyKey() }
  const key = retry.key
  return run(async () => {
    if (tab.value === 'ipv4') {
      if (deleting) await props.api.deleteNetworkPool(id, key)
      else if (id) await props.api.updateNetworkPool(id, pool.value!, key)
      else await props.api.createNetworkPool(pool.value!, key)
    } else {
      const path = collection.value + (deleting ? '/' + encodeURIComponent(id) : '')
      await props.api.request(path, { method: deleting ? 'DELETE' : 'POST', headers: { 'idempotency-key': key }, body: JSON.stringify(body) })
      if (!deleting && tab.value === 'allocations' && filter.value) filter.value = owner.value
    }
    cancel()
    notice.value = deleting ? 'Removed ' + deleting.label : 'Saved network settings'
    emit('changed')
    await load()
  })
}
</script>

<template>
  <UiTabs v-model="tab" :tabs="sections.map(section => ({ ...section, disabled: busy && tab !== section.id }))" label="Network settings">
    <div class="network">
      <div v-if="!editing && !remove" class="actions">
        <UiButton variant="outline" :disabled="busy" @click="edit()">{{ section.action }}</UiButton>
        <UiButton :disabled="busy" @click="run(load)">Refresh</UiButton>
        <label v-if="tab === 'allocations'">Filter by app
          <UiSelect v-model="filter" :options="apps" :disabled="busy" @change="run(load)" />
        </label>
      </div>
      <form v-if="editing" @submit.prevent="save">
        <fieldset :disabled="busy">
          <legend>{{ editingId ? 'Edit IPv4 pool' : section.action }}</legend>
          <template v-if="tab === 'ipv4' && pool">
            <label>Pool name<UiInput v-model="pool.name" variant="field" required /></label>
            <label>Subnet (CIDR)<UiInput v-model="pool.cidr" variant="field" placeholder="192.0.2.0/24" required /></label>
            <label>First address<UiInput v-model="pool.start_ip" variant="field" placeholder="192.0.2.20" required /></label>
            <label>Last address<UiInput v-model="pool.end_ip" variant="field" placeholder="192.0.2.99" required /></label>
            <label>Member hosts<UiSelect v-model="pool.node_ids" :options="hosts" multiple required /></label>
            <p>For independent allocation, select only the local host. Set its default pool in host network settings.</p>
          </template>
          <template v-else-if="tab === 'allocations'">
            <p>Manual reservations are available on hosts using legacy IPv6 allocation.</p>
            <label>App<UiSelect v-model="owner" :options="apps" required @change="prefix = ''" /></label>
            <label>Service<UiInput v-model="service" variant="field" required /></label>
            <label>Prefix pool<UiSelect v-model="prefix" :options="eligible.map(p => ({ label: p.name + ' · ' + p.prefix, value: p.id }))" required /></label>
            <p v-if="!eligible.length">Add a shared or matching pool under IPv6 pools.</p>
            <label>Address (optional)<UiInput v-model="address" variant="field" placeholder="Automatic" /></label>
          </template>
          <template v-else>
            <label>Name<UiInput v-model="name" variant="field" required /></label>
            <label>IPv6 prefix (CIDR)<UiInput v-model="cidr" variant="field" required placeholder="fd00::/48" /></label>
            <label>Dedicated app (optional)<UiSelect v-model="owner" :options="apps" /></label>
          </template>
          <div class="actions">
            <UiButton type="submit" variant="primary">{{ editingId ? 'Save pool' : section.action }}</UiButton>
            <UiButton @click="cancel">Cancel</UiButton>
          </div>
        </fieldset>
      </form>
      <div v-else-if="remove" class="actions">
        <span v-if="tab === 'allocations'">Withdraw routes before releasing {{ remove.label }}. The address will become available to other apps.</span>
        <span v-else>Delete {{ remove.label }}?</span>
        <UiButton variant="outline" :disabled="busy" @click="save">{{ tab === 'allocations' ? 'Confirm release' : 'Confirm deletion' }}</UiButton>
        <UiButton :disabled="busy" @click="cancel">Cancel</UiButton>
      </div>
      <p v-if="busy || notice" role="status">{{ busy ? 'Updating network view…' : notice }}</p>
      <p v-if="error" role="alert">{{ error }}</p>
      <fieldset v-if="!editing && !remove" :disabled="busy">
        <template v-if="tab === 'ipv4'">
          <p v-if="!busy && !error && !pools.length">No IPv4 pools</p>
          <div v-for="item in pools" :key="item.id" class="row">
            <div>
              <strong>{{ item.name }}</strong> · {{ item.cidr }}
              <p>{{ item.start_ip }} – {{ item.end_ip }}</p>
              <p>{{ item.membership_resolved ? item.node_ids.map(hostName).join(', ') : 'Host membership unresolved' }}</p>
            </div>
            <UiButton @click="edit(item)">Edit</UiButton>
            <UiButton @click="remove = { id: item.id, label: item.name }">Delete</UiButton>
          </div>
        </template>
        <template v-else-if="tab === 'prefix'">
          <p v-if="!busy && !error && !prefixes.length">No IPv6 prefix pools</p>
          <div v-for="item in prefixes" :key="item.id" class="row">
            <div>
              <strong>{{ item.name }}</strong> · {{ item.prefix }}
              <p>{{ appName(item.stack_id) }} · {{ item.allocated_addresses ?? 0 }} allocated</p>
            </div>
            <UiButton :disabled="Boolean(item.allocated_addresses)" @click="remove = { id: item.id, label: item.name }">Delete</UiButton>
          </div>
        </template>
        <template v-else-if="tab === 'allocations'">
          <p v-if="!busy && !error && !allocations.length">No allocations</p>
          <div v-for="item in allocations" :key="item.id" class="row">
            <div>
              <strong>{{ item.address }}</strong> · {{ appName(item.stack_id) }} {{ item.service }}
              <p v-if="item.pool_id">Managed IPv4 · {{ pools.find(p => p.id === item.pool_id)?.name ?? item.pool_id }} · {{ item.state }} · Released when the app is deleted</p>
              <p v-else>{{ prefixes.find(p => p.id === item.prefix_pool)?.name ?? item.prefix_pool }}</p>
              <p>{{ new Date(item.allocated_at).toLocaleString() }}</p>
            </div>
            <UiButton v-if="!item.pool_id" @click="remove = { id: item.id, label: item.address }">Release</UiButton>
          </div>
        </template>
        <template v-else>
          <p v-if="!busy && !error && !networks.length">No logical IPv6 networks</p>
          <div v-for="item in networks" :key="item.id" class="row">
            <div>
              <strong>{{ item.name }}</strong> · {{ item.cidr }}
              <p>{{ appName(item.stack_id) }}</p>
              <dl v-if="detail?.id === item.id">
                <dt>Network ID</dt><dd>{{ detail.id }}</dd>
                <dt>Created</dt><dd>{{ new Date(detail.created_at).toLocaleString() }}</dd>
              </dl>
            </div>
            <UiButton :aria-expanded="detail?.id === item.id" @click="inspect(item.id)">Details</UiButton>
            <UiButton @click="remove = { id: item.id, label: item.name }">Delete</UiButton>
          </div>
        </template>
      </fieldset>
    </div>
  </UiTabs>
</template>

<style scoped>
.network, fieldset { display: grid; gap: var(--space-3); min-width: 0; margin: 0; padding: 0; border: 0; overflow-wrap: anywhere; }
legend { padding: 0 0 var(--space-3); font-size: var(--text-subheading); }
label { display: grid; gap: var(--space-2); }
.actions, .row { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; }
.row { border-bottom: 1px solid var(--line); padding-bottom: var(--space-3); }
.row > div { flex: 1 1 15rem; }
p { margin: 0; color: var(--text-secondary); font-size: var(--text-status); }
[role="alert"] { color: var(--status-error); }
</style>
