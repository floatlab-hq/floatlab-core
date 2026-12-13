import { userEvent, within } from 'storybook/test'
import type { Meta, StoryObj } from '@storybook/vue3-vite'
import type { Node, Stack } from '@floatlab/client'
import BackupTargets from './BackupTargets.vue'
const meta = { title: '2. Pattern/BackupTargets', component: BackupTargets, args: { stacks: [], nodes: [], api: { listBackupTargets: async () => [], putBackupTarget: async () => { throw new Error('Preview only') }, removeBackupTarget: async () => ({}), triggerReplication: async () => ({}), listReplication: async () => [] } } } satisfies Meta<typeof BackupTargets>
export default meta
export const Empty: StoryObj<typeof meta> = {}
export const RestoreBackup: StoryObj<typeof meta> = { args: { stacks: [{id:'app', name:'demo', primary_node:'a'}] as Stack[], nodes: [{id:'a', name:'Alpha'}, {id:'b', name:'Beta'}] as Node[], api: {...meta.args.api, getBackupConfig: async () => 'name: demo\nservices:\n  app:\n    image: alpine\n    volumes: ["./data:/data"]\n', listBackups: async () => [{name:'fl-0J8F40', dataset:'floatlab/backups/a/floatlab/demo/data', node_id:'b', used_bytes:1024, created_at:'2026-11-01T00:00:00Z'}], restoreBackup: async () => ({state:'pending'})} } }

export const Monitoring: StoryObj<typeof meta> = {
  args: {
    stacks: [{ id: 'app', name: 'demo', primary_node: 'a' }] as Stack[],
    nodes: [{ id: 'a', name: 'Alpha' }, { id: 'b', name: 'Beta' }] as Node[],
    api: { ...meta.args.api, request: async () => ({ dataset: 'floatlab/demo/data', dest_node_id: 'b', source_node_id: 'a', dest_dataset: 'floatlab/backups/a/floatlab/demo/data', source_guid: '987654321', dest_guid: '987654322', snapshot: 'fl-000001', readonly: true, mountpoint: 'none', backup_source: 'a', verified: false }), listBackupTargets: async () => [{
      stack_id: 'app', node_id: 'b', dataset: 'floatlab/demo/data', source_node_id: 'a', local_policy: 'h/24',
      enabled: true, cleanup_pending: false, schedule: 'h/24', monitoring_policy: { warning_age_seconds: 7200 },
    }] },
  },
}

export const MismatchedReplica: StoryObj<typeof meta> = {
  ...Monitoring,
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Verify replica' }))
  },
}
