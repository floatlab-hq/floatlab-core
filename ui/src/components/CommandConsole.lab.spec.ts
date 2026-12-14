import { DOMWrapper, enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import CommandConsole from './CommandConsole.vue'
import { browserApi } from '../api/client'
import App from '../App.vue'

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.unstubAllGlobals()
  document.body.replaceChildren()
  sessionStorage.clear()
})

// Sanitised requests from the three-node run. Keep expected URLs independent of OpenAPI.
const compose = "name: webdav\nservices:\n  web:\n    image: example/web\n    command: ['echo', '$HOME']\n"
const dataset = 'floatlab/webdav/data'
const stack = { '--path-id': 'stack' }
const node = { '--path-id': 'node3' }
const change = { ...node, '--path-change': 'change' }
const target = { '--path-stack-id': 'stack' }
const destination = { destination_node_id: 'node2', network_pool: 'lan' }
const config = {
  version: 1, excluded_macs: [], bonds: [], dns_servers: ['192.0.2.1'], default_pool_id: 'pool3',
  ipv4: { mode: 'static', address: '192.0.2.3', netmask: '255.255.255.0', gateway: '192.0.2.1' },
}
const invitation = { lab_id: 'lab', token: 'fixture', fingerprint: 'fp', bootstrap_url: 'https://one.invalid', expires_at: '2030-01-01T00:00:00Z' }
type Fields = Record<string, unknown>
const calls: [string, string, string, Fields?, (Fields | string)?][] = [
  ['getHealth', 'GET', '/health'],
  ['getReadiness', 'GET', '/health/ready'],
  ['listLabMembers', 'GET', '/lab/members'],
  ['getLabStatus', 'GET', '/lab/status'],
  ['createLabInvitation', 'POST', '/lab/invitations', {}, {}],
  ['joinLab', 'POST', '/lab/join', {}, { invitation, peer_url: 'https://two.invalid:9443', raft_address: 'two:4002', rqlite_address: 'two:4001' }],
  ['listNodes', 'GET', '/nodes'],
  ['getNodeHealth', 'GET', '/nodes/node3/health', node],
  ['listPrefixPools', 'GET', '/network/pools'],
  ['listNetworkPools', 'GET', '/settings/network-pools'],
  ['createNetworkPool', 'POST', '/settings/network-pools', {}, { name: 'lan', cidr: '192.0.2.0/24', start_ip: '192.0.2.30', end_ip: '192.0.2.45', node_ids: ['node3'] }],
  ['getHostNetwork', 'GET', '/nodes/node3/settings/network', node],
  ['applyHostNetwork', 'PUT', '/nodes/node3/settings/network', node, { revision: 'revision', config }],
  ['getHostNetworkChange', 'GET', '/nodes/node3/settings/network/changes/change', change],
  ['confirmHostNetworkChange', 'POST', '/nodes/node3/settings/network/changes/change/confirm', change],
  ['listCatalogApps', 'GET', '/app-catalog'],
  ['previewCatalogNetwork', 'GET', '/app-catalog/silo/node3/network', { ...node, '--path-app': 'silo' }],
  ['installCatalogApp', 'POST', '/app-catalog/silo/node3/start', { ...node, '--path-app': 'silo' }, { name: 'silo' }],
  ['listStacks', 'GET', '/stacks'],
  ['createStack', 'POST', '/stacks', {}, { name: 'webdav', compose_file: compose }],
  ['startStack', 'POST', '/stacks/webdav/start', { '--path-id': 'webdav' }, compose],
  ['startStack', 'POST', '/stacks/stack/start', stack],
  ['getStack', 'GET', '/stacks/stack', stack],
  ['getStackStatus', 'GET', '/stacks/stack/status', stack],
  ['getStackContainers', 'GET', '/stacks/stack/containers', stack],
  ['deleteStack', 'DELETE', '/stacks/stack?purge=false', stack],
  ['getOperation', 'GET', '/operations/job', { '--path-operation-id': 'job' }],
  ['moveStack', 'POST', '/stacks/stack/move', { ...stack, '--header-idempotency-key': 'retry-key' }, destination],
  ['listBackupTargets', 'GET', '/storage/replication/stack/targets', target],
  ['putBackupTarget', 'PUT', '/storage/replication/stack/targets', target, { dataset, node_id: 'node3', schedule: 'm/240 h/24 d/28' }],
  ['triggerReplication', 'POST', '/storage/replication/stack/trigger?dest_node_id=node3&dataset=floatlab%2Fwebdav%2Fdata', { ...target, '--query-dest-node-id': 'node3', '--query-dataset': dataset }, {}],
  ['listReplicationJobs', 'GET', '/storage/replication?stack_id=stack', { '--query-stack-id': 'stack' }],
  ['getBackupConfig', 'GET', '/storage/backups/config?stack_id=stack', { '--query-stack-id': 'stack' }],
  ['listBackupSnapshots', 'GET', '/storage/backups?node_id=node3&source_node_id=node1&dataset=floatlab%2Fwebdav%2Fdata', { '--query-node-id': 'node3', '--query-source-node-id': 'node1', '--query-dataset': dataset }],
  ['restoreBackup', 'POST', '/storage/backups/restore', {}, { name: 'restored', source_node_id: 'node1', backup_node_id: 'node3', destination_node_id: 'node2', compose_file: compose, snapshots: [{ dataset, snapshot: 'fl-sample' }] }],
  ['previewStackFailover', 'GET', '/failover/stack/preview?destination_node_id=node2', { ...target, '--query-destination-node-id': 'node2' }],
  ['triggerStackFailover', 'POST', '/failover/stack/trigger', target, { ...destination, recovery_point: 'verified', primary_fenced: true }],
]

