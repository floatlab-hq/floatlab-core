import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { ApiError } from '@floatlab/client'
import { activityApi, activityProps } from './activity-fixtures'
import AlertIntake from './AlertIntake.vue'

const at = '2026-10-12T04:15'
function intake() {
  const request = vi.fn(activityApi.request)
  const wrapper = mount(AlertIntake, { props: { ...activityProps, api: { request } } })
  const click = async (name: string) => {
    await wrapper.findAll('button').find(button => button.text() === name)!.trigger('click')
    await flushPromises()
  }
  const review = async (state: string) => {
    await wrapper.findAll('select').at(-1)!.setValue(state)
    await wrapper.get('input[type=datetime-local]').setValue(at)
    await wrapper.get('form').trigger('submit')
  }
  return { request, wrapper, click, review }
}
it('loads app rule choices, reviews the observation and only writes after confirmation', async () => {
  const { wrapper, request, click, review } = intake()
  await wrapper.findAll('select')[1].setValue('stack-1')
  await flushPromises()
  expect(request).toHaveBeenCalledWith('/stacks/stack-1/alerts', expect.anything())
  await wrapper.findAll('select')[2].setValue('app-rule')
  await wrapper.get('input[type=number]').setValue('0')
  await review('pending')
  expect(wrapper.text()).toContain('Review app transition')
  expect(request).toHaveBeenCalledTimes(1)
  await click('Edit observation')
  await review('firing')
  await click('Record live observation')
  expect(request).toHaveBeenCalledWith('/internal/alerts/transition', expect.objectContaining({ method: 'POST', body: JSON.stringify({ rule_id: 'app-rule', state: 'firing', observed: 0, observed_at: new Date(at).toISOString() }) }))
  expect(wrapper.emitted('changed')).toHaveLength(1)
})
it('handles apps without rules and unauthorized requests', async () => {
  const { wrapper, request } = intake()
  request.mockResolvedValueOnce({ rows: null })
  await wrapper.findAll('select')[1].setValue('stack-1')
  await flushPromises()
  expect(wrapper.text()).toContain('No rules configured')
  await wrapper.findAll('select')[1].setValue('')
  request.mockRejectedValueOnce(new ApiError('Expired', 401))
  await wrapper.findAll('select')[1].setValue('stack-1')
  await flushPromises()
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
})
it.each(['firing', 'resolved'])('reviews %s metrics, protects reserved fields and sends only the approved payload', async state => {
  const { wrapper, request, click, review } = intake()
  await wrapper.get('select').setValue('metrics')
  await wrapper.get('input').setValue('High CPU')
  await wrapper.get('textarea').setValue('CPU pressure')
  await wrapper.findAll('select')[2].setValue('stack-1')
  await wrapper.findAll('select')[3].setValue('node-1')
  await click('Add label')
  await wrapper.findAll('input')[2].setValue('severity')
  await wrapper.findAll('input')[3].setValue('web')
  await review(state)
  expect(wrapper.get('[role=alert]').text()).toContain('unique')
  await wrapper.findAll('input')[2].setValue('service')
  await click('Add label')
  await wrapper.findAll('button').filter(button => button.text() === 'Remove label')[1].trigger('click')
  await review(state)
  expect(wrapper.text()).toContain('Review metrics webhook')
  expect(request).not.toHaveBeenCalled()
  request.mockRejectedValueOnce(new Error('Ingress restricted'))
  await click('Record live observation')
  expect(wrapper.get('[role=alert]').text()).toContain('Ingress restricted')
  await click('Record live observation')
  expect(request).toHaveBeenCalledWith('/stats/webhook', expect.objectContaining({ method: 'POST' }))
  expect(JSON.parse(String(request.mock.calls[1][1]?.body))).toEqual({ alerts: [{
    status: state, labels: { alertname: 'High CPU', severity: 'warning', service: 'web', stack_id: 'stack-1', node_id: 'node-1' },
    annotations: { summary: 'High CPU', description: 'CPU pressure' }, generatorURL: '', [state === 'firing' ? 'startsAt' : 'endsAt']: new Date(at).toISOString(),
  }] })
})
