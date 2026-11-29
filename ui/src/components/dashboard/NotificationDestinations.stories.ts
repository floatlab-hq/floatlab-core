import type { Meta, StoryObj } from '@storybook/vue3-vite'
import type { NotificationSettingsApi } from '@floatlab/client'
import NotificationDestinations from './NotificationDestinations.vue'
const api: NotificationSettingsApi = {
  listDestinations:async () => [{id:'ops',name:'Operations',provider:'ntfy',enabled:true,configured:true}],
  saveDestination:async (id, value) => ({...value,id:id ?? 'new',configured:true}),
  deleteDestination:async () => {},testDestination:async () => ({status:'sent'}),listDeliveries:async () => [{destination_id:'ops',notification_id:'notice',state:'sent',attempts:1}],
  getPushKey:async () => ({public_key:''}),subscribePush:async name => ({id:'browser',name,provider:'web_push',enabled:true,configured:true}),unsubscribePush:async () => {},
}
const meta: Meta<typeof NotificationDestinations> = {title:'2. Pattern/Notification Destinations',component:NotificationDestinations,args:{api}}
export default meta
export const Configured: StoryObj<typeof meta> = {}
export const Empty: StoryObj<typeof meta> = {args:{api:{...api,listDestinations:async () => [],listDeliveries:async () => []}}}
export const FailedDelivery: StoryObj<typeof meta> = {args:{api:{...api,listDeliveries:async () => [{destination_id:'ops',notification_id:'notice',state:'pending',attempts:2,last_error:'Destination temporarily unavailable'}]}}}
export const Unavailable: StoryObj<typeof meta> = {args:{api:{...api,listDestinations:async () => {throw new Error('Notification settings unavailable')}}}}
