import { mount, flushPromises } from '@vue/test-utils'
import { ApiError } from '@floatlab/client'
import { expect, it, vi } from 'vitest'
import { stack } from '../../dashboard/live-fixtures'
import DeploymentRecovery from './DeploymentRecovery.vue'

const path = '/stacks/stack-1/recovery'
const plan = {
  stack_id: stack.id, name: stack.name, node_id: 'node-1', failed_during: 'Provisioning',
  blockers: [], token: 'a'.repeat(64),
  datasets: [{ name: 'floatlab/plex/data', mountpoint: '/floatlab/plex/data', action: 'reuse' }],
}

function show() {
  const request = vi.fn().mockResolvedValue(plan)
  const wrapper = mount(DeploymentRecovery, { props: { stack: { ...stack, state: 'Failed' }, api: { request } } })
  const inspect = async () => { await wrapper.get('button').trigger('click'); await flushPromises() }
  const submit = async () => { await wrapper.get('form').trigger('submit'); await flushPromises() }
  return { wrapper, request, inspect, submit }
}

it('requires a preview and exact name before snapshotting and retrying', async () => {
  const { wrapper, request, inspect, submit } = show()
  expect(request).not.toHaveBeenCalled()
  await inspect()
  expect(request).toHaveBeenCalledWith(path)
  expect(wrapper.text()).toContain('Reuse floatlab/plex/data')
  expect(wrapper.text()).toContain('Mountpoint /floatlab/plex/data')
  await wrapper.get('input').setValue('Plex')
  expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeDefined()
  await submit()
  expect(request).toHaveBeenCalledTimes(1)
  await wrapper.get('input').setValue(stack.name)
  request.mockResolvedValueOnce({ snapshot: 'recovery-a', operation_id: 'op-1' })
  await submit()
  expect(request).toHaveBeenLastCalledWith(path, { method: 'POST', headers: { 'idempotency-key': expect.any(String) }, body: JSON.stringify({ token: plan.token, confirm_name: stack.name }) })
  expect(wrapper.get('[role=status]').text()).toContain('recovery-a')
  expect(wrapper.text()).toContain('op-1')
  expect(wrapper.emitted('updated')).toHaveLength(1)
  expect(wrapper.find('form').exists()).toBe(false)
})

it('keeps a blocked plan read-only and clears confirmation on refresh and cancellation', async () => {
  const { wrapper, request, inspect } = show()
  request.mockResolvedValueOnce({ ...plan, blockers: ['Missing network pool'] })
  await inspect()
  expect(wrapper.get('[role=alert]').text()).toBe('Missing network pool')
  expect(wrapper.find('form').exists()).toBe(false)
  await inspect()
  await wrapper.get('input').setValue(stack.name)
  await inspect()
  expect(wrapper.get('input').element.value).toBe('')
  await wrapper.findAll('button')[1]!.trigger('click')
  expect(wrapper.find('input').exists()).toBe(false)
  expect(request).toHaveBeenCalledTimes(3)
})

it('requires fresh inspection after a stale preview and passes expired sessions to the dashboard', async () => {
  const { wrapper, request, inspect, submit } = show()
  await inspect()
  await wrapper.get('input').setValue(stack.name)
  request.mockRejectedValueOnce(new ApiError('Preview changed', 409))
  await submit()
  expect(wrapper.get('[role=alert]').text()).toBe('Preview changed')
  expect(wrapper.find('form').exists()).toBe(false)
  expect(wrapper.emitted('updated')).toBeUndefined()
  request.mockRejectedValueOnce(new ApiError('Expired', 401))
  await inspect()
  expect(wrapper.emitted('unauthorized')).toHaveLength(1)
})
