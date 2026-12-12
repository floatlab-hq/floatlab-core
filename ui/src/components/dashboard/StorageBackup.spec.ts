import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type BackupRestoreApi, type HttpApi } from '@floatlab/client'
import { node, stack, failoverTarget } from '../../dashboard/live-fixtures'
import StorageBackup from './StorageBackup.vue'

enableAutoUnmount(afterEach)
const datasets = ['floatlab/plex/data', 'floatlab/plex/cache']
const props = { stack, nodes: [node, failoverTarget], nodeId: failoverTarget.id, datasets }
const snapshot = { name: 'fl-0J8F40', dataset: 'floatlab/backups/node-1/plex/data', created_at: node.created_at, used: 2048 }
const compose = 'name: plex\nservices:\n  app:\n    image: alpine\n    volumes: ["./data:/data", "./cache:/cache"]\n'
const restore = '[aria-label="Restore floatlab/plex/data@fl-0J8F40 as new app"]'
const apiFixture = () => ({
  request: vi.fn<HttpApi['request']>(),
  listBackups: vi.fn<BackupRestoreApi['listBackups']>().mockResolvedValue([{ ...snapshot, used_bytes: 2048, node_id: failoverTarget.id }]),
  getBackupConfig: vi.fn<BackupRestoreApi['getBackupConfig']>().mockResolvedValue(compose),
  restoreBackup: vi.fn<BackupRestoreApi['restoreBackup']>().mockResolvedValue({ operation_id: 'job' }),
})

