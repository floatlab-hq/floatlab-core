import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import NodeAppDirectory from './NodeAppDirectory.vue'
import { designApps, designHosts } from '../../dashboard/node-dashboard-fixtures'
enableAutoUnmount(afterEach)
const props = { hosts: designHosts, apps: designApps }
describe('Node app directory', () => {
  it('groups hosted apps and replica copies under their destinations and forwards actions', async () => {
    const wrapper = mount(NodeAppDirectory, { props })
    const first = wrapper.findAll('.node-group')[0]!
    expect(first.findAll('.app-row:not(.readonly)')).toHaveLength(4)
    expect(wrapper.findAll('.node-group')).toHaveLength(4)
    await first.get('[aria-label="Inspect cavs-main-styled"]').trigger('click')
    await first.get('[aria-label="Open grafana"]').trigger('click')
    await wrapper.get('.add-host').trigger('click')
    expect(wrapper.emitted('action')).toEqual([['host-inspect', 'design-node-0'], ['app-open', 'grafana'], ['add-host']])
    expect(wrapper.findAll('.replica-group')[2]!.text()).toContain('grafana')
  })
  it('filters by name, address, host and state without changing source data', async () => {
    const wrapper = mount(NodeAppDirectory, { props })
    await wrapper.get('[aria-label="Filter apps"]').trigger('click')
    const input = wrapper.get('input')
    for (const query of ['grafana', '10.42.1.20', 'cavs-main-styled', 'Stopped']) {
      await input.setValue(query)
      expect(wrapper.findAll('.node-group').length).toBeGreaterThan(0)
    }
    await input.setValue('absent')
    expect(wrapper.text()).toContain('No apps match this filter')
    await wrapper.get('.filter-bar button').trigger('click')
    expect(wrapper.findAll('.node-group')).toHaveLength(4)
    expect(designApps).toHaveLength(14)
  })
  it('lets users hide and restore metric columns', async () => {
    const wrapper = mount(NodeAppDirectory, { props, attachTo: document.body })
    const button = wrapper.findAll('button').find(button => button.text() === 'Columns ▾')!
    await button.trigger('click')
    const hide = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find(button => button.textContent === 'Hide CPU')!
    hide.click(); await wrapper.vm.$nextTick()
    expect(wrapper.text()).not.toContain('Hide CPU')
    expect(wrapper.findAll('.host-metric')).toHaveLength(12)
    await button.trigger('click')
    const show = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find(button => button.textContent === 'Show CPU')!
    show.click(); await wrapper.vm.$nextTick()
    expect(wrapper.findAll('.host-metric')).toHaveLength(16)
  })
  it('labels missing hosts and data honestly, including loading and empty states', async () => {
    const wrapper = mount(NodeAppDirectory, { props: { hosts: [], apps: [] } })
    expect(wrapper.text()).toContain('No registered hosts')
    await wrapper.setProps({ loading: true })
    expect(wrapper.text()).toContain('Loading hosts')
    await wrapper.setProps({ apps: [designApps[0]!] })
    expect(wrapper.text()).toContain('Host unavailable')
    expect(wrapper.find('.host-inspect').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('Unavailable')
    await wrapper.setProps({ hosts: [{ ...designHosts[0]!, health: 'degraded', cpu: '—', memory: undefined, disk: undefined, networkRate: undefined }] })
    expect(wrapper.text()).toContain('Degraded')
    expect(wrapper.get('.host-metric').text()).toBe('—')
  })
})

it('selects apps across hosts and emits only eligible bulk actions without opening details', async () => {
  const wrapper = mount(NodeAppDirectory, { props, global: { stubs: { Teleport: true } } })
  await wrapper.get('[aria-label="Select grafana"]').setValue(true)
  await wrapper.get('[aria-label="Select prometheus"]').setValue(true)
  expect(wrapper.get('[aria-label="Selected apps"]').text()).toContain('2 apps selected')
  const buttons = wrapper.findAll('.selection-toast button')
  await buttons.find(button => button.text().startsWith('Start'))!.trigger('click')
  await buttons.find(button => button.text().startsWith('Stop'))!.trigger('click')
  await buttons.find(button => button.text().startsWith('Restart'))!.trigger('click')
  expect(wrapper.emitted('bulk')).toEqual([['start', ['grafana']], ['stop', ['prometheus']], ['restartStack', ['prometheus']]])
  expect(wrapper.emitted('action')).toBeUndefined()
  await wrapper.get('[aria-label="Clear selection"]').setValue(false)
  expect(wrapper.find('.selection-toast').exists()).toBe(false)
})

it('selects a rectangular numeric range and aggregates each unit separately', async () => {
  const wrapper = mount(NodeAppDirectory, { props: { ...props, apps: [
    { ...designApps[0]!, metrics: { cpu: 10, memory: 20 } },
    { ...designApps[1]!, metrics: { cpu: 30, memory: 40 } },
  ] }, global: { stubs: { Teleport: true } } })
  await wrapper.get('[data-cell-app="grafana"][data-numeric-cell="cpu"]').trigger('pointerdown')
  await wrapper.get('[data-cell-app="prometheus"][data-numeric-cell="memory"]').trigger('pointerover')
  window.dispatchEvent(new Event('pointerup'))
  expect(wrapper.findAll('.cell-selected')).toHaveLength(4)
  expect(wrapper.get('.selection-toast').text()).toContain('4 cells selected')
  expect(wrapper.findAll('.cell-summary').map(summary => summary.text())).toEqual([
    'CPU (2)Sum 40%Average 20%Min 10%Max 30%', 'Mem (2)Sum 60%Average 30%Min 20%Max 40%',
  ])
  expect(wrapper.emitted('action')).toBeUndefined()
  await wrapper.get('[data-cell-app="grafana"][data-numeric-cell="disk"]').trigger('pointerover')
  expect(wrapper.findAll('.cell-selected')).toHaveLength(4)
  await wrapper.get('[aria-label="Open grafana"]').trigger('click')
  expect(wrapper.find('.selection-toast').exists()).toBe(false)
  expect(wrapper.emitted('action')).toEqual([['app-open', 'grafana']])
})

it('ignores missing metric values and clears cell selections when selecting an app or pressing Escape', async () => {
  const wrapper = mount(NodeAppDirectory, { props: { ...props, apps: [{ ...designApps[0]!, metrics: undefined }] }, global: { stubs: { Teleport: true } } })
  await wrapper.get('[data-numeric-cell="cpu"]').trigger('pointerdown')
  expect(wrapper.get('.selection-toast').text()).toContain('No numeric values')
  await wrapper.get('[aria-label="Select grafana"]').setValue(true)
  expect(wrapper.get('.selection-toast').text()).toContain('1 apps selected')
  expect(wrapper.findAll('.cell-selected')).toHaveLength(0)
  await wrapper.get('.node-app-directory').trigger('keydown', { key: 'Escape' })
  expect(wrapper.find('.selection-toast').exists()).toBe(false)
})

it('only accepts app drops on a different ready host, then clears the drag state', async () => {
  const wrapper = mount(NodeAppDirectory, { props: { ...props, hosts: designHosts.map((host, index) => index === 2 ? { ...host, health: 'stopped' as const } : host) }, attachTo: document.body })
  const groups = wrapper.findAll('.node-group')
  const handle = wrapper.get('[aria-label="Drag prometheus to another node"]')
  const move = async (index: number) => {
    handle.element.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, button: 0 }))
    groups[index]!.element.dispatchEvent(new MouseEvent('pointermove', { bubbles: true, clientX: 10, clientY: 10 }))
    await wrapper.vm.$nextTick()
  }
  await move(0)
  window.dispatchEvent(new Event('pointerup'))
  expect(wrapper.emitted('move')).toBeUndefined()
  await move(2)
  window.dispatchEvent(new Event('pointerup'))
  expect(wrapper.emitted('move')).toBeUndefined()
  await move(1)
  expect(groups[1]!.classes()).toContain('drop-target')
  window.dispatchEvent(new Event('pointerup'))
  await wrapper.vm.$nextTick()
  expect(wrapper.emitted('move')).toEqual([['prometheus', designHosts[1]!.id]])
  expect(groups[1]!.classes()).not.toContain('drop-target')
  await move(1)
  window.dispatchEvent(new Event('pointercancel'))
  expect(wrapper.emitted('move')).toHaveLength(1)
})

