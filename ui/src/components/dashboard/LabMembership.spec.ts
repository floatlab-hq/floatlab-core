import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '@floatlab/client'
import { fixtureApi, node } from '../../dashboard/live-fixtures'
import LabMembership from './LabMembership.vue'

const member = { node_id: 'beta', status: 'active', certificate_fingerprint: 'abc' }
const invitation = { lab_id: 'example', bootstrap_url: 'https://example.org', token: 'secret', fingerprint: 'abc', expires_at: '2026-12-12T20:00:00Z' }
const preview = { member, remaining_voters: 2, stale: true, observed_at: node.created_at, warnings: ['Warning'], workloads: [{ name: 'photos' }], recovery_points: [], address_reservations: [] }
async function setup(adding = false) {
  const api = {
    ...fixtureApi(),
    request: vi.fn(),
    getLabStatus: vi.fn().mockResolvedValue({ lab_id: 'lab', quorum: true, node_id: node.id, join_pending: true, replicas: [{ node_id: member.node_id, revision: 4 }] }),
    listLabMembers: vi.fn().mockResolvedValue({ members: [{ node_id: node.id }, member, { node_id: 'old', status: 'removed' }] }),
    createLabInvitation: vi.fn().mockResolvedValue(invitation),
    joinLab: vi.fn().mockResolvedValue(member),
    previewLabRemoval: vi.fn().mockResolvedValue(preview),
    removeLabMember: vi.fn().mockResolvedValue({}),
    rotateLabIdentity: vi.fn().mockResolvedValue({ phase: 'awaiting-trust', pending_members: [node.id] }),
    releaseLabPeerAddress: vi.fn().mockResolvedValue({}),
  }
  const wrapper = mount(LabMembership, { props: { api, nodes: [node], adding } })
  await flushPromises()
  const button = (name: string) => wrapper.findAll('button').find(b => b.text() === name)!
  async function click(name: string) {
    await button(name).trigger('click')
    await flushPromises()
  }
  return { wrapper, api, click, button }
}