describe('Storage backup inventory', () => {
  it('loads once per original dataset, shows holds and unique space newest first, and offers only supported actions', async () => {
    const request = vi.fn<HttpApi['request']>().mockResolvedValue([
      { ...snapshot, holds: ['backup'], hold_targets: [node.id], transfer_targets: ['remote'], purpose: 'replication' },
      { ...snapshot, name: 'manual', created_at: '2026-02-04T00:00:00Z', used: 0 },
    ])
    const wrapper = mount(StorageBackup, { props: { ...props, api: { request }, datasets: [datasets[0], datasets[0]] } })
    expect(wrapper.text()).toContain('Loading backup snapshots')
    await flushPromises()
    expect(request).toHaveBeenCalledExactlyOnceWith('/storage/backups?node_id=node-2&source_node_id=node-1&dataset=floatlab%2Fplex%2Fdata')
    expect(wrapper.get('li').text()).toContain('manual')
    expect(wrapper.get('time').attributes('datetime')).toBe('2026-02-04T00:00:00Z')
    expect(wrapper.text()).toContain('0 B unique')
    expect(wrapper.text()).toContain('2 KiB unique')
    expect(wrapper.text()).toContain('Holds · backup')
    expect(wrapper.text()).toContain('Held for · lab-alpha')
    expect(wrapper.text()).toContain('Transferring to · remote')
    expect(wrapper.text()).toContain('replication')
    expect(wrapper.text()).not.toContain('Delete')
    expect(wrapper.findAll('li button')).toHaveLength(1)
  })

  it('keeps successful mounts when another fails, retries on demand and skips absent mounts', async () => {
    const api = apiFixture()
    api.listBackups.mockRejectedValueOnce(new Error('Host offline'))
    const wrapper = mount(StorageBackup, { props: { ...props, api } })
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe('Host offline')
    expect(wrapper.text()).toContain('2 KiB unique')
    expect(api.request).not.toHaveBeenCalled()
    api.listBackups.mockResolvedValueOnce([]).mockRejectedValueOnce('error')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('No backup snapshots')
    expect(wrapper.text()).toContain('Backup inventory unavailable')
    await wrapper.setProps({ datasets: [] })
    await flushPromises()
    expect(wrapper.text()).toContain('No writable mounts')
    expect(api.listBackups).toHaveBeenCalledTimes(4)
  })

  it('distinguishes unavailable metadata from zero space and handles null inventory', async () => {
    const request = vi.fn<HttpApi['request']>().mockResolvedValueOnce([{ name: 'legacy' }]).mockResolvedValueOnce(null)
    const wrapper = mount(StorageBackup, { props: { ...props, api: { request } } })
    await flushPromises()
    expect(wrapper.text()).toContain('Date unavailable')
    expect(wrapper.text()).toContain('Unique space unavailable')
    expect(wrapper.text()).toContain('No backup snapshots')
  })

  it('uses the backup host label and removes all restore actions when the app becomes a cached replica', async () => {
    const api = apiFixture()
    const wrapper = mount(StorageBackup, { props: { ...props, api } })
    await flushPromises()
    expect(wrapper.text()).toContain('Backup snapshots on lab-beta')
    await wrapper.get(restore).trigger('click')
    await flushPromises()
    await wrapper.setProps({ stack: { ...stack, replica: true } })
    await flushPromises()
    expect(wrapper.text()).toContain('Read only')
    expect(wrapper.text()).toContain(snapshot.name)
    expect(wrapper.text()).not.toContain('Restore')
    expect(api.restoreBackup).not.toHaveBeenCalled()
  })

  it('ignores stale responses, detects a changed backup host and reports authorization failure once', async () => {
    const delayed = Promise.withResolvers<never>()
    const request = vi.fn<HttpApi['request']>().mockReturnValueOnce(delayed.promise).mockResolvedValue([snapshot])
    const wrapper = mount(StorageBackup, { props: { ...props, api: { request }, datasets: [datasets[0]] } })
    await wrapper.setProps({ nodeId: 'new' })
    await flushPromises()
    delayed.reject(new ApiError('Expired', 401))
    await flushPromises()
    expect(wrapper.emitted('unauthorized')).toBeUndefined()
    expect(wrapper.text()).toContain('2 KiB unique')
    request.mockRejectedValue(new ApiError('Expired', 401))
    await wrapper.setProps({ datasets })
    await flushPromises()
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
  })

  it('backs out without submitting, then restores a separate app after explicit confirmation via the HTTP fallback', async () => {
    const request = vi.fn<HttpApi['request']>().mockImplementation(async path => {
      if (path === '/storage/backups/config?stack_id=stack-1') return compose
      if (path === '/storage/backups/restore') return { operation_id: 'op-id' }
      return [snapshot]
    })
    const wrapper = mount(StorageBackup, { props: { ...props, api: { request } } })
    await flushPromises()
    await wrapper.get(restore).trigger('click')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/storage/backups/config?stack_id=stack-1', { headers: { accept: 'application/yaml' } })
    expect(wrapper.get<HTMLSelectElement>('[aria-label="Restore snapshot"]').element.value).toBe(snapshot.name)
    await wrapper.get('button').trigger('click')
    expect(request.mock.calls.some(([path]) => path === '/storage/backups/restore')).toBe(false)
    await wrapper.get(restore).trigger('click')
    await flushPromises()
    await wrapper.get('[aria-label="Restore destination node"]').setValue(node.id)
    await wrapper.get('[aria-label="Restored app name"]').setValue('clone')
    await wrapper.get('[aria-label="Restore and start"]').trigger('click')
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/storage/backups/restore', expect.objectContaining({ method: 'POST', headers: { 'idempotency-key': expect.any(String) } }))
    expect(JSON.parse(String(request.mock.calls.at(-1)?.[1]?.body))).toEqual({
      name: 'clone', source_node_id: node.id, backup_node_id: failoverTarget.id, destination_node_id: node.id,
      compose_file: compose, snapshots: datasets.map(dataset => ({ dataset, snapshot: snapshot.name })),
    })
    expect(wrapper.emitted('restored')).toHaveLength(1)
  })

  it('rechecks missing mounts and forwards restore authorization failures from the typed client', async () => {
    const api = apiFixture()
    const wrapper = mount(StorageBackup, { props: { ...props, api, datasets: [datasets[0]] } })
    await flushPromises()
    api.listBackups.mockResolvedValueOnce([{ ...snapshot, used_bytes: 2048, node_id: failoverTarget.id }]).mockResolvedValueOnce([])
    await wrapper.get(restore).trigger('click')
    await flushPromises()
    await wrapper.get('[aria-label="Restore destination node"]').setValue(node.id)
    await wrapper.get('[aria-label="Restored app name"]').setValue('clone')
    expect(wrapper.get('[aria-label="Restore and start"]').attributes('disabled')).toBeDefined()
    expect(api.restoreBackup).not.toHaveBeenCalled()
    await wrapper.findAll('button').find(button => button.text() === 'Load restore points')!.trigger('click')
    await flushPromises()
    api.restoreBackup.mockRejectedValueOnce(new ApiError('Unauthorized', 401))
    await wrapper.get('[aria-label="Restore and start"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('unauthorized')).toHaveLength(1)
    expect(api.request).not.toHaveBeenCalled()
  })
})
