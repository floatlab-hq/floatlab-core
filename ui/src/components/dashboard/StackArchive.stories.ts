import type { Meta, StoryObj } from '@storybook/vue3-vite'
import StackArchive from './StackArchive.vue'
const api = {
  exportStackArchive: async () => new Response('archive'),
  importStackArchive: async () => ({operation_id:'import-example',stack_id:'imported-app',status:'pending'}),
  getOperation: async () => ({operation_id:'import-example',actor:'admin',state:'succeeded' as const,checkpoint:'succeeded',action:'import',created_at:'2026-11-25T00:00:00Z',updated_at:'2026-11-25T00:00:00Z'}),
}
const meta: Meta<typeof StackArchive> = { title:'2. Pattern/Stack Archive',component:StackArchive,args:{api} }
export default meta
export const Import: StoryObj<typeof meta> = {}
export const Export: StoryObj<typeof meta> = {args:{stack:{id:'app',name:'photos',state:'Stopped'}}}
export const ExportTerminated: StoryObj<typeof meta> = {args:{stack:{id:'app',name:'photos',state:'Terminated'}}}
export const RunningApp: StoryObj<typeof meta> = {args:{stack:{id:'app',name:'photos',state:'RunningPrimary'}}}
export const ImportError: StoryObj<typeof meta> = {args:{api:{...api,importStackArchive:async () => {throw new Error('An app with this name already exists')}}}}
