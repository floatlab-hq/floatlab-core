import { flushPromises, mount, enableAutoUnmount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type Operation } from '@floatlab/client'
import LiveDashboard from './LiveDashboard.vue'
import { fixtureApi, interactiveFixtureApi, stack, node, failoverTarget, failoverPoint } from '../../dashboard/live-fixtures'
import CreateApp from './CreateApp.vue'
import WorkloadDetail from './WorkloadDetail.vue'
import CommandConsole from '../CommandConsole.vue'
import LabDashboard from './LabDashboard.vue'
import BackupTargets from './BackupTargets.vue'
import StackArchive from './StackArchive.vue'
import NotificationDestinations from './NotificationDestinations.vue'
vi.mock('../ComposeEditor.vue', () => ({ default: {
  props: ['modelValue', 'disabled'], emits: ['update:modelValue', 'validity'],
  template: '<textarea :value="modelValue" :disabled="disabled" @input="$emit(\'update:modelValue\', $event.target.value); $emit(\'validity\', true)" />',
} }))
enableAutoUnmount(afterEach)
afterEach(() => vi.useRealTimers())
describe('Live dashboard', () => {
  it('returns keyboard focus to the original dashboard opener across panel transitions', async () => {
    const base = interactiveFixtureApi()
    const api = { ...base, request: async (path: string) => path === '/nodes/node-1/stacks' ? [stack] : base.request(path) }
    const wrapper = mount(LiveDashboard, { props: { api }, attachTo: document.body })
    await flushPromises()
    async function click(selector: string) {
      const control = wrapper.get(selector)
      ;(control.element as HTMLElement).focus()
      await control.trigger('click')
      await flushPromises()
      return control.element
    }
    const events = await click('.dashboard-events')
    await click('[aria-label="Recent lab events"] .button.surface:not([aria-label])')
    await wrapper.get('[aria-label="Activity & logs"]').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(document.activeElement).toBe(events)
    const host = await click('[aria-label="Inspect lab-alpha"]')
    await wrapper.findAll('[role=tab]').find(item => item.text() === 'Apps')!.trigger('click')
    await wrapper.findAll('button').find(item => item.text() === 'Check app assignments')!.trigger('click')
    await flushPromises()
    await click('[role=tabpanel] dt button')
    await wrapper.get('.detail-panel').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(document.activeElement).toBe(host)
  })
  it('opens management workflows from the live menu without opening the console', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: interactiveFixtureApi() } })
    await flushPromises()
    for (const [item, tab] of [['Lab members', 'Members'], ['Network settings', 'IPv4 pools'], ['System settings', 'Health'], ['Activity & logs', 'Alerts'], ['Alert rules', 'Alert rules']]) {
      await wrapper.get('[aria-label="Settings"]').trigger('click')
      await wrapper.findAll('.dashboard-settings-dropdown button').find(button => button.text() === item)!.trigger('click')
      await flushPromises()
      expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe(tab)
      expect(wrapper.find('#palette-input').exists()).toBe(false)
    }
    await wrapper.get('.dashboard-events').trigger('click')
    await wrapper.findAll('button').find(button => button.text() === 'Activity & logs')!.trigger('click')
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('Alerts')
  })

  it.each(['succeeded', 'failed'] as const)('tracks a database installed from the library with an explicit external IP pool until %s', async state => {
    vi.useFakeTimers()
    const request = vi.fn(async (path: string) => {
      if (path === '/app-catalog') return [{ id: 'mysql', title: 'MySQL' }]
      if (path === '/app-catalog/mysql/' + node.id + '/network') return { requires_network: true, pools: [{ name: 'database', start_ip: '192.0.2.10', end_ip: '192.0.2.20' }] }
      if (path === '/stacks/db/status') return { stack_ip: '192.0.2.12' }
      return { operation_id: 'install', stack_id: 'db' }
    })
    const getOperation = vi.fn().mockResolvedValueOnce({ state: 'running' }).mockResolvedValue({ state, error: state === 'failed' ? 'Pool exhausted' : undefined })
    const api = { ...interactiveFixtureApi([]), request, getOperation }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'App library')!.trigger('click')
    await flushPromises()
    await wrapper.get('#catalog-external-ip').setValue(true)
    expect(wrapper.get('.catalog-form button[type="submit"]').attributes('disabled')).toBeDefined()
    await wrapper.get('#catalog-pool').setValue('database')
    await wrapper.get('.catalog-form').trigger('submit')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/app-catalog/mysql/' + node.id + '/start', expect.objectContaining({ method: 'POST', body: JSON.stringify({ name: 'mysql', external_ip: true, network_pool: 'database' }) }))
    expect(wrapper.find('.catalog-form').exists()).toBe(false)
    expect(wrapper.text()).toContain('Installing mysql')
    await vi.advanceTimersByTimeAsync(2000)
    expect(getOperation).toHaveBeenCalledWith('install')
    expect(wrapper.text()).toContain(state === 'succeeded' ? 'mysql started · 192.0.2.12' : 'mysql installation failed · Pool exhausted')
    await wrapper.findAll('button').find(button => button.text() === 'Dismiss')!.trigger('click')
    expect(wrapper.text()).not.toContain('mysql')
  })
  it('opens archive import, idle stack export, and notification destination settings', async () => {
    const api = {...interactiveFixtureApi([{...stack,state:'Idle' as const}]),exportStackArchive:vi.fn().mockResolvedValue(new Response('data')),importStackArchive:vi.fn().mockResolvedValue({operation_id:'import',stack_id:'new',status:'pending'})}
    const wrapper = mount(LiveDashboard,{props:{api},global:{stubs:{Teleport:true}}})
    await flushPromises()
    await wrapper.get('button[aria-label="Add app"]').trigger('click')
    await wrapper.get('button[aria-label="Restore app"]').trigger('click')
    expect(wrapper.find('.add-app-options').exists()).toBe(false)
    expect(wrapper.getComponent(StackArchive).props('stack')).toBeUndefined()
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    await wrapper.get('[title="Import archive"]').trigger('click')
    expect(wrapper.getComponent(StackArchive).props('stack')).toBeUndefined()
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    await wrapper.get(`[aria-label="${stack.name} runtime: Stopped"]`).trigger('click')
    await wrapper.findAll('[role=menuitem]').find(button => button.text() === 'Export archive…')!.trigger('click')
    expect(wrapper.getComponent(StackArchive).props('stack')?.id).toBe(stack.id)
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    await wrapper.get('[aria-label="Settings"]').trigger('click')
    await wrapper.findAll('button').find(button => button.text() === 'Notification destinations')!.trigger('click')
    await flushPromises()
    expect(wrapper.findComponent(NotificationDestinations).exists()).toBe(true)
  })
  it('asks for explicit confirmation before purging a terminated app', async () => {
    const deleteStack = vi.fn()
    const api = { ...interactiveFixtureApi([{ ...stack, state: 'Terminated' }]), deleteStack }
    const wrapper = mount(LiveDashboard, { props: { api }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get(`[aria-label="${stack.name} runtime: Terminated"]`).trigger('click')
    await wrapper.findAll('[role=menuitem]').find(button => button.text() === 'Purge app data…')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(`Permanently purge ${stack.name} and its ZFS data?`)
    expect(deleteStack).not.toHaveBeenCalled()
  })
  it('shows active setup alerts with DNS and host invitation actions', async () => {
    const api = {
      ...interactiveFixtureApi([]),
      listAlerts: vi.fn().mockResolvedValue([
        { id: 'dns', rule_id: 'setup.dns', message: 'Connect DNS' },
        { id: 'second', rule_id: 'setup.second_host', message: 'Add a second host for backups' },
        { id: 'third', rule_id: 'setup.third_host', message: 'Add a third host for quorum' },
      ]),
      getLabDNS: vi.fn().mockResolvedValue({ state: 'unconfigured', message: 'Connect DNS' }),
      configureLabDNS: vi.fn(),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(api.listAlerts).toHaveBeenCalledWith('active', 'setup')
    const setup = wrapper.get('[aria-labelledby="setup-heading"]')
    expect(setup.findAll('li')).toHaveLength(3)
    await setup.get('button').trigger('click')
    expect(wrapper.get('[aria-label="Lab DNS"]').text()).toContain('Connect DNS')
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    await setup.findAll('button')[1]!.trigger('click')
    await flushPromises()
    expect(wrapper.get('.detail-panel[aria-label="Add host"]').text()).toContain('Create invitation')
    expect(wrapper.find('#palette-input').exists()).toBe(false)
    api.listAlerts.mockResolvedValue([])
    wrapper.getComponent(CommandConsole).vm.$emit('completed')
    await flushPromises()
    expect(wrapper.find('[aria-labelledby="setup-heading"]').exists()).toBe(false)
    expect(wrapper.get('.dashboard-footer').text()).toContain('Lab DNS settings')
  })
  it('keeps the dashboard available before a lab is created', async () => {
    const api = { ...fixtureApi(), getLabDNS: vi.fn().mockRejectedValue(new ApiError('Lab unavailable', 503, 'lab_dns_unavailable')) }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(wrapper.text()).not.toContain('Lab unavailable')
    expect(wrapper.find('[aria-labelledby="setup-heading"]').exists()).toBe(false)
    expect(wrapper.get('.dashboard-footer').text()).not.toContain('Lab DNS settings')
  })
  it('mounts the command palette in the navigation box instead of a floating overlay', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: fixtureApi() } })
    await flushPromises()
    expect(wrapper.get('.dashboard-command-container').findComponent(CommandConsole).props('inline')).toBe(true)
    expect(wrapper.find('.palette-trigger').exists()).toBe(false)
    await wrapper.get('[aria-label="Open command palette"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('.dashboard-command-container').find('#palette-input').exists()).toBe(true)
    expect(wrapper.find('.palette-backdrop').exists()).toBe(false)
  })
  it('renders through the Lab Dashboard story component and opens the node key', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: fixtureApi() } })
    await flushPromises()
    const dashboard = wrapper.getComponent(LabDashboard)
    expect(dashboard.props()).toMatchObject({ live: true, labName: 'My lab' })
    expect(wrapper.get('.dashboard-footer').text()).not.toMatch(/Sign out|Refresh|Node key/)
    expect(wrapper.find('.dashboard-quorum').exists()).toBe(false)
    await wrapper.get('[aria-label="Settings"]').trigger('click')
    expect(wrapper.find('[aria-label="Backup destinations"]').exists()).toBe(false)
    await wrapper.findAll('button').find(button => button.text().startsWith('Node key'))!.trigger('click')
    expect(wrapper.get('[aria-label="Node key"]').text()).toContain('lab-alpha')
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    expect(wrapper.find('[aria-label="Node key"]').exists()).toBe(false)
  })
  it('installs from the catalog and refreshes the app directory', async () => {
    const listStacks = vi.fn().mockResolvedValue([])
    const request = vi.fn(async (path: string) => path === '/app-catalog' ? [{ id: 'mysql' }]
      : path.endsWith('/network') ? { requires_network: true, pools: [{ name: 'db', start_ip: '192.0.2.2', end_ip: '192.0.2.5' }] }
      : path.endsWith('/status') ? { stack_ip: '192.0.2.2' } : { status: 'pending', operation_id: 'install', stack_id: 'database' })
    const wrapper = mount(LiveDashboard, { props: { api: { ...fixtureApi(), request, listStacks, getOperation: vi.fn().mockResolvedValue({ state: 'succeeded' }) } } })
    await flushPromises()
    await wrapper.get('button[aria-label="Add app"]').trigger('click')
    expect(request).not.toHaveBeenCalledWith('/app-catalog', expect.anything())
    await wrapper.get('button[aria-label="Install app"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.add-app-options').exists()).toBe(false)
    await wrapper.get('#catalog-external-ip').setValue(true)
    await wrapper.get('#catalog-pool').setValue('db')
    await wrapper.get('[aria-label="Install app"] form').trigger('submit')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/app-catalog/mysql/node-1/start', expect.objectContaining({ method: 'POST', body: JSON.stringify({ name: 'mysql', external_ip: true, network_pool: 'db' }) }))
    expect(wrapper.find('[aria-label="Install app"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('mysql started · 192.0.2.2')
    expect(listStacks.mock.calls.length).toBeGreaterThan(1)
    wrapper.unmount()
  })

  it('reports a network failure after a catalog install was accepted', async () => {
    const request = vi.fn(async (path: string) => path === '/app-catalog' ? [{ id: 'pingvin-share' }] : path.endsWith('/network') ? { requires_network: false, pools: [] } : { status: 'pending', operation_id: 'install', stack_id: 'app' })
    const getOperation = vi.fn().mockResolvedValue({ state: 'failed', error: 'No eligible network pool' })
    const wrapper = mount(LiveDashboard, { props: { api: { ...fixtureApi(), request, getOperation } } })
    await flushPromises()
    await wrapper.get('button[aria-label="Add app"]').trigger('click')
    await wrapper.get('button[aria-label="Install app"]').trigger('click')
    await flushPromises()
    await wrapper.get('[aria-label="Install app"] form').trigger('submit')
    await flushPromises()
    expect(getOperation).toHaveBeenCalledWith('install')
    expect(wrapper.get('[role="alert"]').text()).toContain('pingvin-share installation failed · No eligible network pool')
    wrapper.unmount()
  })

  it('shows all app tiles, disables unavailable actions, and returns focus after Escape', async () => {
    const api = { ...fixtureApi(), request: undefined, listNodes: async () => [] }
    const wrapper = mount(LiveDashboard, { props: { api }, attachTo: document.body })
    await flushPromises()
    const add = wrapper.get<HTMLButtonElement>('button[aria-label="Add app"]')
    add.element.focus()
    await add.trigger('click')
    const chooser = wrapper.get('section[aria-label="Add app"]')
    expect(document.activeElement).toBe(chooser.element)
    const options = chooser.get('.add-app-options').findAll('button')
    expect(options.map(button => button.attributes('aria-label'))).toEqual(['Install app', 'Restore app', 'Create app'])
    expect(options.every(button => button.element.disabled)).toBe(true)
    await chooser.trigger('keydown', { key: 'Escape' })
    expect(wrapper.find('.add-app-options').exists()).toBe(false)
    expect(document.activeElement).toBe(add.element)
  })

  it('lists local and cached peer apps together under their active hosts', async () => {
    const peer = { ...node, id: 'node-2', name: 'lab-beta' }
    const api = {
      ...fixtureApi(),
      listNodes: async () => [node, peer],
      listStacks: async () => [stack, { ...stack, id: 'peer-app', name: 'web', primary_node: peer.id, replica: true }],
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    const rows = wrapper.getComponent(LabDashboard).props('apps')
    expect(rows.map(app => [app.name, app.host])).toEqual([
      ['plex', node.name],
      ['web (cached)', peer.name],
    ])
  })
  it('matches the newest ZFS usage to the root dataset on each active host', async () => {
    const standby = { ...node, id: 'node-2', name: 'lab-beta' }
    const series = (nodeId: string, dataset: string, ...values: number[]) => ({
      labels: { node_id: nodeId, dataset },
      points: values.map((value, ts) => ({ ts, value })),
    })
    const request = vi.fn().mockResolvedValue({ series: [
      series(node.id, stack.dataset_path, 8 * 2 ** 30),
      series(standby.id, stack.dataset_path, 3 * 2 ** 30, 4 * 2 ** 30),
      series(standby.id, stack.dataset_path + '/child', 2 * 2 ** 30),
      series(standby.id, 'floatlab/web', 0),
    ] })
    const api = {
      ...fixtureApi(),
      request,
      listNodes: async () => [node, standby],
      listStacks: async () => [
        { ...stack, state: 'RunningBackup' as const, secondary_node: standby.id },
        { ...stack, id: 'peer', name: 'web', primary_node: standby.id, dataset_path: 'floatlab/web', replica: true },
        { ...stack, id: 'missing', name: 'archive', dataset_path: 'floatlab/archive' },
      ],
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(request).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('/stats/query?query=fl_zfs_dataset_used_bytes'))
    expect(wrapper.getComponent(LabDashboard).props('apps').find(app => app.id === 'stack-1')?.storageUsedBytes).toBe(4 * 2 ** 30)
    expect(wrapper.getComponent(LabDashboard).props('apps').find(app => app.id === 'peer')?.storageUsedBytes).toBe(0)
    expect(wrapper.getComponent(LabDashboard).props('apps').find(app => app.id === 'missing')?.storageUsedBytes).toBeUndefined()
  })
  it('signs out through the settings dropdown', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: fixtureApi() } })
    await flushPromises()
    await wrapper.get('[aria-label="Settings"]').trigger('click')
    await wrapper.findAll('.dashboard-settings-dropdown button').find(button => button.text() === 'Sign out')!.trigger('click')
    expect(wrapper.emitted('logout')).toHaveLength(1)
  })
  it('previews three events on desktop and opens their full history', async () => {
    const api = { ...fixtureApi(), listNotifications: vi.fn().mockResolvedValue([]), listAuditLog: vi.fn().mockResolvedValue(Array.from({ length: 5 }, (_, index) => ({ id: `event-${index}`, actor: 'admin', action: `Action ${index}`, resource_type: 'stack', resource_id: 'stack-1', ts: `2026-11-02T05:0${index}:00Z` }))) }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(wrapper.findAll('.split-idle .lab-event-row')).toHaveLength(3)
    await wrapper.get('.dashboard-events').trigger('click')
    expect(wrapper.get('.detail-panel').findAll('.lab-event-row')).toHaveLength(5)
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    expect(wrapper.findAll('.split-idle .lab-event-row')).toHaveLength(3)
  })
  it('shows durable workload activity even when there are no alert notifications', async () => {
    const api = { ...fixtureApi(), listNotifications: vi.fn().mockResolvedValue([]), listAuditLog: vi.fn().mockResolvedValue([
      { id: 'audit-1', actor: 'admin', action: 'StartStack', resource_type: 'stack', resource_id: 'stack-1', ts: '2026-11-02T05:00:00Z', outcome: 'failed' },
    ]) }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(api.listAuditLog).toHaveBeenCalledOnce()
    expect(wrapper.get('.dashboard-events').attributes('aria-label')).toContain('1 recent errors')
    await wrapper.get('.dashboard-events').trigger('click')
    const events = wrapper.get('[aria-label="Recent lab events"]')
    expect(events.text()).toContain('StartStack')
    expect(events.text()).toContain('plex · failed · admin')
    expect(events.get('.lab-event-row').classes()).toContain('error')
  })
  it('keeps notifications visible when audit history is unavailable', async () => {
    const api = { ...fixtureApi(), listAuditLog: vi.fn().mockRejectedValue(new ApiError('History offline', 503)) }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('History offline')
    await wrapper.get('.dashboard-events').trigger('click')
    expect(wrapper.get('[aria-label="Recent lab events"]').text()).toContain('plex is running')
  })
  it('opens the side panel when selecting a row and follows keyboard app selection', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: interactiveFixtureApi([stack, { ...stack, id: 'stack-2', name: 'zulu' }]) }, attachTo: document.body })
    await flushPromises()
    const rows = wrapper.findAll('.app-row')
    await rows[0]!.trigger('click')
    await flushPromises()
    expect(wrapper.get('.split-view').classes()).toContain('is-open')
    expect(wrapper.getComponent(WorkloadDetail).props('stack').id).toBe(stack.id)
    await rows[0]!.trigger('keydown', { key: 'ArrowDown' })
    await flushPromises()
    expect(wrapper.getComponent(WorkloadDetail).props('stack').id).toBe('stack-2')
    expect(document.activeElement).toBe(rows[1]!.element)
  })
  it('returns from mobile detail via the back button or a browser history event', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    const push = vi.spyOn(window.history, 'pushState').mockImplementation(() => {})
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => {})
    vi.spyOn(window.history, 'state', 'get').mockReturnValue({ labDetail: true })
    const api = interactiveFixtureApi()
    const load = vi.spyOn(api, 'listContainers')
    try {
      const wrapper = mount(LiveDashboard, { props: { api }, attachTo: document.body })
      await flushPromises()
      const row = wrapper.get('.app-row')
      await row.trigger('click')
      await flushPromises()
      expect(load).toHaveBeenCalledTimes(1)
      expect(wrapper.find('.app-services').exists()).toBe(false)
      expect(push).toHaveBeenCalledTimes(1)
      await wrapper.get('.panel-back').trigger('click')
      expect(back).toHaveBeenCalledTimes(1)
      expect(wrapper.find('.split-detail').exists()).toBe(false)
      expect(document.activeElement).toBe(row.element)
      await wrapper.get('.host-link').trigger('click')
      expect(wrapper.get('.detail-panel').text()).toContain(node.hostname)
      window.dispatchEvent(new window.PopStateEvent('popstate'))
      await flushPromises()
      expect(wrapper.find('.split-detail').exists()).toBe(false)
      expect(back).toHaveBeenCalledTimes(1)
      wrapper.unmount()
    } finally { vi.restoreAllMocks(); vi.unstubAllGlobals() }
  })

  it('opens app logs directly from the selected host', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: interactiveFixtureApi([stack]) }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('.host-link').trigger('click')
    await wrapper.findAll('[role=tab]').find(tab => tab.text() === 'Apps')!.trigger('click')
    await wrapper.get('.split-detail .app-runtime button').trigger('click')
    await wrapper.findAll('[role=menuitem]').find(item => item.text() === 'View logs')!.trigger('click')
    await flushPromises()
    expect(wrapper.getComponent(WorkloadDetail).props('stack').id).toBe(stack.id)
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('Logs')
  })
  it('opens real workload tools and refreshes after commands complete', async () => {
    const api = interactiveFixtureApi()
    const list = vi.spyOn(api, 'listStacks')
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    await wrapper.get('[aria-label="Open plex"]').trigger('click')
    await flushPromises()
    expect(wrapper.getComponent(WorkloadDetail).props('stack').id).toBe('stack-1')
    wrapper.getComponent(CommandConsole).vm.$emit('completed')
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(2)
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    expect(wrapper.findComponent(WorkloadDetail).exists()).toBe(false)
  })
  it('explains the direct restore limitation before submitting a compatibility request', async () => {
    const request = vi.fn().mockResolvedValue({})
    const wrapper = mount(LiveDashboard, { props: { api: { ...interactiveFixtureApi([{ ...stack, state: 'RunningBackup', secondary_node: 'backup' }]), request } } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-restoreStack', stack.id)
    await flushPromises()
    const panel = wrapper.get('[aria-label="Restore primary"]')
    expect(panel.text()).toContain('require a coordinated takeover')
    expect(request).not.toHaveBeenCalledWith('/stacks/stack-1/restore', expect.anything())
    await panel.get('details button').trigger('click')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/stacks/stack-1/restore', expect.objectContaining({ method: 'POST' }))
  })
  it.each(['start', 'stop', 'restartStack'])('runs %s inline without confirmation or opening the palette', async action => {
    const startStack = vi.fn().mockResolvedValue({}), stopStack = vi.fn().mockResolvedValue({}), request = vi.fn().mockResolvedValue({})
    const wrapper = mount(LiveDashboard, { props: { api: { ...interactiveFixtureApi(), startStack, stopStack, request } }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', `app-${action}`, 'stack-1')
    await flushPromises()
    if (action === 'start') expect(startStack).toHaveBeenCalledWith('stack-1', expect.any(String))
    else if (action === 'stop') expect(stopStack).toHaveBeenCalledWith('stack-1', expect.any(String))
    else expect(request).toHaveBeenCalledWith(expect.stringContaining('/stacks/stack-1/'), expect.objectContaining({ method: 'POST' }))
    expect(wrapper.find('#palette-input').exists()).toBe(false)
    expect(wrapper.find('[aria-labelledby="palette-confirm-title"]').exists()).toBe(false)
    expect(wrapper.findComponent(WorkloadDetail).exists()).toBe(false)
  })
  it.each(['takeover', 'clone'] as const)('verifies and confirms a fenced %s from a cached app', async mode => {
    const pool = { id: 'pool-2', name: 'beta-pool', cidr: '192.168.1.0/24', start_ip: '192.168.1.50', end_ip: '192.168.1.59', node_ids: [failoverTarget.id], membership_resolved: true }
    const api = {
      ...interactiveFixtureApi([{ ...stack, secondary_node: failoverTarget.id, replica: true, stale: true }]),
      listNodes: async () => [{ ...node, status: 'offline' as const }, failoverTarget],
      listNetworkPools: vi.fn().mockResolvedValue([pool]),
      previewFailover: vi.fn().mockResolvedValue({ ...failoverPoint, mode, requires_network: mode === 'clone' }),
      triggerFailover: vi.fn().mockResolvedValue({ operation_id: 'recover', status: 'pending' }),
      getOperation: vi.fn().mockResolvedValue({ state: 'succeeded' }),
    }
    const wrapper = mount(LiveDashboard, { props: { api }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('[aria-label^="plex (cached) replication:"]').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Fail over to standby')!.trigger('click')
    await flushPromises()
    const panel = wrapper.get('[aria-label="Fail over plex"]')
    expect(api.previewFailover).toHaveBeenCalledWith(stack.id, failoverTarget.id)
    expect(panel.text()).toContain('fl-verified')
    expect(panel.text()).toContain('60 seconds of writes')
    expect(panel.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await panel.get('form').trigger('submit')
    expect(api.triggerFailover).not.toHaveBeenCalled()
    await panel.get('[role="switch"]').trigger('click')
    if (mode === 'clone') {
      expect(panel.text()).toContain('new IP address and MAC address')
      await panel.get('#failover-name').setValue(stack.name)
      expect(panel.get('button[type="submit"]').attributes('disabled')).toBeDefined()
      await panel.get('#failover-name').setValue('plex-recovery')
      await panel.get('#failover-network-pool').setValue(pool.name)
    } else {
      expect(panel.find('#failover-name').exists()).toBe(false)
      expect(api.listNetworkPools).not.toHaveBeenCalled()
    }
    expect(panel.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(api.triggerFailover).toHaveBeenCalledWith(stack.id, {
      destination_node_id: failoverTarget.id, primary_fenced: true, recovery_point: 'verified-point',
      ...(mode === 'clone' ? { name: 'plex-recovery', network_pool: pool.name } : {}),
    }, expect.any(String))
    expect(api.getOperation).toHaveBeenCalledWith('recover')
    expect(panel.text()).toContain('recovered on lab-beta')
  })
  it('offers the standalone standby switch only after the controller explicitly reports no active lab', async () => {
    const request = vi.fn().mockResolvedValue({ operation_id: 'legacy' })
    const api = {
      ...interactiveFixtureApi([{ ...stack, secondary_node: failoverTarget.id }]), request,
      previewFailover: vi.fn().mockRejectedValue(new ApiError('Standalone controller', 409, 'standalone_failover')),
      getOperation: vi.fn().mockResolvedValue({ state: 'running' }),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-triggerFailover', stack.id)
    await flushPromises()
    const panel = wrapper.get('[aria-label="Fail over plex"]')
    expect(panel.text()).toContain('cannot verify a recovery point')
    await panel.get('form').trigger('submit')
    expect(api.getOperation).not.toHaveBeenCalled()
    await panel.get('[role="switch"]').trigger('click')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/stacks/stack-1/failover', expect.objectContaining({ method: 'POST', body: '{"action":"trigger"}' }))
    expect(api.getOperation).toHaveBeenCalledWith('legacy')
  })
  it.each([{ secondary_node: 'different' }, { replica: true }])('blocks a stale standalone failover after a change to %o', async change => {
    const original = { ...stack, secondary_node: failoverTarget.id }
    const request = vi.fn().mockResolvedValue({})
    const listStacks = vi.fn().mockResolvedValueOnce([original]).mockResolvedValue([{ ...original, ...change }])
    const api = {
      ...interactiveFixtureApi(), request, listStacks,
      previewFailover: vi.fn().mockRejectedValue(new ApiError('Standalone controller', 409, 'standalone_failover')),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-triggerFailover', stack.id)
    await flushPromises()
    const panel = wrapper.get('[aria-label="Fail over plex"]')
    await panel.get('[role=switch]').trigger('click')
    wrapper.getComponent(CommandConsole).vm.$emit('completed')
    await flushPromises()
    expect(panel.get('[type=submit]').attributes('disabled')).toBeDefined()
    await panel.get('form').trigger('submit')
    expect(request).not.toHaveBeenCalledWith('/stacks/stack-1/failover', expect.anything())
  })
  it('lets the operator reload a replica preview that could not be verified', async () => {
    const api = {
      ...interactiveFixtureApi([{ ...stack, secondary_node: failoverTarget.id }]),
      previewFailover: vi.fn().mockRejectedValueOnce(new ApiError('No verified replica', 409)).mockResolvedValueOnce(failoverPoint),
      triggerFailover: vi.fn(),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-triggerFailover', stack.id)
    await flushPromises()
    const panel = wrapper.get('[aria-label="Fail over plex"]')
    expect(panel.get('[role="alert"]').text()).toBe('No verified replica')
    expect(panel.find('form').exists()).toBe(false)
    await panel.findAll('button').find(button => button.text() === 'Refresh recovery point')!.trigger('click')
    await flushPromises()
    expect(panel.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    expect(api.triggerFailover).not.toHaveBeenCalled()
  })
  it.each(['snapshot', 'network'])('offers the next ranked standby when the first fails %s eligibility', async issue => {
    const alternate = { ...failoverTarget, id: 'alternate', name: 'lab-gamma' }
    const compose_file = `services: {}
x-fl-stack:
  nodes:
    lab-alpha: {type: primary}
    lab-gamma: {type: secondary, priority: 2}
    lab-beta: {type: secondary, priority: 1}
`
    const previewFailover = vi.fn()
    if (issue === 'snapshot') previewFailover.mockRejectedValueOnce(new ApiError('No complete replica', 409))
    else previewFailover.mockResolvedValueOnce({ ...failoverPoint, requires_network: true, eligible_network_pool_ids: [] })
    const api = {
      ...interactiveFixtureApi([{ ...stack, secondary_node: failoverTarget.id, compose_file }]),
      listNodes: async () => [node, alternate, failoverTarget],
      previewFailover: previewFailover.mockResolvedValueOnce({ ...failoverPoint, destination_node_id: alternate.id }),
      triggerFailover: vi.fn(),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-triggerFailover', stack.id)
    await flushPromises()
    expect(api.previewFailover.mock.calls).toEqual([[stack.id, failoverTarget.id], [stack.id, alternate.id]])
    expect(wrapper.get('[aria-label="Fail over plex"]').text()).toContain(alternate.name)
    expect(api.triggerFailover).not.toHaveBeenCalled()
  })
  it.each([
    { status: 0, message: 'Connection lost' },
    { status: 409, message: 'the original primary still reports running containers' },
  ])('shows a failover submission error and allows retry after HTTP $status', async ({ status, message }) => {
    const triggerFailover = vi.fn().mockRejectedValueOnce(new ApiError(message, status)).mockResolvedValueOnce({ operation_id: 'recover', status: 'pending' })
    const api = {
      ...interactiveFixtureApi([{ ...stack, secondary_node: failoverTarget.id }]),
      listNodes: async () => [node, failoverTarget],
      previewFailover: vi.fn().mockResolvedValue(failoverPoint),
      triggerFailover,
      getOperation: vi.fn().mockResolvedValue({ state: 'running' }),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-triggerFailover', stack.id)
    await flushPromises()
    const panel = wrapper.get('[aria-label="Fail over plex"]')
    await panel.get('[role="switch"]').trigger('click')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(panel.get('[role="alert"]').text()).toBe(message)
    expect(api.getOperation).not.toHaveBeenCalled()
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(triggerFailover).toHaveBeenCalledTimes(2)
    expect(triggerFailover.mock.calls[1]!.slice(0, 2)).toEqual(triggerFailover.mock.calls[0]!.slice(0, 2))
    const firstKey = triggerFailover.mock.calls[0]![2]
    const retryKey = triggerFailover.mock.calls[1]![2]
    expect(firstKey).toEqual(expect.any(String))
    if (status === 0) expect(retryKey).toBe(firstKey)
    else expect(retryKey).not.toBe(firstKey)
    expect(panel.find('[role="alert"]').exists()).toBe(false)
    expect(panel.get('[role="status"]').text()).toContain('Operation recover')
  })
  it.each([true, false])('follows the move through cutover when the new IP is available (%s)', async addressAvailable => {
    vi.useFakeTimers()
    const destination = { ...node, id: 'node-2', name: 'lab-beta' }
    const pool = { id: 'pool-2', name: 'beta-pool', cidr: '192.168.1.0/24', start_ip: '192.168.1.50', end_ip: '192.168.1.59', node_ids: [destination.id], membership_resolved: true }
    const app = { ...stack, replica: true, compose_file: 'services: { web: { ports: ["8080:80"] } }' }
    const operation: Operation = { operation_id: 'op-1', action: 'move', actor: 'admin', state: 'running', checkpoint: 'seeding', created_at: node.created_at, updated_at: node.updated_at }
    const request = addressAvailable
      ? vi.fn().mockResolvedValue({ stack_ip: '192.168.1.50' })
      : vi.fn().mockRejectedValue(new ApiError('Status unavailable', 503))
    const api = {
      ...interactiveFixtureApi([app]),
      listNodes: async () => [node, destination],
      listNetworkPools: async () => [pool],
      moveStack: vi.fn().mockResolvedValue({ operation_id: 'op-1' }),
      request,
      getOperation: vi.fn()
        .mockResolvedValueOnce(operation)
        .mockResolvedValueOnce({ ...operation, checkpoint: 'reserving-destination' })
        .mockRejectedValueOnce(new ApiError('Peer temporarily unreachable', 503))
        .mockResolvedValueOnce({ ...operation, checkpoint: 'final-sync', error: 'Retrying receive' })
        .mockResolvedValueOnce({ ...operation, state: 'succeeded', checkpoint: 'succeeded' }),
    }
    const wrapper = mount(LiveDashboard, { props: { api }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('[aria-label^="plex (cached) runtime:"]').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Move app…')!.trigger('click')
    await flushPromises()
    const panel = () => wrapper.get('[aria-label="Move plex"]')
    expect(panel().get('#move-destination').findAll('option').map(option => option.text())).toEqual(['Select…', 'lab-beta'])
    expect(panel().get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await panel().get('#move-destination').setValue(destination.id)
    await panel().get('#move-network-pool').setValue(pool.name)
    await panel().get('form').trigger('submit')
    await flushPromises()
    expect(api.moveStack).toHaveBeenCalledWith(stack.id, { destination_node_id: destination.id, network_pool: pool.name }, expect.any(String))
    expect(api.getOperation).toHaveBeenCalledWith('op-1')
    expect(panel().text()).toContain('Replicating while the app runs')
    await vi.advanceTimersByTimeAsync(2000)
    expect(panel().text()).toContain('Reserving resources on the destination host')
    await panel().get('[aria-label="Close detail panel"]').trigger('click')
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('Peer temporarily unreachable')
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('Sending the final changes')
    expect(wrapper.text()).toContain('Retrying receive')
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('plex moved to lab-beta')
    expect(api.request).toHaveBeenCalledWith('/stacks/stack-1/status')
    expect(wrapper.text().includes('New IP address 192.168.1.50')).toBe(addressAvailable)
    expect(wrapper.text()).not.toContain('Status unavailable')
  })
  it('shows a terminal move error without continuing to poll', async () => {
    vi.useFakeTimers()
    const api = {
      ...interactiveFixtureApi([stack]),
      listNodes: async () => [node, { ...node, id: 'node-2' }],
      moveStack: vi.fn().mockResolvedValue({ operation_id: 'op-1' }),
      getOperation: vi.fn().mockResolvedValue({ state: 'failed', error: 'Destination disk full' }),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-move', stack.id)
    await flushPromises()
    const panel = wrapper.get('[aria-label="Move plex"]')
    await panel.get('#move-destination').setValue('node-2')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(panel.get('[role="alert"]').text()).toContain('Destination disk full')
    await vi.advanceTimersByTimeAsync(6000)
    expect(api.getOperation).toHaveBeenCalledOnce()
  })
  it('reuses the move key when the response is lost and the operator retries', async () => {
    const moveStack = vi.fn().mockRejectedValueOnce(new ApiError('Connection lost', 0)).mockResolvedValueOnce({ operation_id: 'op-1' })
    const api = {
      ...interactiveFixtureApi([stack]),
      listNodes: async () => [node, { ...node, id: 'node-2' }, { ...node, id: 'node-3', status: 'offline' as const }],
      moveStack,
      getOperation: vi.fn().mockResolvedValue({ state: 'running', checkpoint: 'stopping-source' }),
    }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-move', stack.id)
    await flushPromises()
    const panel = wrapper.get('[aria-label="Move plex"]')
    expect(panel.get('#move-destination').findAll('option').map(option => option.attributes('value'))).toEqual(['', 'node-2'])
    await panel.get('#move-destination').setValue('node-2')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(panel.get('[role="alert"]').text()).toBe('Connection lost')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(moveStack).toHaveBeenCalledTimes(2)
    expect(moveStack.mock.calls[1]).toEqual(moveStack.mock.calls[0])
    expect(panel.get('[role="status"]').text()).toContain('Stopping the app on the source host')
  })
  it('opens and cancels creation, then creates directly from pasted Compose and refreshes the dashboard', async () => {
    const api = interactiveFixtureApi()
    const create = vi.spyOn(api, 'createStack')
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    async function openCreate() {
      await wrapper.get('button[aria-label="Add app"]').trigger('click')
      await wrapper.get('button[aria-label="Create app"]').trigger('click')
      expect(wrapper.find('.add-app-options').exists()).toBe(false)
    }
    await openCreate()
    wrapper.getComponent(CreateApp).vm.$emit('close')
    await flushPromises()
    expect(wrapper.findComponent(CreateApp).exists()).toBe(false)
    await openCreate()
    const dialog = wrapper.getComponent(CreateApp)
    expect(dialog.find('[aria-label="Node placement"]').exists()).toBe(true)
    const compose_file = 'name: web\nservices: {web: {image: nginx}}\nx-fl-stack: {nodes: {lab-alpha: {type: primary}}}\n'
    await dialog.get('textarea').setValue(compose_file)
    await dialog.get('button.primary').trigger('click')
    await flushPromises()
    expect(create).toHaveBeenCalledWith({ name: 'web', compose_file, deployment: true }, expect.any(String))
    expect(wrapper.findComponent(CreateApp).exists()).toBe(false)
    expect(wrapper.text()).toContain('web')
    wrapper.unmount()
  })
  it('shows appliance updates for a selected host when the API supports them', async () => {
    const api = { ...fixtureApi(), listUpdateReleases: vi.fn().mockResolvedValue([]), getUpdateStatus: vi.fn().mockResolvedValue(null), runUpdateAction: vi.fn() }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    await wrapper.get('[aria-label="Inspect lab-alpha"]').trigger('click')
    await flushPromises()
    expect(api.getUpdateStatus).not.toHaveBeenCalled()
    await wrapper.findAll('[role="tab"]').find(tab => tab.text() === 'Updates')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[aria-label="Appliance updates"]').exists()).toBe(true)
    expect(api.getUpdateStatus).toHaveBeenCalledWith('node-1', 'management')
  })
  it.each([false, true])('shows the development indicator only in dev mode (%s)', async devMode => {
    const api = fixtureApi()
    const health = await api.getRaftHealth()
    api.getRaftHealth = vi.fn().mockResolvedValue({ ...health, dev_mode: devMode })
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(wrapper.text().includes('Development mode')).toBe(devMode)
  })
  it('loads the API and opens host detail with recent logs', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: fixtureApi() } })
    await flushPromises()
    expect(wrapper.text()).toContain('lab-alpha')
    expect(wrapper.findAll('.split-idle .lab-event-row')).toHaveLength(1)
    expect(wrapper.text()).not.toContain('Leader · 1 peers')
    expect(wrapper.text()).not.toContain('quorum healthy')
    await wrapper.get('[aria-label="Inspect lab-alpha"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[aria-label="lab-alpha"]').text()).toContain('alpha.local')
    await wrapper.findAll('[role="tab"]')[3]!.trigger('click')
    expect(wrapper.text()).toContain('Host connected')
    await wrapper.get('[aria-label="Close detail panel"]').trigger('click')
    expect(wrapper.find('[aria-label="lab-alpha"]').exists()).toBe(false)
  })
  it('shows node pool capacity even when the storage metrics series is empty', async () => {
    const fixture = fixtureApi()
    const poolPath = `/storage/pools/${node.id}/${node.zfs_pool}`
    const datasetsPath = `/storage/datasets?node_id=${node.id}`
    const dataset = { name: 'floatlab/plex/data', pool: node.zfs_pool, node_id: node.id, used_bytes: 2 ** 30, avail_bytes: 4 * 2 ** 30, quota_bytes: 5 * 2 ** 30, mountpoint: '/floatlab/plex/data' }
    const request = vi.fn(async (path: string) => {
      if (path === poolPath) return { name: node.zfs_pool, state: 'ONLINE', size_bytes: 32 * 2 ** 30, alloc_bytes: 2 * 2 ** 30, free_bytes: 30 * 2 ** 30 }
      if (path === datasetsPath) return [dataset, { ...dataset, name: 'floatlab/other/data', node_id: 'other-node' }]
      return fixture.request(path)
    })
    const wrapper = mount(LiveDashboard, { props: { api: { ...fixture, request } } })
    await flushPromises()
    await wrapper.get('[aria-label="Inspect lab-alpha"]').trigger('click')
    await wrapper.findAll('[role="tab"]').find(tab => tab.text() === 'Storage')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="tabpanel"]').text()).toContain('32 GiB')
    expect(wrapper.get('[role="tabpanel"]').text()).toContain('2 GiB')
    expect(wrapper.get('[role="tabpanel"]').text()).toContain('30 GiB')
    expect(wrapper.get('[role="tabpanel"]').text()).toContain('ONLINE')
    const rows = wrapper.findAll('details.dataset-row')
    expect(rows).toHaveLength(1)
    expect(rows[0]!.attributes('open')).toBeUndefined()
    expect(rows[0]!.get('summary').text()).toContain('floatlab/plex/data')
    expect(rows[0]!.get('dl').text()).toContain('5 GiB')
    expect(rows[0]!.get('dl').text()).toContain('/floatlab/plex/data')
    expect(request).toHaveBeenCalledWith(datasetsPath)
    expect(request).toHaveBeenCalledWith(poolPath)
  })
  it('keeps the dashboard available when metrics fail', async () => {
    const api = fixtureApi()
    api.getNodeStats = vi.fn().mockRejectedValue(new ApiError('Metrics down', 503))
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('Metrics down')
    expect(wrapper.text()).toContain('lab-alpha')
    expect(wrapper.find('[aria-label="Memory unavailable"]').exists()).toBe(true)
  })
  it('returns to login on unauthorized requests', async () => {
    const api = fixtureApi()
    api.listNodes = vi.fn().mockRejectedValue(new ApiError('Expired', 401))
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(wrapper.emitted('logout')).toHaveLength(1)
  })
  it('refreshes on the interval and cleans up on unmount', async () => {
    vi.useFakeTimers()
    const api = fixtureApi()
    const list = vi.spyOn(api, 'listNodes')
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    await vi.advanceTimersByTimeAsync(30_000)
    expect(list).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(30_000)
    expect(list).toHaveBeenCalledTimes(2)
  })
  it('polls active transfers until completion and stops polling on unmount', async () => {
    vi.useFakeTimers()
    const jobs = vi.fn().mockResolvedValue([{ id: 'sync', dest_node_id: 'node-2', state: 'running' }])
    const api = { ...interactiveFixtureApi([{ ...stack, secondary_node: 'node-2' }]), listReplication: jobs }
    const wrapper = mount(LiveDashboard, { props: { api } })
    await flushPromises()
    expect(wrapper.get('.app-replication .plate-card').attributes('aria-label')).toContain('Syncing')
    expect(wrapper.get('.app-replication [role="progressbar"]').attributes('aria-valuenow')).toBeUndefined()
    jobs.mockResolvedValue([{ id: 'sync', dest_node_id: 'node-2', state: 'complete' }])
    await vi.advanceTimersByTimeAsync(5_000)
    await flushPromises()
    expect(jobs).toHaveBeenCalledTimes(2)
    expect(wrapper.get('.app-replication .plate-card').attributes('aria-label')).toContain('Synced')
    await vi.advanceTimersByTimeAsync(5_000)
    expect(jobs).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(30_000)
    expect(jobs).toHaveBeenCalledTimes(2)
  })
  it('opens app logs in the detail tab instead of the command palette', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: interactiveFixtureApi([stack]) }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('.app-runtime .plate-card').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'View logs')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="tab"][aria-selected="true"]').text()).toBe('Logs')
    expect(wrapper.get('[role="tabpanel"]').text()).toContain('Demo web service ready')
    expect(wrapper.find('#palette-input').exists()).toBe(false)
  })
  it('opens backup configuration directly from its plate for the chosen app', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: interactiveFixtureApi([stack]) }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('[aria-label="Open plex"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-plate-kind=backup] .plate-card').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Configure backups')!.trigger('click')
    await flushPromises()
    expect(wrapper.getComponent(BackupTargets).props('stacks')[0]!.id).toBe(stack.id)
    expect((wrapper.getComponent(BackupTargets).get('select').element as HTMLSelectElement).value).toBe(stack.id)
    expect(wrapper.findComponent(WorkloadDetail).exists()).toBe(false)
  })
  it('disables unsupported protection endpoints and keeps missing data honest', async () => {
    const api = { ...interactiveFixtureApi([stack]), listBackupTargets: vi.fn().mockRejectedValue(new ApiError('Unsupported backend', 404)) }
    const wrapper = mount(LiveDashboard, { props: { api }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('[aria-label="Open plex"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-plate-kind=backup] .plate-card').trigger('click')
    expect(wrapper.get('[data-plate-kind=backup] .plate-card').attributes('aria-label')).toContain('Unavailable')
    expect(wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Configure backups')!.attributes('disabled')).toBeDefined()
  })
  it('runs root replication immediately without sending it to the palette', async () => {
    const request = vi.fn().mockResolvedValue({ state: 'pending' })
    const api = { ...interactiveFixtureApi([{ ...stack, secondary_node: 'node-2' }]), request }
    const wrapper = mount(LiveDashboard, { props: { api }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('.app-replication .plate-card').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Sync now')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('#palette-input').exists()).toBe(false)
    expect(wrapper.find('[aria-labelledby="palette-confirm-title"]').exists()).toBe(false)
    expect(request).toHaveBeenCalledWith('/storage/replication/stack-1/trigger?dest_node_id=node-2', expect.objectContaining({ method: 'POST' }))
  })
  it('opens replication history and identifies the job destination', async () => {
    const api = { ...interactiveFixtureApi([{ ...stack, secondary_node: 'node-2' }]), listNodes: async () => [node, { ...node, id: 'node-2', name: 'Beta' }], listReplication: async () => [{ id: 'job', dataset: 'floatlab/plex/data', dest_node_id: 'node-2', state: 'failed', error: 'Disk full' }] }
    const wrapper = mount(LiveDashboard, { props: { api }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('.app-replication .plate-card').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'View replication history')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('.replication-history').text()).toContain('Beta')
    expect(wrapper.get('.replication-history').text()).toContain('Disk full')
  })

  it.each(['accepted', 'failed'])('plays restart motion only after an %s inline mutation', async outcome => {
    vi.useFakeTimers()
    const request = outcome === 'failed' ? vi.fn().mockRejectedValue(new Error('Restart unavailable')) : vi.fn().mockResolvedValue({ state: 'accepted' })
    const wrapper = mount(LiveDashboard, { props: { api: { ...interactiveFixtureApi([stack]), request } }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('.app-runtime .plate-card').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Restart')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('#palette-input').exists()).toBe(false)
    expect(wrapper.get('.app-runtime .plate-card').classes().includes('water-restart')).toBe(outcome === 'accepted')
    if (outcome === 'failed') expect(wrapper.get('[role="alert"]').text()).toContain('Restart unavailable')
    await vi.advanceTimersByTimeAsync(3200)
    expect(wrapper.get('.app-runtime .plate-card').classes()).not.toContain('water-restart')
  })
  it('preserves a palette draft and runs container actions inline', async () => {
    const stopContainer = vi.fn().mockResolvedValue({})
    const wrapper = mount(LiveDashboard, { props: { api: { ...interactiveFixtureApi([stack]), stopContainer } } })
    await flushPromises()
    await wrapper.get('[aria-label="Open command palette"]').trigger('click')
    await wrapper.get('#palette-input').setValue('info draft')
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-open', stack.id)
    await flushPromises()
    wrapper.getComponent(WorkloadDetail).vm.$emit('command', ['stop', stack.id, 'container-1'])
    await flushPromises()
    expect(stopContainer).toHaveBeenCalledWith(stack.id, 'container-1', expect.any(String))
    expect((wrapper.get('#palette-input').element as HTMLInputElement).value).toBe('info draft')
    expect(wrapper.find('[aria-labelledby="palette-confirm-title"]').exists()).toBe(false)
  })
  it('blocks duplicate clicks while an inline request is pending', async () => {
    let finish!: (value: unknown) => void
    const stopStack = vi.fn().mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mount(LiveDashboard, { props: { api: { ...interactiveFixtureApi([stack]), stopStack } } })
    await flushPromises()
    const action = () => wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-stop', stack.id)
    action(); action(); await flushPromises()
    expect(stopStack).toHaveBeenCalledOnce()
    expect(wrapper.get('.app-runtime .plate-card').attributes('disabled')).toBeDefined()
    finish({}); await flushPromises()
    expect(wrapper.get('.app-runtime .plate-card').attributes('disabled')).toBeUndefined()
  })
  it('reports expired sessions for inline actions', async () => {
    const wrapper = mount(LiveDashboard, { props: { api: { ...interactiveFixtureApi([stack]), stopStack: vi.fn().mockRejectedValue(new ApiError('Expired', 401)) } } })
    await flushPromises()
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-stop', stack.id)
    await flushPromises()
    expect(wrapper.emitted('logout')).toHaveLength(1)
  })
})

it('executes bulk actions using the real command engine and skips ineligible apps', async () => {
  const api = { ...interactiveFixtureApi([stack, { ...stack, id: 'idle', name: 'idle', state: 'Idle' }]), listNodes: async () => [node] }
  const stop = vi.spyOn(api, 'stopStack')
  const start = vi.spyOn(api, 'startStack')
  const wrapper = mount(LiveDashboard, { props: { api } })
  await flushPromises()
  wrapper.getComponent(LabDashboard).vm.$emit('bulk', 'stop', [stack.id, 'idle'])
  await flushPromises()
  expect(stop).toHaveBeenCalledOnce()
  expect(stop).toHaveBeenCalledWith(stack.id, expect.any(String))
  wrapper.getComponent(LabDashboard).vm.$emit('bulk', 'start', [stack.id, 'idle'])
  await flushPromises()
  expect(start).toHaveBeenCalledTimes(2)
})

it('prefills a dropped app migration for review without submitting it', async () => {
  const api = { ...interactiveFixtureApi([stack]), listNodes: async () => [node, failoverTarget], moveStack: vi.fn(), getOperation: vi.fn() }
  const wrapper = mount(LiveDashboard, { props: { api } })
  await flushPromises()
  wrapper.getComponent(LabDashboard).vm.$emit('move', stack.id, failoverTarget.id)
  await flushPromises()
  expect((wrapper.get('#move-destination').element as HTMLSelectElement).value).toBe(failoverTarget.id)
  expect(api.moveStack).not.toHaveBeenCalled()
})

it.each(['delete', 'purge'])('keeps tracking queued %s operations after closing the app', async action => {
  vi.useFakeTimers()
  const api = {
    ...interactiveFixtureApi([stack]),
    deleteStack: vi.fn().mockResolvedValue({ operation_id: 'remove-1', status: 'pending' }),
    getOperation: vi.fn().mockResolvedValueOnce({ state: 'running', checkpoint: 'stopping' })
      .mockRejectedValueOnce(new Error('Busy'))
      .mockResolvedValueOnce(action === 'purge' ? { state: 'failed', error: 'Snapshot in use' } : { state: 'succeeded' }),
  }
  const list = vi.spyOn(api, 'listStacks')
  const wrapper = mount(LiveDashboard, { props: { api } })
  await flushPromises()
  wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-' + action, stack.id)
  await flushPromises()
  await wrapper.get('[aria-label="Confirm app removal"]').trigger('submit')
  await flushPromises()
  expect(api.deleteStack).toHaveBeenCalledWith(stack.id, action === 'purge', expect.any(String))
  expect(api.getOperation).toHaveBeenCalledWith('remove-1')
  expect(wrapper.text()).toContain('Operation remove-1')
  expect(wrapper.findComponent(WorkloadDetail).exists()).toBe(false)
  expect(wrapper.text()).toContain('stopping')
  expect(wrapper.getComponent(LabDashboard).props('apps')[0]!.actionPending).toBe(true)
  await vi.advanceTimersByTimeAsync(2000)
  expect(wrapper.text()).toContain('Busy')
  await vi.advanceTimersByTimeAsync(2000)
  expect(wrapper.text()).toContain(action === 'purge' ? 'Snapshot in use' : 'Termination of plex completed')
  expect(wrapper.getComponent(LabDashboard).props('apps')[0]!.actionPending).toBe(false)
  expect(list).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(2000)
  expect(api.getOperation).toHaveBeenCalledTimes(3)
  await wrapper.findAll('button').find(button => button.text() === 'Dismiss')!.trigger('click')
  expect(wrapper.text()).not.toContain('Operation remove-1')
})

it('reports rejected removal and avoids claiming completion without an operation ID', async () => {
  const api = { ...interactiveFixtureApi([stack]), deleteStack: vi.fn().mockRejectedValueOnce(new Error('In use')).mockResolvedValue(undefined) }
  const wrapper = mount(LiveDashboard, { props: { api } })
  await flushPromises()
  for (const text of ['In use', 'Termination of plex requested']) {
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-delete', stack.id)
    await flushPromises()
    await wrapper.get('[aria-label="Confirm app removal"]').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain(text)
  }
})

it.each(['delete', 'purge'])('allows repeating a dashboard %s request after cancelling', async action => {
  const api = interactiveFixtureApi([stack])
  const remove = vi.spyOn(api, 'deleteStack')
  const wrapper = mount(LiveDashboard, { props: { api } })
  await flushPromises()
  const form = '[aria-label="Confirm app removal"]'
  for (let i = 0; i < 2; i++) {
    wrapper.getComponent(LabDashboard).vm.$emit('action', 'app-' + action, stack.id)
    await flushPromises()
    expect(wrapper.find(form).exists()).toBe(true)
    await wrapper.get(form).findAll('button')[1]!.trigger('click')
    await flushPromises()
    expect(wrapper.find(form).exists()).toBe(false)
  }
  expect(remove).not.toHaveBeenCalled()
})

it('opens hosts and apps from search, restores the overview and clears a selection removed on refresh', async () => {
  const api = interactiveFixtureApi([stack])
  const view = mount(LiveDashboard, { props: { api } })
  await flushPromises()
  await view.get('.palette-inline-trigger').trigger('click')
  await view.get('#palette-input').setValue('ALPHA')
  await flushPromises()
  await view.get('[role=option]').trigger('mousedown')
  expect(view.get('.detail-panel').text()).toContain(node.hostname)
  await view.get('.dashboard-brand').trigger('click')
  expect(view.find('.detail-panel').exists()).toBe(false)
  await view.get('.palette-inline-trigger').trigger('click')
  await view.get('#palette-input').setValue('plex')
  await flushPromises()
  await view.get('#palette-input').trigger('keydown', { key: 'Enter' })
  expect(view.getComponent(WorkloadDetail).props('stack').id).toBe(stack.id)
  await api.deleteStack(stack.id)
  view.getComponent(CommandConsole).vm.$emit('completed')
  await flushPromises()
  expect(view.getComponent(WorkloadDetail).props('stack').state).toBe('Terminated')
  await api.deleteStack(stack.id, true)
  view.getComponent(CommandConsole).vm.$emit('completed')
  await flushPromises()
  expect(view.find('.detail-panel').exists()).toBe(false)
  expect(view.get('.directory-empty').text()).toBe('No apps')
})
