import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import type { HttpApi } from '@floatlab/client'
import { activityProps, activityApi } from './activity-fixtures'
import ActivityExplorer from './ActivityExplorer.vue'
import { detailFields } from './activity'

async function explore(view: 'audit' | 'logs' | 'metrics' | 'events', api = activityApi) {
  const request = vi.fn(api.request)
  const wrapper = mount(ActivityExplorer, { props: { stacks: activityProps.stacks, api: { request }, view } })
  await flushPromises()
  const submit = async () => { await wrapper.get('form').trigger('submit'); await flushPromises() }
  return { request, wrapper, submit }
}
it('renders structured audit fields, supports unstructured details and filters by app', async () => {
  const { request, wrapper, submit } = await explore('audit')
  expect(wrapper.text()).toContain('before · state')
  expect(wrapper.text()).toContain('Idle')
  expect(wrapper.text()).not.toContain('{')
  await wrapper.get('select').setValue('stack-1')
  await wrapper.get('input').setValue('admin')
  await submit()
  expect(request).toHaveBeenCalledWith('/logs/audit?actor=admin&resource_id=stack-1', expect.anything())
  expect(detailFields('Recovered')).toEqual([['Details', 'Recovered']])
  expect(detailFields({ after: [0, null] })).toEqual([['after · 0', '0'], ['after · 1', '—']])
  expect(detailFields(null)).toEqual([])
})
it('searches logs on demand with time bounds and limits, clearing stale results on failure', async () => {
  const { request, wrapper, submit } = await explore('logs')
  expect(request).not.toHaveBeenCalled()
  await wrapper.get('input').setValue('error & warning')
  await wrapper.get('input[type=number]').setValue('7')
  const start = '2026-01-01T01:01'
  await wrapper.get('input[type=datetime-local]').setValue(start)
  await submit()
  expect(request).toHaveBeenCalledWith('/logs/search?query=error+%26+warning&start=' + encodeURIComponent(new Date(start).toISOString()) + '&limit=7', expect.anything())
  expect(wrapper.text()).toContain('Unable to read file')
  expect(wrapper.text()).toContain('web')
  request.mockRejectedValueOnce(new Error('Invalid query'))
  await submit()
  expect(wrapper.get('[role=alert]').text()).toBe('Invalid query')
  expect(wrapper.text()).not.toContain('Unable to read file')
  request.mockResolvedValueOnce([])
  await submit()
  expect(wrapper.text()).toContain('No matching results')
})
it('displays labelled metric samples in a native table', async () => {
  const { request, wrapper, submit } = await explore('metrics')
  await wrapper.get('input').setValue('free')
  await wrapper.get('select').setValue('6h')
  await wrapper.get('input[placeholder="e.g. 30s"]').setValue('1m')
  await submit()
  expect(request).toHaveBeenCalledWith('/stats/query?query=free&range=6h&step=1m', expect.anything())
  expect(wrapper.text()).toContain('lab-alpha')
  expect(wrapper.get('table').text()).toContain('2048')
  request.mockResolvedValueOnce({ series: [{ name: 'Test', labels: {}, points: [] }] })
  await submit()
  expect(wrapper.text()).toContain('No samples')
})
it('decodes SSE across chunks and aborts on stop and unmount', async () => {
  const api: HttpApi = {
    async request(_, options) {
      await options?.onChunk?.(': connected\n\nevent: stack.state\ndata: {"stack_')
      await options?.onChunk?.('id":"stack-1","from":"Idle"}\n\n: keepalive\n\ndata: Ready\r\n\r\n')
      return new Promise((_, reject) => options?.signal?.addEventListener('abort', () => reject(new Error('Cancelled'))))
    },
  }
  const { request, wrapper } = await explore('events', api)
  expect(wrapper.text()).toContain('Listening for live events')
  expect(wrapper.text()).toContain('plex')
  expect(wrapper.text()).toContain('Ready')
  expect(wrapper.text()).not.toContain('keepalive')
  expect(wrapper.findAll('li')).toHaveLength(2)
  await wrapper.get('button').trigger('click')
  await flushPromises()
  expect(request.mock.calls[0][1]?.signal?.aborted).toBe(true)
  expect(wrapper.text()).toContain('Stream stopped')
  expect(wrapper.text()).not.toContain('Cancelled')
  await wrapper.get('button').trigger('click')
  await flushPromises()
  wrapper.unmount()
  expect(request.mock.calls[1][1]?.signal?.aborted).toBe(true)
})
it('reports stream failure and reconnects', async () => {
  const { request, wrapper } = await explore('events', { request: async () => { throw new Error('Disconnected') } })
  expect(wrapper.get('[role=alert]').text()).toBe('Disconnected')
  request.mockImplementationOnce(activityApi.request)
  await wrapper.get('button').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('RunningPrimary')
  expect(wrapper.find('[role=alert]').exists()).toBe(false)
})
