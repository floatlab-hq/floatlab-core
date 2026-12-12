import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { ApiError } from '@floatlab/client'
import { afterEach, expect, it, vi } from 'vitest'
import { node, stack } from '../../dashboard/live-fixtures'
import StackActivity from './StackActivity.vue'
import { activityApi } from './stack-fixtures'

enableAutoUnmount(afterEach)

async function show() {
  const request = vi.fn(activityApi.request)
  const wrapper = mount(StackActivity, { props: { api: { request }, nodes: [node], stack: { ...stack, state: 'FailingOver' } } })
  await flushPromises()
  const select = async (value: string) => { await wrapper.get('select').setValue(value); await flushPromises() }
  const click = async (name: string) => { await wrapper.findAll('button').find(item => item.text() === name)!.trigger('click'); await flushPromises() }
  return { request, wrapper, select, click }
}

it('shows operation, state and address and paginates events with encoded cursors', async () => {
  const { request, wrapper, select, click } = await show()
  expect(wrapper.text()).toContain('operation-1')
  expect(wrapper.text()).toContain(node.name)
  expect(wrapper.text()).toContain('192.0.2.10')
  request.mockResolvedValueOnce({ items: [{ id: '1', type: 'Restart', operation_id: '123', error: 'Unhealthy', details: { service: 'web' }, containers: ['api'] }], next_cursor: 'a/b' })
  await select('events')
  expect(wrapper.text()).toContain('Unhealthy')
  expect(wrapper.text()).toContain('serviceweb')
  expect(wrapper.text()).toContain('Container 0api')
  request.mockResolvedValueOnce({ items: [{ id: '2', type: 'Stop' }], next_cursor: '' })
  await click('Load more events')
  expect(request).toHaveBeenLastCalledWith('/stacks/stack-1/events?after=a%2Fb', expect.anything())
  expect(wrapper.findAll('li')).toHaveLength(2)
  await click('Refresh')
  expect(wrapper.findAll('li')).toHaveLength(1)
  request.mockResolvedValueOnce({ items: [] })
  await click('Refresh')
  expect(wrapper.text()).toContain('No lifecycle events')
})

it('presents positional app alerts and empty or failing API responses', async () => {
  const { request, wrapper, select, click } = await show()
  await select('alerts')
  expect(wrapper.text()).toContain('High CPU usage')
  expect(wrapper.text()).toContain('cpu > 80 for 5m')
  request.mockResolvedValueOnce({ rows: [['r', 'IO', 'io', '{"device":"vda"}', '<', 2, '1m', 'info', 'Low IO', 0, null, null, null, '{"name":"data"}']] })
  await click('Refresh')
  expect(wrapper.text()).toContain('Disabled')
  expect(wrapper.text()).toContain('vda')
  expect(wrapper.text()).toContain('data')
  expect(wrapper.text()).not.toContain('{"')
  request.mockResolvedValueOnce({ rows: null })
  await click('Refresh')
  expect(wrapper.text()).toContain('No app alerts configured')
  request.mockRejectedValueOnce(new ApiError('Expired', 401))
  await click('Refresh')
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  request.mockRejectedValueOnce(new Error('Unavailable'))
  await select('failover')
  expect(wrapper.get('[role=alert]').text()).toBe('Unavailable')
  request.mockRejectedValueOnce(new ApiError('No history', 404))
  await click('Refresh')
  expect(wrapper.text()).toContain('No failover history')
})

it('requires explicit confirmation before aborting an active failover', async () => {
  const { request, wrapper, select, click } = await show()
  await select('failover')
  expect(wrapper.text()).toContain('Check standby')
  await click('Abort failover…')
  await click('Cancel')
  expect(request).toHaveBeenCalledTimes(3)
  await click('Abort failover…')
  await click('Confirm abort')
  expect(request).toHaveBeenLastCalledWith('/failover/stack-1/abort', expect.objectContaining({ method: 'POST', headers: { 'idempotency-key': expect.any(String) } }))
  expect(wrapper.emitted('changed')).toHaveLength(1)
  expect(wrapper.text()).toContain('cancellation accepted')
})
