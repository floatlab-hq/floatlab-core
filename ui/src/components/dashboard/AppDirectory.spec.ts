import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { apps } from '../../dashboard/fixtures'
import AppDirectory from './AppDirectory.vue'
import AppPlateActions from './AppPlateActions.vue'

enableAutoUnmount(afterEach)
describe('App directory', () => {
  it('shows app state, network, host, protection, and storage in one row', () => {
    const wrapper = mount(AppDirectory, { props: { apps: [{ ...apps[0]!, ports: ['5432'], dataset: 'floatlab/postgres', storageUsedBytes: 2 ** 30 }] } })
    expect(wrapper.findAll('[role="columnheader"]').map(cell => cell.text())).toEqual(['App', 'State', 'Address', 'Host node', 'Replication', 'Backup', 'Storage', ''])
    expect(wrapper.findAllComponents(AppPlateActions)).toHaveLength(3)
    expect(wrapper.get('.app-address').text()).toBe('172.16.23.13')
    expect(wrapper.get('.port-chip').text()).toBe('5432')
    expect(wrapper.get('.app-host').text()).toBe(apps[0]!.host)
    expect(wrapper.get('.app-storage').text()).toBe('1 GiB used')
    expect(wrapper.get('.app-storage').attributes('title')).toBe('floatlab/postgres')
    expect(wrapper.find('.app-runtime .plate-host').exists()).toBe(false)
    expect(wrapper.find('.app-tools').exists()).toBe(true)
  })
  it('shows a direction arrow only on the sorted header', async () => {
    const wrapper = mount(AppDirectory, { props: { apps } })
    expect(wrapper.findAll('.column-sort svg')).toHaveLength(1)
    expect(wrapper.get('[aria-label="Sort by App"] svg').classes()).toContain('tabler-icon-arrow-up')
    await wrapper.get('[aria-label="Sort by Address"]').trigger('click')
    expect(wrapper.find('[aria-label="Sort by App"] svg').exists()).toBe(false)
    expect(wrapper.findAll('.column-sort svg')).toHaveLength(1)
    expect(wrapper.get('[aria-label="Sort by Address"] svg').classes()).toContain('tabler-icon-arrow-up')
    await wrapper.get('[aria-label="Sort by Address"]').trigger('click')
    expect(wrapper.get('[aria-label="Sort by Address"] svg').classes()).toContain('tabler-icon-arrow-down')
  })
  it('opens details from the row, name, and keyboard without activating nested controls', async () => {
    const wrapper = mount(AppDirectory, { props: { apps: [apps[0]!] }, global: { stubs: { Teleport: true } } })
    const row = wrapper.get('.app-row')
    await row.get('.app-identity').trigger('click')
    await row.trigger('keydown', { key: 'Enter' })
    await row.trigger('keydown', { key: ' ' })
    await row.get('.app-open').trigger('click')
    expect(wrapper.emitted('open')).toEqual(Array.from({ length: 4 }, () => ['postgres']))
    expect(row.attributes('aria-selected')).toBe('true')
    await row.get('[data-plate-kind="runtime"] button').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'Stop')!.trigger('click')
    expect(wrapper.emitted('command')).toEqual([['postgres', 'stop']])
    expect(wrapper.emitted('open')).toHaveLength(4)
  })
  it('opens row actions without selecting the row', async () => {
    const wrapper = mount(AppDirectory, { props: { apps: [apps[0]!] }, global: { stubs: { Teleport: true } } })
    await wrapper.get('.app-tools').trigger('click')
    expect(wrapper.emitted('open')).toBeUndefined()
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'View logs')!.trigger('click')
    expect(wrapper.emitted('command')).toEqual([['postgres', 'logs']])
    await wrapper.get('.app-tools').trigger('click')
    await wrapper.findAll('[role="menuitem"]').find(button => button.text() === 'App details')!.trigger('click')
    expect(wrapper.emitted('open')).toEqual([['postgres']])
  })
  it('keeps read-only rows and plates inactive', async () => {
    const wrapper = mount(AppDirectory, { props: { apps, readonly: true } })
    expect(wrapper.get('.app-row').attributes('tabindex')).toBeUndefined()
    expect(wrapper.find('.app-open').exists()).toBe(false)
    expect(wrapper.findAll('.plate-card').every(plate => plate.attributes('disabled') !== undefined)).toBe(true)
    await wrapper.get('.app-row').trigger('click')
    await wrapper.get('.app-row').trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('open')).toBeUndefined()
  })
  it('handles empty live data and filtered results', () => {
    const missing = mount(AppDirectory, { props: { apps: [{ ...apps[0]!, address: '', ports: [] }] } })
    expect(missing.get('.app-address').text()).toBe('—')
    expect(missing.find('.app-ports').exists()).toBe(false)
    expect(missing.get('.app-storage').text()).toBe('—')
    expect(mount(AppDirectory, { props: { apps: [], managed: true } }).text()).toContain('No apps')
    expect(mount(AppDirectory, { props: { apps: [] } }).text()).toContain('No apps match these filters.')
  })
  it('sorts each column in both directions without mutating data or opening a row', async () => {
    const data = [
      { ...apps[0]!, id: 'z', name: 'Zulu', state: 'Running' as const, replication: { label: 'Synced' }, backups: { label: 'Scheduled' } },
      { ...apps[0]!, id: 'a', name: 'Alpha', state: 'Failed' as const, replication: { label: 'Failed' }, backups: { label: 'Failed' } },
    ]
    const wrapper = mount(AppDirectory, { props: { apps: data } })
    const names = () => wrapper.findAll('.app-open').map(button => button.text())
    expect(names()).toEqual(['Alpha', 'Zulu'])
    for (const column of ['App', 'State', 'Replication', 'Backup']) {
      const button = wrapper.get(`[aria-label="Sort by ${column}"]`)
      if (column !== 'App') await button.trigger('click')
      expect(names()).toEqual(['Alpha', 'Zulu'])
      expect(button.element.parentElement?.getAttribute('aria-sort')).toBe('ascending')
      await button.trigger('click')
      expect(names()).toEqual(['Zulu', 'Alpha'])
      expect(button.element.parentElement?.getAttribute('aria-sort')).toBe('descending')
    }
    expect(data.map(app => app.name)).toEqual(['Zulu', 'Alpha'])
    expect(wrapper.emitted('open')).toBeUndefined()
    await wrapper.setProps({ apps: [data[1]!] })
    expect(names()).toEqual(['Alpha'])
  })
  it('sorts storage usage by bytes with unavailable values last', async () => {
    const data = [
      { ...apps[0]!, id: 'large', name: 'A', storageUsedBytes: 2 ** 30 },
      { ...apps[0]!, id: 'empty', name: 'B', storageUsedBytes: 0 },
      { ...apps[0]!, id: 'unavailable', name: 'C' },
    ]
    const wrapper = mount(AppDirectory, { props: { apps: data } })
    const used = () => wrapper.findAll('.app-storage').map(cell => cell.text())
    const header = wrapper.get('[aria-label="Sort by Storage"]')
    await header.trigger('click')
    expect(used()).toEqual(['0 B used', '1 GiB used', '—'])
    await header.trigger('click')
    expect(used()).toEqual(['1 GiB used', '0 B used', '—'])
  })
  it('sorts addresses naturally and opens details from the address and port cells', async () => {
    const wrapper = mount(AppDirectory, { props: { apps: [
      { ...apps[0]!, id: 'ten', name: 'Ten', address: '10.0.5.10', ports: ['443', '8080'] },
      { ...apps[0]!, id: 'two', name: 'Two', address: '10.0.5.2', ports: ['80'] },
    ] } })
    const sort = wrapper.get('[aria-label="Sort by Address"]')
    await sort.trigger('click')
    expect(wrapper.findAll('.app-open').map(button => button.text())).toEqual(['Two', 'Ten'])
    await sort.trigger('click')
    expect(wrapper.findAll('.app-open').map(button => button.text())).toEqual(['Ten', 'Two'])
    await wrapper.get('.app-address').trigger('click')
    await wrapper.get('.port-chip').trigger('click')
    expect(wrapper.emitted('open')).toEqual([['ten'], ['ten']])
    expect(wrapper.get('.app-row').attributes('aria-selected')).toBe('true')
    expect(wrapper.findAll('.port-chip').map(chip => chip.text())).toEqual(['443', '8080', '80'])
  })
  it('normalizes runtime states, restart transitions, and missing protection for sorting', async () => {
    const data = [
      { ...apps[0]!, id: 'running', name: 'Running', state: 'RunningPrimary' as const },
      { ...apps[0]!, id: 'idle', name: 'Idle', state: 'Idle' as const, standby: '', backup: '' },
      { ...apps[0]!, id: 'restart', name: 'Restart', runtimeMotion: 'restart' as const },
      { ...apps[0]!, id: 'standby', name: 'Standby', state: 'RunningBackup' as const },
    ]
    const wrapper = mount(AppDirectory, { props: { apps: data } })
    const names = () => wrapper.findAll('.app-open').map(button => button.text())
    await wrapper.get('[aria-label="Sort by State"]').trigger('click')
    expect(names()).toEqual(['Restart', 'Idle', 'Running', 'Standby'])
    expect(wrapper.get('.standby-note').text()).toBe('Serving from standby')
    for (const column of ['Replication', 'Backup']) {
      await wrapper.get(`[aria-label="Sort by ${column}"]`).trigger('click')
      expect(names().at(-1)).toBe('Idle')
    }
  })
})

