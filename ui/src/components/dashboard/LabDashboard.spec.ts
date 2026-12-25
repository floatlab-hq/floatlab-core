import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { applyTheme } from '../../themes'
import HostDirectory from './HostDirectory.vue'
import AppDirectory from './AppDirectory.vue'
import LabEventLog from './LabEventLog.vue'
import { hosts, apps, events } from '../../dashboard/fixtures'
import LabDashboard from './LabDashboard.vue'
import NodeAppDirectory from './NodeAppDirectory.vue'
import DashboardNavigation from './DashboardNavigation.vue'
import CommandPalette from '../CommandPalette.vue'
import SplitView from '../SplitView.vue'
enableAutoUnmount(afterEach)
const fixture = { hosts, apps, events }
describe('Lab dashboard workspace', () => {
  it('keeps a dedicated command field, event navigation and details alongside the grouped directory', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true, labName: 'My lab', detailOpen: true }, slots: { detail: '<p>Host details</p>', 'footer-actions': '<button>Refresh</button>', command: '<input aria-label="Command" />' } })
    await wrapper.get('.view-switch').trigger('click')
    expect(wrapper.get('h1').text()).toBe('My lab')
    expect(wrapper.get('.dashboard-command-container input').attributes('aria-label')).toBe('Command')
    expect(wrapper.getComponent(NodeAppDirectory).props('managed')).toBe(true)
    wrapper.getComponent(NodeAppDirectory).vm.$emit('action', 'app-stop', 'postgres')
    wrapper.getComponent(DashboardNavigation).vm.$emit('manage', 'network')
    expect(wrapper.emitted('action')).toEqual([['app-stop', 'postgres'], ['network']])
    expect(wrapper.find('.dashboard-events-space').exists()).toBe(false)
    expect(wrapper.get('.split-detail').text()).toContain('Host details')
    expect(wrapper.get('.dashboard-footer').text()).toContain('Refresh')
    wrapper.getComponent(SplitView).vm.$emit('closed')
    expect(wrapper.emitted('closed')).toHaveLength(1)
    await wrapper.get('.table-actions button').trigger('click')
    expect(wrapper.findComponent(NodeAppDirectory).exists()).toBe(false)
    expect(wrapper.getComponent(AppDirectory).props('compact')).toBe(true)
    expect(wrapper.get('.split-detail').text()).toContain('Host details')
  })
  it('opens the app chooser from the sidebar while live hosts are loading', async () => {
    const wrapper = mount(LabDashboard, { props: { hosts: [], apps: [], events: [], live: true, loading: true } })
    const add = wrapper.get('button[aria-label="Add app"]')
    expect(add.attributes('disabled')).toBeUndefined()
    await add.trigger('click')
    expect(wrapper.emitted('action')).toEqual([['choose-app']])
    await wrapper.setProps({ live: false })
    await add.trigger('click')
    expect(wrapper.emitted('action')).toEqual([['choose-app'], ['add-app']])
  })
})

