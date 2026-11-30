import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { hosts, apps, events } from '../../dashboard/fixtures'
import LabDashboard from './LabDashboard.vue'
import NodeAppDirectory from './NodeAppDirectory.vue'
import DashboardNavigation from './DashboardNavigation.vue'
import CommandPalette from '../CommandPalette.vue'
import SplitView from '../SplitView.vue'
enableAutoUnmount(afterEach)
const fixture = { hosts, apps, events }
describe('Lab dashboard workspace', () => {
  it('offers catalog installation alongside manual creation when available', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true } })
    expect(wrapper.findAll('button').some(button => button.text() === 'Install app')).toBe(false)
    await wrapper.setProps({ catalogAvailable: true })
    await wrapper.findAll('button').find(button => button.text() === 'Install app')!.trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['install-app'])
    expect(wrapper.findAll('button').some(button => button.text() === 'App')).toBe(true)
  })


  it('keeps a dedicated command field, event navigation and details alongside the grouped directory', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true, labName: 'My lab', detailOpen: true }, slots: { detail: '<p>Host details</p>', 'footer-actions': '<button>Refresh</button>', command: '<input aria-label="Command" />' } })
    expect(wrapper.get('h1').text()).toBe('My lab')
    expect(wrapper.get('.dashboard-command-container input').attributes('aria-label')).toBe('Command')
    expect(wrapper.getComponent(NodeAppDirectory).props('managed')).toBe(true)
    expect(wrapper.find('.dashboard-events-space').exists()).toBe(false)
    expect(wrapper.get('.split-detail').text()).toContain('Host details')
    expect(wrapper.get('.dashboard-footer').text()).toContain('Refresh')
    wrapper.getComponent(SplitView).vm.$emit('closed')
    expect(wrapper.emitted('closed')).toHaveLength(1)
  })
  it('disables creation while live hosts are unavailable', async () => {
    const wrapper = mount(LabDashboard, { props: { hosts: [], apps: [], events: [], live: true } })
    expect(wrapper.get('.add-app').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ hosts, loading: true })
    expect(wrapper.get('.add-app').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ loading: false })
    expect(wrapper.get('.add-app').attributes('disabled')).toBeUndefined()
    await wrapper.get('.add-app').trigger('click')
    expect(wrapper.emitted('action')).toContainEqual(['add-app'])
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
  it('forwards navigation, workload and event actions without changing their contracts', async () => {
    const wrapper = mount(LabDashboard, { props: { ...fixture, live: true } })
    const navigation = wrapper.getComponent(DashboardNavigation)
    for (const event of ['command', 'events', 'settings', 'nodeKey', 'logout']) navigation.vm.$emit(event)
    wrapper.getComponent(NodeAppDirectory).vm.$emit('action', 'app-stop', 'postgres')
    expect(wrapper.emitted('action')).toEqual([['command'], ['events'], ['settings'], ['node-key'], ['logout'], ['app-stop', 'postgres']])
  })
})