it('flows replicas straight into their rows without repeated headings', () => {
  const wrapper = mount(NodeAppDirectory, { props })
  expect(wrapper.get('.replica-group').find('.app-columns').exists()).toBe(false)
})

it('uses one shared sortable heading and sorts each node consistently', async () => {
  const wrapper = mount(NodeAppDirectory, { props })
  expect(wrapper.findAll('.app-columns')).toHaveLength(1)
  expect(wrapper.findAll('[role="columnheader"]').map(header => header.text())).toEqual(['App', 'Status', 'IP / Ports', 'HA', 'CPU', 'Mem', 'Disk', 'Net'])
  await wrapper.get('[aria-label="Sort by CPU"]').trigger('click')
  expect(wrapper.get('.node-group').findAll('.app-row:not(.readonly) .app-open').map(button => button.text())).toEqual(['vaultwarden', 'traefik', 'grafana', 'prometheus'])
  await wrapper.get('[aria-label="Sort by CPU"]').trigger('click')
  expect(wrapper.get('.node-group').findAll('.app-row:not(.readonly) .app-open').map(button => button.text())).toEqual(['prometheus', 'grafana', 'traefik', 'vaultwarden'])
})

it('switches to the flat app list without inventing a host or allowing migration to it', async () => {
  const wrapper = mount(NodeAppDirectory, { props, global: { stubs: { Teleport: true } } })
  await wrapper.findAll('button').find(button => button.text() === 'Grouped by Node ▾')!.trigger('click')
  await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'All apps')!.trigger('click')
  expect(wrapper.findAll('.node-group')).toHaveLength(1)
  expect(wrapper.find('.node-header').exists()).toBe(false)
  expect(wrapper.findAll('.app-row')).toHaveLength(14)
  expect(wrapper.find('.replica-group').exists()).toBe(false)
})

it('exposes upstream ZFS storage as an optional selectable and sortable column', async () => {
  const wrapper = mount(NodeAppDirectory, { props: { hosts: designHosts, apps: [{ ...designApps[0]!, storageUsedBytes: 2 ** 30 }] }, global: { stubs: { Teleport: true } } })
  expect(wrapper.find('.app-storage').exists()).toBe(false)
  await wrapper.findAll('button').find(button => button.text() === 'Columns ▾')!.trigger('click')
  await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Show Storage')!.trigger('click')
  expect(wrapper.get('.app-storage').text()).toBe('1 GiB used')
  await wrapper.get('.app-storage').trigger('pointerdown')
  expect(wrapper.get('.selection-toast').text()).toContain('Storage (1)Sum 1 GiBAverage 1 GiB')
})
