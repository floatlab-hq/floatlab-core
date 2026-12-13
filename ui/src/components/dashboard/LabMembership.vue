<script setup lang="ts">
import { ref, watch } from 'vue'
import { idempotencyKey, type components, type HttpApi, type LabApi, type LabInvitation, type LabJoinRequest, type Node, type operations } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSwitch from '../UiSwitch.vue'
import UiTabs from '../UiTabs.vue'
import HostRegistration from './HostRegistration.vue'
import { useManagementRequest } from './management'

type Member = components['schemas']['LabMember']
type Status = operations['getLabStatus']['responses'][200]['content']['application/json']
type Preview = components['schemas']['RemovalPreview']
const props = defineProps<{ api: HttpApi & LabApi; nodes: Node[]; adding?: boolean }>()
const emit = defineEmits<{ changed: []; unauthorized: [] }>()
const { run, busy, error, notice } = useManagementRequest(() => emit('unauthorized'))
const tab = ref(props.adding ? 'invite' : 'members')
const tabs = [
  { id: 'members', label: 'Members' }, { id: 'invite', label: 'Invite host' },
  { id: 'join', label: 'Join lab' }, { id: 'register', label: 'Register host' },
  { id: 'identity', label: 'Identity' }, { id: 'diagnostics', label: 'Raft diagnostics' },
]
type Diagnostics = operations['getClusterDiagnostics']['responses'][200]['content']['application/json']
const diagnostics = ref<Diagnostics>()
function inspectRaft() {
  return run(async () => {
    diagnostics.value = undefined
    diagnostics.value = await props.api.request('/lab/diagnostics') as Diagnostics
  })
}
const status = ref<Status>()
const members = ref<Member[]>([])
const invitation = ref<LabInvitation>()
const join = ref<LabJoinRequest>({
  invitation: { lab_id: '', bootstrap_url: '', fingerprint: '', expires_at: '', token: '' },
  peer_url: '', raft_address: '', rqlite_address: '',
})
const invitationFields = [
  ['lab_id', 'Lab ID'], ['bootstrap_url', 'Bootstrap URL'], ['fingerprint', 'Certificate fingerprint'],
  ['expires_at', 'Expiry (RFC 3339)'], ['token', 'Single-use token'],
] as const
const hostFields = [['peer_url', 'Peer URL'], ['raft_address', 'Raft address'], ['rqlite_address', 'rqlite address']] as const
const preview = ref<Preview>()
const inventory = [
  ['workloads', 'Apps'], ['recovery_points', 'Recovery points'], ['address_reservations', 'Address reservations'],
] as const
const selected = ref<Member>()
const operation = ref('')
const fenced = ref(false)
const reset = ref(false)
const rotation = ref<components['schemas']['IdentityRotation']>()
const rotationId = ref(idempotencyKey())
const confirmed = ref(false)
const hostName = (id: string) => props.nodes.find(node => node.id === id)?.name ?? id

async function load() {
  const [snapshot, roster] = await Promise.all([props.api.getLabStatus(), props.api.listLabMembers()])
  status.value = snapshot as Status
  members.value = (roster as Status).members ?? []
}
function clearSelection() {
  selected.value = preview.value = undefined
  fenced.value = reset.value = false
}
watch(tab, value => {
  clearSelection()
  confirmed.value = false
  invitation.value = undefined
  join.value.invitation.token = ''
  notice.value = error.value = ''
  if (value === 'members') void run(load)
  if (value === 'diagnostics') void inspectRaft()
}, { immediate: true })
function inspect(member: Member) {
  return run(async () => {
    clearSelection()
    if (member.status !== 'removed') {
      const result = await props.api.previewLabRemoval(member.node_id) as Preview
      if (result.member.node_id !== member.node_id) throw new Error('Unexpected member in removal preview')
      preview.value = result
    }
    selected.value = member
    operation.value = member.status === 'removing' && member.operation_id ? member.operation_id : idempotencyKey()
  })
}
function changeMember() {
  const member = selected.value
  if (!member) return
  return run(async () => {
    if (member.status === 'removed') {
      if (!fenced.value || !reset.value) return
      await props.api.releaseLabPeerAddress(member.node_id, operation.value)
      notice.value = 'Management address released.'
    } else {
      if (!preview.value) return
      await props.api.removeLabMember(member.node_id, operation.value)
      notice.value = 'Member removed.'
    }
    clearSelection()
    emit('changed')
    await load()
  })
}
function enroll() {
  return run(async () => {
    const member = await props.api.joinLab({ ...join.value, invitation: { ...join.value.invitation } })
    join.value.invitation.token = ''
    notice.value = 'Joined lab as ' + member.node_id
    emit('changed')
  })
}
function rotate() {
  if (!confirmed.value || !rotationId.value.trim()) return
  return run(async () => {
    rotation.value = await props.api.rotateLabIdentity(rotationId.value.trim()) as components['schemas']['IdentityRotation']
    confirmed.value = false
    emit('changed')
  })
}
</script>