describe('App selection', () => {
  it('opens the pane on every row click and never loads inline containers', async () => {
    const loadContainers = vi.fn(async () => [])
    const wrapper = mount(AppDirectory, { props: { apps: apps.slice(0, 3), loadContainers } })
    const rows = wrapper.findAll('.app-row')
    await rows[0]!.trigger('click')
    await rows[0]!.trigger('click')
    expect(wrapper.emitted('open')).toHaveLength(2)
    expect(rows[0]!.attributes('aria-selected')).toBe('true')
    expect(wrapper.find('.app-services').exists()).toBe(false)
    expect(loadContainers).not.toHaveBeenCalled()
    for (const key of ['ArrowDown', 'ArrowUp', 'End', 'Home']) await rows[0]!.trigger('keydown', { key })
    expect(wrapper.emitted('open')).toHaveLength(6)
    await rows[0]!.get('[data-plate-kind="runtime"] button').trigger('keydown', { key: 'ArrowDown' })
    expect(wrapper.emitted('open')).toHaveLength(6)
  })
  it('selects checkboxes and numeric cells without opening details; exposes valid drag handles', async () => {
    const wrapper = mount(AppDirectory, { props: { apps: [{ ...apps[0]!, state: 'Running', metrics: { cpu: 20 } }], spreadsheet: true } })
    await wrapper.get('input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-numeric-cell="cpu"]').trigger('click')
    expect(wrapper.emitted('open')).toBeUndefined()
    expect(wrapper.emitted('select')).toEqual([[apps[0]!.id, true]])
    expect(wrapper.get('.row-handle').attributes('data-movable')).toBeDefined()
    await wrapper.setProps({ managed: true })
    expect(wrapper.get('.row-handle').attributes('disabled')).toBeDefined()
  })
})

