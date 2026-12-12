import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { ApiError } from '@floatlab/client'
import AlertRules from './AlertRules.vue'
import { activityProps, activityApi } from './activity-fixtures'

async function rules() {
  const request = vi.fn(activityApi.request)
  const wrapper = mount(AlertRules, { props: { ...activityProps, api: { request } } })
  await flushPromises()
  const click = async (name: string) => {
    await wrapper.findAll('button').find(button => button.text() === name || button.attributes('aria-label') === name)!.trigger('click')
    await flushPromises()
  }
  const submit = async () => { await wrapper.get('form').trigger('submit'); await flushPromises() }
  return { request, wrapper, click, submit }
}
it('sends only supported overrides for a built-in rule and displays its evaluations', async () => {
  const { wrapper, click, request, submit } = await rules()
  await click('Edit Service memory')
  expect(wrapper.text()).toContain('firing')
  expect(wrapper.text()).toContain('96')
  expect(wrapper.text()).not.toContain('Delete rule')
  await click('Rule enabled')
  await wrapper.get('input[type=number]').setValue('88')
  await wrapper.get('input[placeholder="e.g. 5m"]').setValue('3m')
  await submit()
  const [path, options] = request.mock.calls[2]
  expect(path).toBe('/alert-rules/memory')
  expect(options?.method).toBe('PUT')
  expect(JSON.parse(String(options?.body))).toEqual({ enabled: false, thresholds: { warning: 88 }, for_duration: '3m' })
  expect(wrapper.emitted('changed')).toHaveLength(1)
})
it.each([
  ['Edit Service memory', 'Reset rule', '/alert-rules/memory/reset', 'POST'],
  ['Edit High CPU', 'Delete rule', '/alert-rules/local', 'DELETE'],
])('requires confirmation before %s destructive action', async (name, action, path, method) => {
  const { click, request } = await rules()
  await click(name)
  await click(action)
  await click('Cancel')
  expect(request).toHaveBeenCalledTimes(2)
  await click(action)
  await click('Confirm')
  expect(request).toHaveBeenCalledWith(path, expect.objectContaining({ method }))
})
it('preserves custom scope while editing and rejects duplicate annotation keys', async () => {
  const { wrapper, click, request, submit } = await rules()
  await click('Edit High CPU')
  expect(wrapper.text()).toContain('lab-alpha')
  await click('Add annotation')
  await wrapper.findAll('input').at(-4)!.setValue('description')
  await submit()
  expect(wrapper.get('[role=alert]').text()).toContain('unique')
  await click('Remove annotation')
  await submit()
  expect(request.mock.calls[2][0]).toBe('/alert-rules/local')
  const body = JSON.parse(String(request.mock.calls[2][1]?.body))
  expect(body).not.toHaveProperty('node_id')
  expect(body).not.toHaveProperty('thresholds')
  expect(body.annotations).toEqual({ description: '' })
})
it('creates a custom rule with app, host and native MetricsQL fields', async () => {
  const { wrapper, click, request, submit } = await rules()
  await click('New rule')
  await wrapper.get('input').setValue('Hot')
  await wrapper.findAll('select')[1].setValue('stack-1')
  await wrapper.findAll('select')[2].setValue('node-1')
  await wrapper.get('input[placeholder^="cpu_usage_percent >"]').setValue('heat > 90')
  await wrapper.get('input[placeholder^="cpu_usage_percent <"]').setValue('heat < 50')
  await wrapper.get('input[placeholder^=timestamp]').setValue('timestamp(heat)')
  await submit()
  expect(request).toHaveBeenCalledWith('/alert-rules', expect.objectContaining({ method: 'POST' }))
  expect(JSON.parse(String(request.mock.calls[1][1]?.body))).toEqual({
    stack_id: 'stack-1', node_id: 'node-1', name: 'Hot', severity: 'warning', enabled: true,
    condition: 'heat > 90', recovery_condition: 'heat < 50', freshness_query: 'timestamp(heat)',
    annotations: {}, for_duration: '0s', recovery_duration: '1m', max_sample_age: '2m',
  })
})
it('filters rules and handles expired sessions', async () => {
  const { wrapper, request, submit, click } = await rules()
  await wrapper.get('select').setValue('stack-1')
  request.mockResolvedValueOnce([])
  await submit()
  expect(request).toHaveBeenCalledWith('/alert-rules?stack_id=stack-1', expect.anything())
  expect(wrapper.text()).toContain('No matching rules')
  await click('New rule')
  await click('Cancel')
  request.mockRejectedValueOnce(new ApiError('Expired', 401))
  await submit()
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
})
it('opens advanced intake explicitly and returns to the rule list', async () => {
  const { wrapper, request, click } = await rules()
  await click('Advanced alert intake')
  expect(wrapper.text()).toContain('trusted alert producers')
  await click('Back to rules')
  expect(wrapper.text()).toContain('High CPU')
  expect(request).toHaveBeenCalledTimes(1)
})
