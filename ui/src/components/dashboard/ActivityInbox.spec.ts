import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { ApiError } from '@floatlab/client'
import ActivityInbox from './ActivityInbox.vue'
import { activityProps, activityApi, alert } from './activity-fixtures'

async function inbox(view: 'notifications' | 'alerts' = 'alerts') {
  const request = vi.fn(activityApi.request)
  const wrapper = mount(ActivityInbox, { props: { ...activityProps, api: { request }, view } })
  await flushPromises()
  const click = async (name: string) => {
    await wrapper.findAll('button').find(button => button.text() === name)!.trigger('click')
    await flushPromises()
  }
  const submit = async () => { await wrapper.get('form').trigger('submit'); await flushPromises() }
  return { request, wrapper, click, submit }
}
it('filters alerts, inspects resources and silences with an absolute deadline', async () => {
  const { request, wrapper, click, submit } = await inbox()
  await wrapper.get('select').setValue('active')
  await wrapper.get('input').setValue('disk warning')
  await submit()
  expect(request).toHaveBeenCalledWith('/alerts?state=active&kind=disk+warning', expect.anything())
  await click('Inspect')
  expect(wrapper.text()).toContain('tank')
  expect(wrapper.text()).toContain('web')
  expect(wrapper.text()).toContain('lab-alpha')
  expect(wrapper.text()).not.toContain('Delete')
  const deadline = '2099-11-10T21:47'
  await wrapper.get('input').setValue(deadline)
  await submit()
  expect(request).toHaveBeenCalledWith('/alerts/a1/silence', expect.objectContaining({ method: 'POST', body: JSON.stringify({ until: new Date(deadline).toISOString() }) }))
  expect(wrapper.emitted('changed')).toHaveLength(1)
})
it('confirms deletion of resolved alerts, including linked notifications', async () => {
  const { request, wrapper, click } = await inbox()
  request.mockResolvedValueOnce({ ...alert, state: 'resolved', resolution_reason: 'Recovered', resolved_at: alert.created_at })
  await click('Inspect')
  expect(wrapper.text()).toContain('Recovered')
  expect(wrapper.find('form').exists()).toBe(false)
  await click('Delete')
  expect(wrapper.text()).toContain('linked notifications')
  await click('Cancel')
  await click('Delete')
  await click('Confirm deletion')
  expect(request).toHaveBeenCalledWith('/alerts/a1', expect.objectContaining({ method: 'DELETE' }))
})
it('creates scoped notifications and preserves drafts across errors', async () => {
  const { request, wrapper, click, submit } = await inbox('notifications')
  await click('New notification')
  await wrapper.get('input').setValue('Maintenance')
  await wrapper.get('textarea').setValue('Restart scheduled')
  await wrapper.findAll('select')[1].setValue('stack-1')
  request.mockRejectedValueOnce(new Error('Unavailable'))
  await submit()
  expect(wrapper.get('[role=alert]').text()).toBe('Unavailable')
  expect(wrapper.get('input').element.value).toBe('Maintenance')
  await submit()
  expect(request).toHaveBeenCalledWith('/notifications', expect.objectContaining({ method: 'POST', body: JSON.stringify({ title: 'Maintenance', body: 'Restart scheduled', severity: 'info', stack_id: 'stack-1' }) }))
  expect(wrapper.text()).toContain('Notification created.')
  await click('New notification')
  await click('Cancel')
})
it.each([['Mark as read', 'read'], ['Resolve', 'resolve'], ['Delete', '']])('handles notification action %s', async (name, suffix) => {
  const { request, wrapper, click } = await inbox('notifications')
  await click('Inspect')
  expect(wrapper.text()).toContain('Check memory limits')
  expect(wrapper.text()).toContain('a1')
  await click(name)
  if (!suffix) await click('Confirm deletion')
  expect(request).toHaveBeenCalledWith('/notifications/n1' + (suffix && '/' + suffix), expect.objectContaining({ method: suffix ? 'POST' : 'DELETE', headers: { 'idempotency-key': expect.any(String) } }))
})
it('handles silence and filtering on the notification route and expired sessions', async () => {
  const { request, wrapper, submit, click } = await inbox('notifications')
  await wrapper.get('input[type=number]').setValue('5')
  await submit()
  expect(request).toHaveBeenCalledWith('/notifications?limit=5', expect.anything())
  await click('Inspect')
  await wrapper.get('input').setValue('2099-01-01T10:20')
  request.mockRejectedValueOnce(new ApiError('Expired', 401))
  await submit()
  expect(request).toHaveBeenCalledWith('/notifications/n1/silence', expect.objectContaining({ method: 'POST' }))
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  await click('Back to notifications')
  request.mockResolvedValueOnce([])
  await submit()
  expect(wrapper.text()).toContain('No matching notifications')
})
