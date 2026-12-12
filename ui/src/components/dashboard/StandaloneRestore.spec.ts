import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type BackupRestoreApi } from '@floatlab/client'
import { failoverTarget, node, stack } from '../../dashboard/live-fixtures'
import StandaloneRestore from './StandaloneRestore.vue'

enableAutoUnmount(afterEach)
const compose = 'name: demo\nservices:\n  app:\n    image: alpine\n    volumes: ["./data:/data", "./cache:/cache"]\n'
const snapshot = (name: string) => ({ name, node_id: node.id, dataset: 'floatlab/demo/data', used_bytes: 54, created_at: node.created_at })

async function open() {
  const api = {
    getBackupConfig: vi.fn<BackupRestoreApi['getBackupConfig']>().mockResolvedValue(compose),
    listBackups: vi.fn<BackupRestoreApi['listBackups']>().mockResolvedValue([snapshot('fl-0J8F40'), snapshot('manual'), snapshot('fl-0J8F41')]),
    restoreBackup: vi.fn<BackupRestoreApi['restoreBackup']>().mockResolvedValue({ operation_id: 'task' }),
  }
  const wrapper = mount(StandaloneRestore, { props: { api, nodes: [node, failoverTarget] } })
  const field = (label: string) => wrapper.get('[aria-label="' + label + '"]')
  await field('Restore backup node').setValue(node.id)
  const load = async () => {
    await wrapper.findAll('button').find(item => item.text() === 'Load restore points')!.trigger('click')
    await flushPromises()
  }
  const restore = async () => {
    await field('Restore and start').trigger('click')
    await flushPromises()
  }
  return { wrapper, api, field, load, restore }
}

