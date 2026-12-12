import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { ApiError, type Stack } from '@floatlab/client'
import { afterEach, expect, it, vi } from 'vitest'
import { stack } from '../../dashboard/live-fixtures'
import StackSnapshots from './StackSnapshots.vue'
import { snapshotApi } from './stack-fixtures'

enableAutoUnmount(afterEach)
afterEach(() => vi.useRealTimers())

async function show(app: Stack = stack) {
  vi.useFakeTimers()
  const request = vi.fn(snapshotApi.request)
  const wrapper = mount(StackSnapshots, { props: { api: { request }, stack: app } })
  await flushPromises()
  const select = async (value: string) => { await wrapper.get('select').setValue(value); await flushPromises() }
  const button = (name: string) => wrapper.findAll('button').find(item => item.text() === name)!
  const click = async (name: string) => { await button(name).trigger('click'); await flushPromises() }
  const submit = async () => { await wrapper.get('form').trigger('submit'); await flushPromises() }
  return { request, wrapper, select, button, click, submit }
}

it('creates app snapshots, monitors progress, and refreshes after success', async () => {
  const { request, wrapper, submit } = await show()
  expect(wrapper.text()).toContain('In use by lab-beta')
  expect(wrapper.text()).toContain('1 KiB unique')
  expect(wrapper.findAll('li')[1]!.findAll('button')[1]!.attributes('disabled')).toBeDefined()
  await submit()
  expect(request).toHaveBeenLastCalledWith('/stacks/stack-1/snapshots', { method: 'POST', headers: { 'idempotency-key': expect.any(String) }, body: undefined })
  expect(wrapper.text()).toContain('operation queued')
  request.mockResolvedValueOnce({ state: 'running', checkpoint: 'Preparing' })
  await vi.advanceTimersByTimeAsync(1000)
  expect(wrapper.text()).toContain('Preparing')
  await vi.advanceTimersByTimeAsync(2000)
  expect(wrapper.text()).toContain('operation completed')
  expect(wrapper.emitted('changed')).toHaveLength(1)
})

it('distinguishes an unreported snapshot size from a measured zero', async () => {
  const { request, wrapper, click } = await show()
  request.mockResolvedValueOnce([{ name: 'old', dataset: stack.dataset_path }, { name: 'new', dataset: stack.dataset_path, used_bytes: 0 }])
  await click('Refresh snapshots')
  expect(wrapper.findAll('li')[0]!.text()).toContain('Size unavailable')
  expect(wrapper.findAll('li')[1]!.text()).toContain('0 B unique')
})

it('shows root dataset settings, creates a labelled recursive point and surfaces operation errors', async () => {
  const { request, wrapper, select, button, submit, click } = await show()
  await select('dataset')
  expect(wrapper.text()).toContain('2 KiB')
  expect(button('Roll back dataset…').attributes('disabled')).toBeDefined()
  await wrapper.get('input[type=checkbox]').setValue(true)
  await wrapper.get('input:not([type])').setValue('weekly')
  await submit()
  expect(request).toHaveBeenLastCalledWith('/storage/datasets/stack-1/snapshots', expect.objectContaining({ method: 'POST', body: '{"label":"weekly","recursive":true}' }))
  request.mockRejectedValueOnce(new Error('Network lost'))
  await vi.advanceTimersByTimeAsync(1000)
  expect(wrapper.text()).toContain('Network lost')
  request.mockResolvedValueOnce({ state: 'failed', error: 'No space' })
  await click('Check operation')
  expect(wrapper.text()).toContain('No space')
  expect(wrapper.emitted('changed')).toBeUndefined()
})

it.each([
  ['app', 'Restore app…', '/stacks/stack-1/snapshots/snapshot-1/restore', 'POST'],
  ['app', 'Delete…', '/stacks/stack-1/snapshots/snapshot-1', 'DELETE'],
  ['dataset', 'Delete…', '/storage/datasets/stack-1/snapshots/snapshot-1', 'DELETE'],
  ['dataset', 'Roll back dataset…', '/storage/datasets/stack-1/snapshots/snapshot-1/restore', 'POST'],
])('requires confirmation for %s %s', async (scope, action, path, method) => {
  const { request, wrapper, select, click, submit } = await show({ ...stack, state: 'Idle' })
  if (scope === 'dataset') await select(scope)
  await click(action)
  await click('Cancel')
  expect(request.mock.calls.every(([, options]) => !options?.method)).toBe(true)
  await click(action)
  const rollback = action.startsWith('Roll')
  if (rollback) {
    expect(wrapper.get<HTMLInputElement>('input[type=checkbox]').element.checked).toBe(false)
    await wrapper.get('input[type=checkbox]').setValue(true)
  }
  await submit()
  expect(request).toHaveBeenLastCalledWith(path, expect.objectContaining({ method, body: rollback ? '{"destroy_newer":true}' : undefined }))
  wrapper.unmount()
  await vi.advanceTimersByTimeAsync(2000)
  expect(wrapper.emitted('changed')).toBeUndefined()
})

it('disables replica mutations, handles empty lists and redirects expired sessions', async () => {
  const { request, wrapper, click } = await show({ ...stack, replica: true })
  expect(wrapper.find('form').exists()).toBe(false)
  expect(wrapper.find('li button').exists()).toBe(false)
  request.mockResolvedValueOnce(null)
  await click('Refresh snapshots')
  expect(wrapper.text()).toContain('No snapshots')
  request.mockRejectedValueOnce(new ApiError('Expired', 401))
  await click('Refresh snapshots')
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
})

it('refreshes the snapshot list when a deletion has no response body', async () => {
  const { request, wrapper, click, submit } = await show()
  await click('Delete…')
  request.mockResolvedValueOnce(undefined).mockResolvedValueOnce([])
  await submit()
  expect(wrapper.text()).toContain('Snapshot request accepted.')
  expect(wrapper.text()).toContain('No snapshots')
  expect(wrapper.emitted('changed')).toHaveLength(1)
})