it('signs in from the login screen on the connected appliance', async () => {
  const fetch = vi.fn<typeof window.fetch>().mockResolvedValue(Response.json({}, { status: 401 }))
  vi.stubGlobal('fetch', fetch)
  const app = mount(App)
  await app.get('#username').setValue('admin')
  await app.get('#password').setValue('fixture')
  await app.get('form').trigger('submit')
  expect(fetch).toHaveBeenCalledWith(location.origin + '/api/v1/auth/token', expect.objectContaining({
    method: 'POST', body: JSON.stringify({ username: 'admin', password: 'fixture' }),
  }))
})

async function openForm(operation: string) {
  const fetch = vi.fn<typeof window.fetch>().mockResolvedValue(Response.json({ result: 'ok' }))
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(CommandConsole, { attachTo: document.body, props: { api: browserApi('session'), inline: true } })
  await wrapper.get('[aria-label="Open command palette"]').trigger('click')
  await wrapper.get('[aria-label="Lab API"]').trigger('click')
  const page = new DOMWrapper(document.body)
  await page.get('select[aria-label="Lab operation"]').setValue(operation)
  await flushPromises()
  return { page, fetch }
}

it.each(calls)('submits %s as %s %s', async (operation, method, path, params = {}, body) => {
  const { page, fetch } = await openForm(operation)
  const fields = { ...params, ...(typeof body === 'string' ? { '--body': body } : body) }
  for (const [key, value] of Object.entries(fields)) {
    const input = page.get(`[id$="-${key}"]`)
    if (value === true) await input.trigger('click')
    else await input.setValue(typeof value === 'string' ? value : JSON.stringify(value))
  }
  await page.get('form').trigger('submit')
  await flushPromises()
  if (method !== 'GET') {
    expect(fetch).not.toHaveBeenCalled()
    await page.get('[role="alertdialog"] .danger').trigger('click')
    await flushPromises()
  }
  expect(fetch).toHaveBeenCalledTimes(1)
  const [url, init] = fetch.mock.calls[0]!
  expect(url).toBe(location.origin + '/api/v1' + path)
  expect(init?.method).toBe(method)
  const headers = new Headers(init?.headers)
  expect(headers.get('authorization')).toBe('Bearer session')
  if (method !== 'GET' && !['createLabInvitation', 'joinLab', 'confirmHostNetworkChange'].includes(operation)) {
    expect(headers.get('idempotency-key')).toBeTruthy()
  }
  if (operation === 'moveStack') expect(headers.get('idempotency-key')).toBe('retry-key')
  if (operation === 'getBackupConfig') expect(headers.get('accept')).toBe('application/yaml')
  if (typeof body === 'object') {
    expect(headers.get('content-type')).toBe('application/json')
    expect(JSON.parse(String(init?.body))).toEqual(body)
  } else {
    if (body) expect(headers.get('content-type')).toBe('application/yaml')
    expect(init?.body).toBe(body)
  }
  expect(page.get('output').text()).toContain('ok')
})

