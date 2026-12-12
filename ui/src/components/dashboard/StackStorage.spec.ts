import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { ApiError } from '@floatlab/client'
import { afterEach, expect, it, vi } from 'vitest'
import { stack } from '../../dashboard/live-fixtures'
import { storageApi, storageLocations, storageNodes } from './stack-fixtures'
import StackStorage from './StackStorage.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.useRealTimers())

async function open(response: unknown = storageLocations) {
  const request = vi.fn(storageApi.request).mockResolvedValueOnce(response)
  const listBackups = vi.fn(storageApi.listBackups)
  const api = { ...storageApi, request, listBackups }
  const wrapper = mount(StackStorage, { props: { stack, api, nodes: storageNodes } })
  await wrapper.vm.$nextTick()
  expect(wrapper.text()).toContain('Checking primary')
  await flushPromises()
  const click = async (text: string) => {
    await wrapper.findAll('button').find(button => button.text() === text)!.trigger('click')
    await flushPromises()
  }
  return { wrapper, request, listBackups, click }
}

it('computes the footprint from host counters without fetching or summing individual snapshots', async () => {
  const { wrapper, request, listBackups, click } = await open()
  expect(request).toHaveBeenCalledExactlyOnceWith('/storage/datasets/stack-1/usage', { signal: expect.any(AbortSignal) })
  expect(listBackups).not.toHaveBeenCalled()
  const cells = (selector: string) => wrapper.get(selector).findAll('[role="cell"]').map(cell => cell.text())
  expect(cells('.total')).toEqual(['126 GiB', '26 GiB', '152 GiB'])
  expect(cells('[role="rowgroup"]')).toEqual(['42 GiB', '8 GiB', '50 GiB'])
  await click('Backup · lab-beta')
  expect(listBackups).toHaveBeenCalledExactlyOnceWith({ node_id: 'node-2', source_node_id: 'node-1', dataset: 'floatlab/plex/data' })
  expect(wrapper.text()).toContain('2 GiB unique')
  expect(wrapper.text()).toContain('Restore as new app')
  await click('Backup · lab-beta')
  expect(wrapper.get('[aria-label="Backup snapshots on lab-beta"]').isVisible()).toBe(false)
  await click('Backup · lab-beta')
  expect(listBackups).toHaveBeenCalledTimes(1)
  expect(cells('.total')).toEqual(['126 GiB', '26 GiB', '152 GiB'])
})

it('uses the original backup namespace and labels the subtotal when another host is missing', async () => {
  const { wrapper, listBackups, click } = await open([
    storageLocations[0], { ...storageLocations[1], retained: true, source_node_id: 'previous' },
    { ...storageLocations[2], error: 'Offline', datasets: [] },
  ])
  expect(wrapper.text()).toContain('Retained backup')
  expect(wrapper.text()).toContain('From previous')
  expect(wrapper.text()).toContain('Offline')
  expect(wrapper.text()).toContain('2 of 3 locations measured')
  expect(wrapper.get('.total').text()).toContain('Subtotal')
  expect(wrapper.get('.total').text()).toContain('104 GiB')
  await click('Backup · lab-gamma')
  expect(wrapper.text()).toContain('No backup mounts')
  await click('Backup · lab-beta')
  expect(listBackups).toHaveBeenCalledWith(expect.objectContaining({ source_node_id: 'previous' }))
})

it('can inspect known backup mounts when a host lacks usage counters', async () => {
  const { wrapper, click } = await open([storageLocations[0], { ...storageLocations[1], current_bytes: undefined, snapshot_bytes: undefined, error: 'Older host' }])
  await click('Backup · lab-beta')
  expect(wrapper.text()).toContain('Older host')
  expect(wrapper.text()).toContain('2 GiB unique')
  expect(wrapper.get('.total').text()).toContain('50 GiB')
})

it('distinguishes unavailable readings from zeros and retries without discarding a good reading', async () => {
  const { wrapper, request, click } = await open([])
  expect(wrapper.get('[role="alert"]').text()).toContain('No storage locations')
  request.mockResolvedValueOnce([{ ...storageLocations[0], current_bytes: undefined }])
  await click('Refresh usage')
  expect(wrapper.text()).toContain('Usage details unavailable')
  expect(wrapper.find('.total').exists()).toBe(false)
  request.mockResolvedValueOnce([{ ...storageLocations[0], current_bytes: 0, snapshot_bytes: 0 }])
  await click('Refresh usage')
  expect(wrapper.get('.total').text()).toContain('0 B')
  request.mockRejectedValueOnce(new Error('Disconnected'))
  await click('Refresh usage')
  expect(wrapper.get('[role="alert"]').text()).toContain('Showing the last reading')
  expect(wrapper.get('.total').text()).toContain('0 B')
})

it('refreshes the totals after local snapshot changes and propagates inventory session expiry', async () => {
  vi.useFakeTimers()
  const { wrapper, request, click, listBackups } = await open()
  await click('Primary · lab-alpha')
  expect(wrapper.text()).toContain('Create app snapshot')
  await wrapper.get('[aria-label="Create snapshot"]').trigger('submit')
  await flushPromises()
  await vi.advanceTimersByTimeAsync(1000)
  expect(wrapper.emitted('changed')).toHaveLength(1)
  expect(request.mock.calls.filter(([path]) => path.endsWith('/usage'))).toHaveLength(2)
  listBackups.mockRejectedValueOnce(new ApiError('Expired', 401))
  await click('Backup · lab-beta')
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
})