describe('Lab dashboard', () => {
  it('uses the same composition for live data while hiding unwired controls', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true, labName: 'My lab', detailOpen: true }, slots: { detail: '<p>Host details</p>', 'footer-actions': '<button>Refresh</button>' } })
    expect(wrapper.get('h1').text()).toBe('Hosts')
    expect(wrapper.find('.dashboard-quorum').exists()).toBe(false)
    expect(wrapper.find('[aria-label="Filter apps"]').exists()).toBe(false)
    expect(wrapper.find('[aria-label="Choose app columns"]').exists()).toBe(false)
    expect(wrapper.find('.dashboard-filter-note').exists()).toBe(false)
    expect(wrapper.find('.event-action').exists()).toBe(false)
    expect(wrapper.getComponent(AppDirectory).props('managed')).toBe(true)
    expect(wrapper.get('.split-detail').text()).toContain('Host details')
    expect(wrapper.get('.dashboard-footer').text()).toContain('Refresh')
    await wrapper.findAll('button').find(button => button.text() === 'App library')!.trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['install-app'])
    await wrapper.get('.dashboard-command').trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['command'])
    wrapper.getComponent(SplitView).vm.$emit('closed')
    expect(wrapper.emitted('closed')).toHaveLength(1)
  })
  it('keeps the directory selected while switching between the lab summary and details', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true, apps: [{ ...apps[0]!, state: 'Failed' }] }, slots: { detail: 'Details' } })
    expect(wrapper.get('.summary').text()).toContain('1 / 3 hosts online')
    expect(wrapper.get('.summary').text()).toContain('0 / 1 apps running')
    expect(wrapper.get('.attention').text()).toBe('1 needs attention')
    await wrapper.get('button.resources').trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['host-inspect', hosts[0]!.id])
    await wrapper.get('.activity-heading button').trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['events'])
    await wrapper.setProps({ detailOpen: true, selectedHost: hosts[0]!.id })
    expect(wrapper.find('.summary').exists()).toBe(false)
    await wrapper.get('.app-row').trigger('keydown', { key: 'Escape' })
    expect(wrapper.emitted('action')).toContainEqual(['overview'])
    expect(wrapper.get('[aria-current]').text()).toContain(hosts[0]!.name)
    await wrapper.setProps({ selectedHost: '', selectedApp: apps[0]!.id })
    expect(wrapper.findAll('[aria-current]')).toHaveLength(1)
    expect(wrapper.get('[aria-current]').text()).toContain(apps[0]!.name)
    wrapper.unmount()
  })

  it('switches Omarchy themes from the overview footer', async () => {
    applyTheme('everfloat')
    const wrapper = mount(LabDashboard, { props: fixture, global: { stubs: { Teleport: true } } })
    expect(wrapper.get('.theme').text()).toBe('Everfloat')
    await wrapper.get('.theme').trigger('click')
    await wrapper.findAll('[role=menuitem]').find(button => button.text() === 'Nord')!.trigger('click')
    expect(wrapper.get('.theme').text()).toBe('Nord')
    expect(document.documentElement.dataset.theme).toBe('nord')
    wrapper.unmount()
    applyTheme('everfloat')
  })

  it('uses proper heading levels, composes the patterns, and exposes filters', async () => {
    const wrapper = mount(LabDashboard, { props: fixture })
    expect(wrapper.get('h1').text()).toBe('Cavs lab')
    expect(wrapper.get('h2').text()).toBe('Apps')
    expect(wrapper.getComponent(HostDirectory).props('hosts')).toEqual(hosts)
    expect(wrapper.getComponent(AppDirectory).props('apps')).toEqual(apps)
    expect(wrapper.getComponent(LabEventLog).props('events')).toEqual(events)
    expect(wrapper.get('.dashboard-filter-note').text()).toContain('3 filters applied')
    await wrapper.get('.dashboard-filter-note button').trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['clear-filters'])
    await wrapper.setProps({ filterCount: 0 })
    expect(wrapper.find('.dashboard-filter-note').exists()).toBe(false)
  })
  it('opens and closes the existing command palette', async () => {
    const wrapper = mount(LabDashboard, { props: fixture })
    await wrapper.get('.dashboard-command').trigger('click')
    expect(wrapper.getComponent(CommandPalette).props('open')).toBe(true)
    expect(wrapper.get('dialog').attributes('open')).toBeDefined()
    wrapper.getComponent(CommandPalette).vm.$emit('select', 'add-host')
    wrapper.getComponent(CommandPalette).vm.$emit('close')
    await wrapper.vm.$nextTick()
    expect(wrapper.emitted('action')).toContainEqual(['add-host'])
    expect(wrapper.getComponent(CommandPalette).props('open')).toBe(false)
  })

  it('forwards actions from its child patterns', async () => {
    const wrapper = mount(LabDashboard, { props: fixture })
    wrapper.getComponent(DashboardNavigation).vm.$emit('events')
    wrapper.getComponent(DashboardNavigation).vm.$emit('settings')
    wrapper.getComponent(LabEventLog).vm.$emit('select', 'backup')
    const host = wrapper.getComponent(HostDirectory)
    host.vm.$emit('tools', 'node-01')
    host.vm.$emit('inspect', 'node-02')
    host.vm.$emit('connect', 'node-01', 'network')
    const app = wrapper.getComponent(AppDirectory)
    app.vm.$emit('open', 'postgres')
    app.vm.$emit('command', 'postgres', 'stop')
    await wrapper.get('[aria-label="Filter apps"]').trigger('click')
    const buttons = wrapper.findAll('.section-action')
    await buttons[0]!.trigger('click')
    await buttons[1]!.trigger('click')
    wrapper.getComponent(DashboardNavigation).vm.$emit('nodeKey')
    wrapper.getComponent(DashboardNavigation).vm.$emit('logout')
    expect(wrapper.emitted('action')).toEqual([
      ['events'], ['settings'], ['event', 'backup'], ['host-tools', 'node-01'], ['host-inspect', 'node-02'],
      ['host-network', 'node-01'],
      ['app-open', 'postgres'], ['app-stop', 'postgres'], ['filters'],
      ['add-host'], ['add-app'], ['node-key'], ['logout'],
    ])
  })
})