describe('Lab membership', () => {
  it('refreshes Raft observations independently and clears stale data on error', async () => {
    const { wrapper, api, click } = await setup()
    const raft = { state: 'Leader', leader_id: node.id, voter: true, term: 5, applied_index: 301, commit_index: 301, voters: [node.id] }
    const view = { observed_at: node.created_at, leader_id: node.id, converged: true, members: [{ node_id: node.id, reachable: true, raft }] }
    api.request.mockResolvedValueOnce(view)
    await click('Raft diagnostics')
    expect(api.request).toHaveBeenCalledWith('/lab/diagnostics')
    expect(wrapper.text()).toContain('All active voters in sync')
    expect(wrapper.text()).toContain('301 / 301')
    expect(wrapper.text()).toContain(node.name)
    api.request.mockResolvedValueOnce({ ...view, converged: false, leader_id: undefined, members: [{ node_id: 'peer' }, { node_id: 'local', raft: { ...raft, voter: false, voters: [] } }] })
    await click('Refresh diagnostics')
    for (const text of ['Convergence unconfirmed', 'No single leader', 'Raft status unavailable', 'Non-voter', 'Unknown']) expect(wrapper.text()).toContain(text)
    api.request.mockRejectedValueOnce(new Error('Offline'))
    await click('Refresh diagnostics')
    expect(wrapper.text()).toContain('Offline')
    expect(wrapper.text()).not.toContain('301 / 301')
  })
  it('shows enrolled WireGuard identities only for active mesh members', async () => {
    const { wrapper, api, click } = await setup()
    expect(wrapper.text()).not.toContain('WireGuard')
    const peer = { ...member, mesh_address: 'fd12:3456:789a:7c00::2', mesh_prefix: 'fd12:3456:789a:7c00::/56', wireguard_public_key: 'public-key' }
    api.listLabMembers.mockResolvedValue({ members: [peer] })
    await click('Refresh members')
    expect(wrapper.text()).toContain('WireGuard IPv6')
    expect(wrapper.text()).toContain(peer.mesh_address)
    expect(wrapper.text()).toContain(peer.mesh_prefix)
    expect(wrapper.text()).toContain(peer.wireguard_public_key)
    api.listLabMembers.mockResolvedValue({ members: [{ ...peer, status: 'removed' }] })
    await click('Refresh members')
    expect(wrapper.text()).not.toContain(peer.mesh_address)
    expect(wrapper.text()).not.toContain('WireGuard')
  })
  it('creates invitations only on request and submits a structured join from the receiving appliance', async () => {
    const { wrapper, api, click } = await setup(true)
    expect(api.createLabInvitation).not.toHaveBeenCalled()
    await click('Create invitation')
    expect(wrapper.text()).toContain(invitation.token)
    await click('Dismiss invitation')
    expect(wrapper.text()).not.toContain(invitation.token)
    await click('Join lab')
    const local = { peer_url: 'https://beta', raft_address: 'beta:7000', rqlite_address: 'beta:4001' }
    for (const [key, value] of Object.entries({ ...invitation, ...local })) await wrapper.get('input[name=' + key + ']').setValue(value)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.joinLab).toHaveBeenCalledWith({ invitation, ...local })
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('')
    expect(wrapper.text()).toContain('Joined lab as beta')
    await click('Register host')
    expect(wrapper.find('[aria-label="Host registration"]').exists()).toBe(true)
  })
  it('previews cached data before removing a remote member and preserves the operation ID on retry', async () => {
    const { wrapper, api, click } = await setup()
    expect(wrapper.text()).toContain('Enrollment pending')
    expect(wrapper.findAll('button').filter(b => b.text() === 'Preview removal')).toHaveLength(1)
    await click('Preview removal')
    expect(api.previewLabRemoval).toHaveBeenCalledWith('beta')
    expect(wrapper.text()).toContain('photos')
    expect(wrapper.text()).toContain('Cached inventory')
    expect(api.removeLabMember).not.toHaveBeenCalled()
    await click('Cancel')
    await click('Preview removal')
    api.removeLabMember.mockRejectedValueOnce(new Error('Lost connection'))
    await click('Confirm removal of beta')
    expect(wrapper.get('[role=alert]').text()).toBe('Lost connection')
    await click('Confirm removal of beta')
    expect(api.removeLabMember).toHaveBeenCalledWith('beta', expect.any(String))
    expect(api.removeLabMember.mock.calls[0]).toEqual(api.removeLabMember.mock.calls[1])
    expect(wrapper.text()).toContain('Member removed')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })
  it('resumes removal with the server operation ID', async () => {
    const { api, click } = await setup()
    api.listLabMembers.mockResolvedValue({ members: [{ ...member, status: 'removing', operation_id: 'continue' }] })
    await click('Refresh members')
    await click('Preview removal')
    await click('Confirm removal of beta')
    expect(api.removeLabMember).toHaveBeenCalledWith('beta', 'continue')
  })
  it('rejects a mismatched preview and handles unauthorized refreshes', async () => {
    const { wrapper, api, click } = await setup()
    api.previewLabRemoval.mockResolvedValueOnce({ member: { node_id: 'other' } })
    await click('Preview removal')
    expect(wrapper.get('[role=alert]').text()).toContain('Unexpected member')
    api.getLabStatus.mockRejectedValueOnce(new ApiError('Expired', 401))
    await click('Refresh members')
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  })
  it('requires both fencing and reset before releasing a removed peer address', async () => {
    const { wrapper, api, click, button } = await setup()
    await click('Release management address…')
    const switches = wrapper.findAll('[role=switch]')
    await switches[0]!.trigger('click')
    expect(button('Confirm release').attributes('disabled')).toBeDefined()
    await switches[1]!.trigger('click')
    await click('Confirm release')
    expect(api.releaseLabPeerAddress).toHaveBeenCalledWith('old', expect.any(String))
    expect(wrapper.text()).toContain('Management address released')
  })
  it('allows resuming rotation using an existing operation ID with confirmation', async () => {
    const { wrapper, api, click } = await setup()
    await click('Identity')
    await wrapper.get('input').setValue('resume-me')
    await wrapper.get('form').trigger('submit')
    expect(api.rotateLabIdentity).not.toHaveBeenCalled()
    await wrapper.get('[role=switch]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.rotateLabIdentity).toHaveBeenCalledWith('resume-me')
    expect(wrapper.text()).toContain('Waiting for lab-alpha')
  })
})
