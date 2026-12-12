import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { ApiError } from '@floatlab/client'
import ActivityCenter from './ActivityCenter.vue'
import { activityProps, activityApi } from './activity-fixtures'

it('routes tab actions, loads only visible activity and handles expired sessions', async () => {
  const request = vi.fn(activityApi.request)
  const wrapper = mount(ActivityCenter, { props: { ...activityProps, api: { request }, initialTab: 'rules' } })
  await flushPromises()
  expect(wrapper.get('[aria-selected=true]').text()).toBe('Alert rules')
  expect(request).toHaveBeenCalledTimes(1)
  const tabs = wrapper.findAll('[role=tab]')
  await tabs[0].trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Memory usage')
  await tabs[2].trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Memory pressure')
  await wrapper.get('li button[aria-label^="Inspect"]').trigger('click')
  await flushPromises()
  await wrapper.findAll('button').find(button => button.text() === 'Resolve')!.trigger('click')
  await flushPromises()
  expect(wrapper.emitted('changed')).toHaveLength(1)
  request.mockRejectedValueOnce(new ApiError('Expired', 401))
  await tabs[4].trigger('click')
  await flushPromises()
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  wrapper.unmount()
})