it('requires explicit fencing and lets the operator cancel before failover', async () => {
  const { page, fetch } = await openForm('triggerStackFailover')
  await page.get('[id$="---path-stack-id"]').setValue('stack')
  await page.get('[id$="-destination_node_id"]').setValue('node2')
  await page.get('[id$="-recovery_point"]').setValue('preview-proof')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(page.get('[role="alert"]').text()).toContain('primary_fenced')
  expect(page.find('[role="alertdialog"]').exists()).toBe(false)
  await page.get('[role="switch"]').trigger('click')
  await page.get('form').trigger('submit')
  await flushPromises()
  const cancel = page.get('[role="alertdialog"] button')
  expect(document.activeElement).toBe(cancel.element)
  await cancel.trigger('click')
  await flushPromises()
  expect(fetch).not.toHaveBeenCalled()
  expect(page.get('output').text()).toContain('cancelled')
  await page.get('select').setValue('joinLab')
  expect(page.find('output').exists()).toBe(false)
  await page.get('textarea').setValue(JSON.stringify(invitation))
  await page.get('select').setValue('getHealth')
  await page.get('select').setValue('joinLab')
  expect((page.get('textarea').element as HTMLTextAreaElement).value).toBe('')
  await page.get('textarea').trigger('keydown', { key: 'Escape' })
  expect(page.find('[role="dialog"]').exists()).toBe(false)
  expect(document.activeElement).toBe(page.get('[aria-label="Open command palette"]').element)
})

it('shows a permanent deletion warning when purge is selected', async () => {
  const { page, fetch } = await openForm('deleteStack')
  await page.get('[id$="---path-id"]').setValue('stack')
  await page.get('[role="switch"]').trigger('click')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(page.get('[role="alertdialog"]').text()).toContain('permanently delete')
  expect(fetch).not.toHaveBeenCalled()
})

it('supports keyboard access and shows errors without dropping the draft', async () => {
  const fetch = vi.fn<typeof window.fetch>().mockResolvedValue(Response.json({ error: 'No eligible pool' }, { status: 409 }))
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(CommandConsole, { attachTo: document.body, props: { api: browserApi('session'), inline: true } })
  await wrapper.get('[aria-label="Open command palette"]').trigger('click')
  await wrapper.get('#palette-input').trigger('keydown', { key: 'Tab', shiftKey: true })
  expect(document.activeElement).toBe(wrapper.get('[aria-label="Lab API"]').element)
  await wrapper.get('[aria-label="Lab API"]').trigger('click')
  await flushPromises()
  const page = new DOMWrapper(document.body)
  expect(document.activeElement).toBe(page.get('select').element)
  await page.get('select').setValue('startStack')
  await page.get('[id$="---path-id"]').setValue('webdav')
  await page.get('textarea').setValue(compose)
  await page.get('textarea').trigger('keydown', { key: 'Enter' })
  expect(page.find('[role="alertdialog"]').exists()).toBe(false)
  await page.get('form').trigger('submit')
  await flushPromises()
  await page.get('[role="alertdialog"] .danger').trigger('click')
  await flushPromises()
  expect(page.get('[role="alert"]').text()).toBe('No eligible pool')
  expect((page.get('textarea').element as HTMLTextAreaElement).value).toBe(compose)
  expect(document.activeElement).toBe(page.get('output').element)
  await page.get('[role="dialog"] button').trigger('click')
  expect(page.find('[role="dialog"]').exists()).toBe(false)
})

it('rejects malformed invitation JSON before confirmation', async () => {
  const { page, fetch } = await openForm('joinLab')
  await page.get('textarea').setValue('{')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(page.get('[role="alert"]').text()).toContain('Enter valid JSON for invitation')
  expect(page.find('[role="alertdialog"]').exists()).toBe(false)
  expect(fetch).not.toHaveBeenCalled()
})