it('sorts spreadsheet metrics numerically and keeps unavailable values last', async () => {
  const wrapper = mount(AppDirectory, { props: { spreadsheet: true, apps: [
    { ...apps[0]!, id: 'a', name: 'A', metrics: { cpu: 20 } },
    { ...apps[0]!, id: 'b', name: 'B', metrics: { cpu: 3 } },
    { ...apps[0]!, id: 'c', name: 'C' },
  ] } })
  await wrapper.get('[aria-label="Sort by CPU"]').trigger('click')
  expect(wrapper.findAll('.app-open').map(button => button.text())).toEqual(['B', 'A', 'C'])
  await wrapper.get('[aria-label="Sort by CPU"]').trigger('click')
  expect(wrapper.findAll('.app-open').map(button => button.text())).toEqual(['A', 'B', 'C'])
  expect(wrapper.findAll('.app-metric').some(cell => cell.text() === '—')).toBe(true)
})

it('renders each HA destination as a quiet tag and leaves empty destinations as a dash', () => {
  const wrapper = mount(AppDirectory, { props: { spreadsheet: true, apps: [
    { ...apps[0]!, id: 'three', replicaHosts: ['a', 'b', 'c'], standby: 'a', replication: { label: 'Synced', host: 'a' } },
    { ...apps[0]!, id: 'none', replicaHosts: [] },
  ] } })
  expect(wrapper.get('[data-app-id="three"] .app-ha').findAll('.plate-card').map(tag => tag.text())).toEqual(['a', 'b', 'c'])
  expect(wrapper.get('[data-app-id="none"] .app-ha').text()).toBe('—')
})

it('sorts compact rows, opens the selection without expanding, and keeps nested controls independent', async () => {
  const loadContainers = vi.fn()
  const view = mount(AppDirectory, { props: { apps: [apps[0]!, { ...apps[1]!, name: 'plex', logo: '' }], compact: true, selectedId: 'postgres', loadContainers }, slots: { heading: 'Apps' }, global: { stubs: { Teleport: true } } })
  expect(view.get('[aria-current]').text()).toContain('Postgres')
  expect(view.find('.app-symbol svg').exists()).toBe(true)
  await view.get('.sort-apps').trigger('click')
  await view.get('[role=menuitem]').trigger('click')
  const row = view.get('.app-row')
  await row.trigger('click')
  await row.trigger('keydown', { key: 'Enter' })
  await row.trigger('keydown', { key: ' ' })
  await row.get('.app-open').trigger('click')
  await row.get('.app-runtime button').trigger('click')
  await view.findAll('[role=menuitem]').find(item => item.text() === 'Stop')!.trigger('click')
  expect(view.emitted('open')).toEqual(Array.from({ length: 4 }, () => ['postgres']))
  expect(view.emitted('command')).toEqual([['postgres', 'stop']])
  expect(loadContainers).not.toHaveBeenCalled()
  await view.setProps({ readonly: true, apps: [{ ...apps[0]!, logo: '', name: 'portal', state: 'RunningBackup' }] })
  expect(view.get('.app-symbol').text()).toBe('PO')
  expect(view.text()).toContain('Serving from standby')
  expect(view.find('.app-open').exists()).toBe(false)
})
