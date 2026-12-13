import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { fixtureApi, node } from '../../dashboard/live-fixtures'
import LabMembership from './LabMembership.vue'

const member = { node_id: 'peer', peer_url: 'https://peer.example', raft_address: 'peer:7000', rqlite_address: 'peer:4001', status: 'active' }
const api = {
  ...fixtureApi(),
  request: async () => ({
    observed_at: node.created_at, converged: false, leader_id: node.id,
    members: [
      { node_id: node.id, reachable: true, raft: { state: 'Leader', leader_id: node.id, voter: true, term: 5, applied_index: 301, commit_index: 301, voters: [node.id, 'peer'] } },
      { node_id: 'peer', reachable: false },
    ],
  }),
  getLabStatus: async () => ({ lab_id: 'example', node_id: node.id, trust_revision: 5, applied_trust_revision: 5, acknowledged_trust_revision: 5, quorum: true }),
  listLabMembers: async () => ({ members: [member, { ...member, node_id: 'retired', status: 'removed' }] }),
  createLabInvitation: async () => ({ lab_id: 'example', bootstrap_url: 'https://lab.example', fingerprint: 'example', token: 'demo-only', expires_at: '2026-12-11T04:15:00Z' }),
  joinLab: async () => member,
  previewLabRemoval: async () => ({ member, remaining_voters: 2, stale: true, observed_at: node.created_at, warnings: ['Cached inventory may omit recent changes.'], workloads: [{ name: 'photos' }], recovery_points: [], address_reservations: [] }),
  rotateLabIdentity: async (operation_id: string) => ({ operation_id, phase: 'awaiting-trust', trust_revision: 6, pending_members: ['peer'] }),
}
const meta: Meta<typeof LabMembership> = {
  title: '2. Pattern/Lab Membership', component: LabMembership,
  args: { nodes: [node], api },
}
export default meta
export const Diagnostics: StoryObj<typeof meta> = {
  play: async ({ canvasElement }) => {
    Array.from(canvasElement.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find(button => button.textContent === 'Raft diagnostics')?.click()
  },
}
export const Members: StoryObj<typeof meta> = {}
export const WireGuardMesh: StoryObj<typeof meta> = {
  args: { api: { ...api, listLabMembers: async () => ({ members: [{
    ...member, peer_url: 'https://192.0.2.2:9443', mesh_address: 'fd12:3456:789a:7c00::2',
    mesh_prefix: 'fd12:3456:789a:7c00::/56', wireguard_public_key: 'KfdVGMfYZ6QAJxX2IFsJxqL4SZ9FFEMQXvzlJpWh+V4=',
  }] }) } },
}
export const AddHost: StoryObj<typeof meta> = { args: { adding: true } }
export const NotConfigured: StoryObj<typeof meta> = { args: { api: { ...api, getLabStatus: async () => { throw new Error('Lab enrollment is not configured') } } } }