describe('Standalone backup recovery', () => {
  it('rechecks saved Compose and all writable mounts before prefilling a common point', async () => {
    const api = {
      getBackupConfig: vi.fn().mockResolvedValue(compose),
      listBackups: vi.fn().mockResolvedValue([snapshot('fl-000001')]),
      restoreBackup: vi.fn(),
    }
    const prefill = { nodeId: failoverTarget.id, dataset: 'floatlab/demo/data', snapshot: 'fl-000001' }
    const wrapper = mount(StandaloneRestore, { props: { api, nodes: [node, failoverTarget], stack, prefill } })
    await flushPromises()
    expect(api.getBackupConfig).toHaveBeenCalledWith(stack.id)
    expect(api.listBackups).toHaveBeenCalledTimes(2)
    expect(wrapper.get<HTMLSelectElement>('[aria-label="Restore backup node"]').element.value).toBe(failoverTarget.id)
    expect(wrapper.get<HTMLSelectElement>('[aria-label="Restore snapshot"]').element.value).toBe('fl-000001')
    expect(wrapper.get('[aria-label="Restore and start"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[role=switch]').trigger('click')
    expect(wrapper.get<HTMLSelectElement>('[aria-label="floatlab/demo/cache"]').element.value).toBe('fl-000001')
    await wrapper.get('[aria-label="Restore backup node"]').setValue(node.id)
    await wrapper.findAll('button').find(button => button.text() === 'Load restore points')!.trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLSelectElement>('[aria-label="Restore snapshot"]').element.value).toBe('')
    expect(api.restoreBackup).not.toHaveBeenCalled()
  })

  it('keeps a selected point for just its mount and requires an explicit choice for the other mount', async () => {
    const api = {
      getBackupConfig: vi.fn().mockResolvedValue(compose),
      listBackups: vi.fn().mockResolvedValueOnce([snapshot('fl-000002'), snapshot('fl-000001')]).mockResolvedValueOnce([snapshot('fl-000001')]),
      restoreBackup: vi.fn().mockResolvedValue({}),
    }
    const prefill = { nodeId: failoverTarget.id, dataset: 'floatlab/demo/data', snapshot: 'fl-000002' }
    const wrapper = mount(StandaloneRestore, { props: { api, nodes: [node, failoverTarget], stack, prefill } })
    await flushPromises()
    expect(wrapper.get<HTMLSelectElement>('[aria-label="floatlab/demo/data"]').element.value).toBe('fl-000002')
    await wrapper.get('[aria-label="Restore destination node"]').setValue(node.id)
    await wrapper.get('[aria-label="Restored app name"]').setValue('clone')
    const button = wrapper.get('[aria-label="Restore and start"]')
    expect(button.attributes('disabled')).toBeDefined()
    await wrapper.get('[aria-label="floatlab/demo/cache"]').setValue('fl-000001')
    expect(button.attributes('disabled')).toBeUndefined()
    expect(api.restoreBackup).not.toHaveBeenCalled()
    await button.trigger('click')
    await flushPromises()
    expect(api.restoreBackup).toHaveBeenCalledWith(expect.objectContaining({
      snapshots: [{ dataset: 'floatlab/demo/data', snapshot: 'fl-000002' }, { dataset: 'floatlab/demo/cache', snapshot: 'fl-000001' }],
    }), expect.any(String))
  })

  it('never silently substitutes a different snapshot if the selected one has gone', async () => {
    const api = { getBackupConfig: vi.fn().mockResolvedValue(compose), listBackups: vi.fn().mockResolvedValue([snapshot('fl-000003')]), restoreBackup: vi.fn() }
    const prefill = { nodeId: failoverTarget.id, dataset: 'floatlab/demo/data', snapshot: 'fl-000002' }
    const wrapper = mount(StandaloneRestore, { props: { api, nodes: [node, failoverTarget], stack, prefill } })
    await flushPromises()
    expect(wrapper.text()).toContain('selected snapshot is unavailable')
    expect(wrapper.get<HTMLSelectElement>('[aria-label="Restore snapshot"]').element.value).toBe('')
    expect(wrapper.get('[aria-label="Restore and start"]').attributes('disabled')).toBeDefined()
  })

  it('restores from an absent source host and supplied Compose without fetching an app', async () => {
    const { wrapper, api, field, load, restore } = await open()
    await field('Original host ID').setValue(' removed-host ')
    await field('Restore Compose').setValue(compose)
    await field('Original app ID').setValue('no-longer-present')
    expect((field('Restore Compose').element as HTMLTextAreaElement).value).toBe(compose)
    await load()
    expect(api.getBackupConfig).not.toHaveBeenCalled()
    expect(api.listBackups).toHaveBeenCalledWith({ node_id: node.id, source_node_id: 'removed-host', dataset: 'floatlab/demo/cache' })
    expect(field('Restore snapshot').findAll('option').map(option => option.element.value)).toEqual(['', 'fl-0J8F41', 'fl-0J8F40'])
    await field('Restore snapshot').setValue('fl-0J8F41')
    await field('Restore destination node').setValue(failoverTarget.id)
    await field('Restored app name').setValue(' recovered ')
    api.restoreBackup.mockRejectedValueOnce(new Error('Lost connection'))
    await restore()
    expect(wrapper.text()).toContain('Lost connection')
    await restore()
    expect(api.restoreBackup).toHaveBeenLastCalledWith({
      name: 'recovered', compose_file: compose, source_node_id: 'removed-host', backup_node_id: node.id, destination_node_id: failoverTarget.id,
      snapshots: [{ dataset: 'floatlab/demo/data', snapshot: 'fl-0J8F41' }, { dataset: 'floatlab/demo/cache', snapshot: 'fl-0J8F41' }],
    }, api.restoreBackup.mock.calls[0]![1])
    expect(wrapper.text()).toContain('Operation ID task')
    expect(wrapper.emitted('restored')).toHaveLength(1)
    expect(field('Restore and start').attributes('disabled')).toBeDefined()
  })

  it('looks up a cached app by ID and supports separate managed snapshots when no point is shared', async () => {
    const { wrapper, api, field, load, restore } = await open()
    await field('Original host').setValue(failoverTarget.id)
    await field('Original app ID').setValue('missing-app')
    api.listBackups.mockResolvedValueOnce([snapshot('fl-000001')]).mockResolvedValueOnce([snapshot('fl-000002')])
    await load()
    expect(api.getBackupConfig).toHaveBeenCalledWith('missing-app')
    expect(wrapper.text()).toContain('different times')
    await field('Restore destination node').setValue(node.id)
    await field('Restored app name').setValue('other')
    await field('floatlab/demo/data').setValue('fl-000001')
    expect(field('Restore and start').attributes('disabled')).toBeDefined()
    await field('floatlab/demo/cache').setValue('fl-000002')
    await restore()
    expect(api.restoreBackup).toHaveBeenCalledWith(expect.objectContaining({
      source_node_id: failoverTarget.id,
      snapshots: [{ dataset: 'floatlab/demo/data', snapshot: 'fl-000001' }, { dataset: 'floatlab/demo/cache', snapshot: 'fl-000002' }],
    }), expect.any(String))
    await field('Original app ID').setValue('changed')
    expect((field('Restore Compose').element as HTMLTextAreaElement).value).toBe('')
  })

  it('handles missing configuration and expires the session on a rejected lookup', async () => {
    const { wrapper, api, field, load } = await open()
    await field('Original host').setValue(failoverTarget.id)
    await field('Original app ID').setValue('gone')
    api.getBackupConfig.mockRejectedValueOnce(new ApiError('Supply Compose', 404)).mockRejectedValueOnce(new ApiError('Expired', 401))
    await load()
    expect(wrapper.text()).toContain('Supply Compose')
    await load()
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
    await field('Restore Compose').setValue(compose)
    await load()
    await wrapper.get('[role="switch"]').trigger('click')
    expect(field('floatlab/demo/data').text()).toContain('fl-0J8F40')
    await field('Original host').setValue(node.id)
    expect(field('Restore snapshot').attributes('disabled')).toBeDefined()
  })

  it('stops after a stale configuration lookup if the user leaves the screen', async () => {
    const { wrapper, api, field, load } = await open()
    await field('Original host ID').setValue('old')
    await field('Original app ID').setValue('gone')
    const pending = Promise.withResolvers<string>()
    api.getBackupConfig.mockReturnValueOnce(pending.promise)
    await load()
    wrapper.unmount()
    pending.resolve(compose)
    await flushPromises()
    expect(api.listBackups).not.toHaveBeenCalled()
  })
})