<template>
  <UiTabs v-model="tab" :tabs="tabs.map(item => ({ ...item, disabled: busy && item.id !== tab }))" label="Lab membership">
    <template v-if="tab === 'members'">
      <UiButton :disabled="busy" variant="surface" @click="clearSelection(); run(load)">Refresh members</UiButton>
      <dl v-if="status">
        <dt>Lab</dt><dd>{{ status.lab_id || 'Not enrolled' }}</dd>
        <dt>Local node</dt><dd>{{ status.node_id }}</dd>
        <template v-if="status.quorum !== undefined"><dt>Quorum</dt><dd>{{ status.quorum ? 'Available' : 'Unavailable' }}</dd></template>
        <dt>Trust revision</dt><dd>{{ status.trust_revision }} · Applied {{ status.applied_trust_revision }} · Acknowledged {{ status.acknowledged_trust_revision }}</dd>
        <template v-if="status.local"><dt>Local revision</dt><dd>{{ status.local.generation }} · {{ status.local.revision }}</dd></template>
        <template v-for="replica in status.replicas" :key="replica.node_id"><dt>{{ hostName(replica.node_id) }}</dt><dd>{{ replica.generation }} · {{ replica.revision }}</dd></template>
      </dl>
      <p v-if="status?.join_pending">Enrollment pending</p>
      <p v-if="status && !members.length">No enrolled hosts</p>
      <section v-for="member in members" :key="member.node_id">
        <h3>{{ hostName(member.node_id) }} · {{ member.status }}</h3>
        <dl>
          <dt>Node ID</dt><dd>{{ member.node_id }}</dd>
          <dt>Peer</dt><dd>{{ member.peer_url }}</dd>
          <template v-if="member.status === 'active' && member.mesh_address">
            <dt>WireGuard IPv6</dt><dd>{{ member.mesh_address }}</dd>
            <dt>Lab prefix</dt><dd>{{ member.mesh_prefix }}</dd>
            <dt>WireGuard public key</dt><dd>{{ member.wireguard_public_key }}</dd>
          </template>
          <dt>Raft / rqlite</dt><dd>{{ member.raft_address }} / {{ member.rqlite_address }}</dd>
          <template v-if="member.certificate_fingerprint"><dt>Fingerprint</dt><dd>{{ member.certificate_fingerprint }}</dd></template>
          <template v-if="member.applied_trust_revision !== undefined"><dt>Trust applied</dt><dd>{{ member.applied_trust_revision }}</dd></template>
        </dl>
        <template v-if="selected?.node_id === member.node_id">
          <template v-if="preview">
            <p>{{ preview.remaining_voters }} remaining voters · {{ preview.stale ? 'Cached inventory' : 'Inventory' }} as of {{ preview.observed_at }}</p>
            <p v-for="warning in preview.warnings" :key="warning" class="warning">{{ warning }}</p>
            <details v-for="[key, title] in inventory" :key="key">
              <summary>{{ title }} ({{ preview[key].length }})</summary>
              <dl v-for="(item, index) in preview[key]" :key="index">
                <template v-for="(value, field) in item" :key="field"><dt>{{ String(field).replaceAll('_', ' ') }}</dt><dd>{{ value ?? '—' }}</dd></template>
              </dl>
            </details>
            <UiButton :disabled="busy" @click="changeMember">Confirm removal of {{ hostName(member.node_id) }}</UiButton>
          </template>
          <template v-else>
            <p>This releases only the management address. Workload addresses stay reserved.</p>
            <label>Appliance fenced <UiSwitch v-model="fenced" label="Appliance fenced" :disabled="busy" /></label>
            <label>Appliance reset <UiSwitch v-model="reset" label="Appliance reset" :disabled="busy" /></label>
            <UiButton :disabled="busy || !fenced || !reset" @click="changeMember">Confirm release</UiButton>
          </template>
          <UiButton variant="plain" :disabled="busy" @click="clearSelection">Cancel</UiButton>
        </template>
        <p v-else-if="member.peer_address_released">Management address released</p>
        <UiButton v-else-if="member.node_id !== status?.node_id" variant="outline" :disabled="busy" @click="inspect(member)">{{ member.status === 'removed' ? 'Release management address…' : 'Preview removal' }}</UiButton>
      </section>
    </template>
    <template v-else-if="tab === 'diagnostics'">
      <UiButton :disabled="busy" variant="surface" @click="inspectRaft">Refresh diagnostics</UiButton>
      <template v-if="diagnostics">
        <dl>
          <dt>Observed</dt><dd>{{ diagnostics.observed_at }}</dd>
          <dt>Leader</dt><dd>{{ diagnostics.leader_id ? hostName(diagnostics.leader_id) : 'No single leader observed' }}</dd>
          <dt>Raft progress</dt><dd>{{ diagnostics.converged ? 'All active voters in sync' : 'Convergence unconfirmed' }}</dd>
        </dl>
        <p v-if="!diagnostics.converged" class="warning">Check host availability, voter lists and applied indexes. Refresh to check for catch-up.</p>
        <section v-for="member in diagnostics.members" :key="member.node_id">
          <h3>{{ hostName(member.node_id) }}</h3>
          <dl v-if="member.raft">
            <dt>Role</dt><dd>{{ member.raft.state }} · {{ member.raft.voter ? 'Voter' : 'Non-voter' }}</dd>
            <dt>Observed leader</dt><dd>{{ member.raft.leader_id ? hostName(member.raft.leader_id) : 'Unknown' }}</dd>
            <dt>Term</dt><dd>{{ member.raft.term }}</dd>
            <dt>Applied / committed</dt><dd>{{ member.raft.applied_index }} / {{ member.raft.commit_index }}</dd>
            <dt>Voters</dt><dd>{{ member.raft.voters.map(hostName).join(', ') || 'Unknown' }}</dd>
          </dl>
          <p v-else class="warning">Raft status unavailable</p>
        </section>
      </template>
    </template>
    <template v-else-if="tab === 'invite'">
      <p>Create a single-use invitation valid for 15 minutes. Share these details privately with the joining host.</p>
      <UiButton v-if="!invitation" variant="primary" :disabled="busy" @click="run(async () => { invitation = await api.createLabInvitation() })">Create invitation</UiButton>
      <template v-else>
        <dl><template v-for="[key, label] in invitationFields" :key="key"><dt>{{ label }}</dt><dd>{{ invitation[key] }}</dd></template></dl>
        <UiButton @click="invitation = undefined">Dismiss invitation</UiButton>
      </template>
    </template>
    <form v-else-if="tab === 'join'" @submit.prevent="enroll">
      <p>Use this on the empty appliance you want to enroll.</p>
      <h3>Invitation</h3>
      <label v-for="[key, label] in invitationFields" :key="key">{{ label }}
        <UiInput v-model="join.invitation[key]" :name="key" variant="field" :type="key === 'token' ? 'password' : key === 'bootstrap_url' ? 'url' : 'text'" autocomplete="off" required />
      </label>
      <h3>Local appliance</h3>
      <label v-for="[key, label] in hostFields" :key="key">{{ label }} <UiInput v-model="join[key]" :name="key" variant="field" :type="key === 'peer_url' ? 'url' : 'text'" required /></label>
      <UiButton type="submit" variant="primary" :disabled="busy">Join lab</UiButton>
    </form>
    <HostRegistration v-else-if="tab === 'register'" :api="api" @changed="emit('changed')" @unauthorized="emit('unauthorized')" />
    <form v-else @submit.prevent="rotate">
      <p>Rotate this host’s TLS certificate and replication SSH key. Keep the operation ID to resume until all active members acknowledge the change.</p>
      <label>Operation ID <UiInput v-model="rotationId" variant="field" :disabled="busy" required /></label>
      <label>Confirm identity rotation <UiSwitch v-model="confirmed" label="Confirm identity rotation" :disabled="busy" /></label>
      <UiButton type="submit" :disabled="busy || !confirmed">Rotate or resume</UiButton>
      <template v-if="rotation">
        <p>{{ rotation.operation_id }} · {{ rotation.phase }} · Trust revision {{ rotation.trust_revision }}</p>
        <p v-if="rotation.pending_members?.length">Waiting for {{ rotation.pending_members.map(hostName).join(', ') }}</p>
      </template>
    </form>
    <p v-if="busy" role="status">Working…</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
  </UiTabs>
</template>
<style scoped>
section { border-top: 1px solid var(--line); padding-block: var(--space-3); }
h3 { font-size: var(--text-subheading); margin-block: var(--space-2); }
label { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr)); align-items: center; gap: var(--space-2); margin-bottom: var(--space-3); }
dl { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 2fr); gap: var(--space-2); overflow-wrap: anywhere; }
dd { margin: 0; user-select: all; color: var(--text-primary); }
summary { cursor: pointer; margin-bottom: var(--space-3); }
.warning { color: var(--status-warning); }
[role="alert"] { color: var(--status-error); }
</style>
