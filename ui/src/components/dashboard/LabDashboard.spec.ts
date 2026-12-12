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
  it('opens the app chooser from a single header action while live hosts are loading', async () => {
    const wrapper = mount(LabDashboard, { props: { hosts: [], apps: [], events: [], live: true, loading: true } })
    const add = wrapper.get('button[aria-label="Add app"]')
    expect(add.attributes('disabled')).toBeUndefined()
    expect(wrapper.findAll('.dashboard-heading-area > button').map(button => button.text())).toEqual(['App'])
    expect(wrapper.getComponent(NodeAppDirectory).props('loading')).toBe(true)
    await add.trigger('click')
    expect(wrapper.emitted('action')).toEqual([['choose-app']])
    await wrapper.setProps({ live: false })
    await add.trigger('click')
    expect(wrapper.emitted('action')).toEqual([['choose-app'], ['add-app']])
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
    navigation.vm.$emit('manage', 'network')
    for (const event of ['command', 'events', 'settings', 'notifications', 'nodeKey', 'logout']) navigation.vm.$emit(event)
    wrapper.getComponent(NodeAppDirectory).vm.$emit('action', 'app-stop', 'postgres')
    expect(wrapper.emitted('action')).toEqual([['network'], ['command'], ['events'], ['settings'], ['notifications'], ['node-key'], ['logout'], ['app-stop', 'postgres']])
  })
})
