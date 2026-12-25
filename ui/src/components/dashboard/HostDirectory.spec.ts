import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { hosts } from '../../dashboard/fixtures'
import HostDirectory from './HostDirectory.vue'
import UiNodePlate from './UiNodePlate.vue'
import ResourceTrack from '../ResourceTrack.vue'

describe('Host directory', () => {
  it('composes identity, health, and telemetry across all host states', () => {
    const wrapper = mount(HostDirectory, { props: { hosts } })
    expect(wrapper.findAllComponents(UiNodePlate)).toHaveLength(3)
    expect(wrapper.findAll('[role="columnheader"]').map(cell => cell.text())).toEqual(['Node', 'State', 'CPU', 'Memory', 'Disk', 'HA', 'Role', ''])
    expect(wrapper.findAllComponents(ResourceTrack).length).toBeGreaterThan(0)
    expect(wrapper.findAll('.host-row')).toHaveLength(3)
    expect(wrapper.get('.host-row.stopped .host-state').text()).toBe('Offline')
    expect(wrapper.text()).toContain('7 standby')
  })
  it('emits host-specific actions', async () => {
    const primary = { ...hosts[0]!, network: 'eth0' }
    const wrapper = mount(HostDirectory, { props: { hosts: [primary] }, global: { stubs: { Teleport: true } } })
    const actions = wrapper.get('[aria-label="Actions for node-01"]')
    for (const label of ['Node details', primary.network, primary.address]) {
      await actions.trigger('click')
      await wrapper.findAll('[role="menuitem"]').find(button => button.text() === label)!.trigger('click')
    }
    expect(wrapper.emitted('tools')).toEqual([['node-01']])
    expect(wrapper.emitted('inspect')).toBeUndefined()
    expect(wrapper.emitted('connect')).toEqual([['node-01', 'network'], ['node-01', 'host']])
  })
  it('opens details from row cells and keyboard without duplicating nested actions', async () => {
    const wrapper = mount(HostDirectory, { props: { hosts } })
    const row = wrapper.get('.host-row')
    expect(row.attributes('tabindex')).toBe('0')
    await row.findAll('[role="cell"]')[1]!.trigger('click')
    await row.trigger('keydown', { key: 'Enter' })
    await row.trigger('keydown', { key: ' ' })
    expect(wrapper.emitted('inspect')).toEqual([['node-01'], ['node-01'], ['node-01']])
    await row.get('[aria-label="Actions for node-01"]').trigger('click')
    expect(wrapper.emitted('tools')).toBeUndefined()
    expect(wrapper.emitted('inspect')).toHaveLength(3)
  })

})

it('renders selectable hosts with app counts and available meters', async () => {
  const view = mount(HostDirectory, { props: { compact: true, hosts: [hosts[0]!, { ...hosts[1]!, disk: undefined }], selectedId: hosts[0]!.id } })
  expect(view.get('[aria-current]').text()).toContain('node-01')
  expect(view.get('[aria-label="3 apps"]').text()).toBe('3')
  expect(view.findAll('.resource-track')).toHaveLength(3)
  expect(view.get('[aria-label="Disk unavailable"]').text()).toContain('—')
  await view.get('[aria-label="Inspect node-02"]').trigger('click')
  expect(view.emitted('inspect')).toEqual([['node-02']])
})
