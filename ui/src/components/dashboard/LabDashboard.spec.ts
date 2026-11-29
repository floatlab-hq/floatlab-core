import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { hosts, apps, events } from '../../dashboard/fixtures'
import LabDashboard from './LabDashboard.vue'
import DashboardNavigation from './DashboardNavigation.vue'
import HostDirectory from './HostDirectory.vue'
import AppDirectory from './AppDirectory.vue'
import LabEventLog from './LabEventLog.vue'
import CommandPalette from '../CommandPalette.vue'
import SplitView from '../SplitView.vue'

const fixture = { hosts, apps, events }

describe('Lab dashboard', () => {
  it('uses the same composition for live data while hiding unwired controls', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true, labName: 'My lab', detailOpen: true }, slots: { detail: '<p>Host details</p>', 'footer-actions': '<button>Refresh</button>' } })
    expect(wrapper.get('h1').text()).toBe('Nodes')
    expect(wrapper.find('.dashboard-quorum').exists()).toBe(false)
    expect(wrapper.find('[aria-label="Filter apps"]').exists()).toBe(false)
    expect(wrapper.find('[aria-label="Choose app columns"]').exists()).toBe(false)
    expect(wrapper.find('.dashboard-filter-note').exists()).toBe(false)
    expect(wrapper.find('.event-action').exists()).toBe(false)
    expect(wrapper.getComponent(AppDirectory).props('managed')).toBe(true)
    expect(wrapper.get('.split-detail').text()).toContain('Host details')
    expect(wrapper.get('.dashboard-footer').text()).toContain('Refresh')
    await wrapper.get('.dashboard-command').trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['command'])
    wrapper.getComponent(SplitView).vm.$emit('closed')
    expect(wrapper.emitted('closed')).toHaveLength(1)
  })
  it('offers catalog installation alongside manual creation when available', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true } })
    expect(wrapper.findAll('button').some(button => button.text() === 'Install app')).toBe(false)
    await wrapper.setProps({ catalogAvailable: true })
    await wrapper.findAll('button').find(button => button.text() === 'Install app')!.trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['install-app'])
    expect(wrapper.findAll('button').some(button => button.text() === 'Add app')).toBe(true)
  })

  it('uses proper heading levels, composes the patterns, and exposes filters', async () => {
    const wrapper = mount(LabDashboard, { props: fixture })
    expect(wrapper.get('h1').text()).toBe('Nodes')
    expect(wrapper.get('h2').text()).toBe('Container Apps')
    expect(wrapper.getComponent(HostDirectory).props('hosts')).toEqual(hosts)
    expect(wrapper.getComponent(AppDirectory).props('apps')).toEqual(apps)
    expect(wrapper.getComponent(LabEventLog).props('events')).toEqual(events)
    expect(wrapper.get('.dashboard-filter-note').text()).toContain('3 filters applied')
    await wrapper.get('.dashboard-filter-note button').trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['clear-filters'])
    await wrapper.setProps({ filterCount: 0 })
    expect(wrapper.find('.dashboard-filter-note').exists()).toBe(false)
  })

  it('opens, selects, and closes the existing command palette', async () => {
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
    const buttons = wrapper.findAll('.dashboard-section-heading button')
    await buttons[0]!.trigger('click')
    await buttons[2]!.trigger('click')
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
