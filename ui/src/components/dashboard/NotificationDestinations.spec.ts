import {enableAutoUnmount,flushPromises,mount} from '@vue/test-utils'
import {afterEach,expect,it,vi} from 'vitest'
import type {NotificationSettingsApi,NotificationDestination} from '@floatlab/client'
import NotificationDestinations from './NotificationDestinations.vue'
import {enableBrowserPush,disableBrowserPush} from '../../browser-push'
vi.mock('../../browser-push',() => ({browserPushAvailable:() => true,enableBrowserPush:vi.fn().mockResolvedValue(undefined),disableBrowserPush:vi.fn().mockResolvedValue(undefined)}))
enableAutoUnmount(afterEach)
afterEach(() => vi.clearAllMocks())
const destination:NotificationDestination = {id:'ops',name:'Operations',provider:'ntfy',enabled:true,configured:true}
function fixture():NotificationSettingsApi {
  return {listDestinations:vi.fn().mockResolvedValue([destination]),listDeliveries:vi.fn().mockResolvedValue([{notification_id:'notice',destination_id:'ops',state:'pending',attempts:2,last_error:'Retry pending'}]),saveDestination:vi.fn().mockResolvedValue(destination),deleteDestination:vi.fn().mockResolvedValue(undefined),testDestination:vi.fn().mockResolvedValue({status:'sent'}),getPushKey:vi.fn(),subscribePush:vi.fn(),unsubscribePush:vi.fn()}
}
const click = async (wrapper:ReturnType<typeof mount>, text:string) => {await wrapper.findAll('button').find(button => button.text() === text)!.trigger('click');await flushPromises()}
it('shows all providers, stored destinations, and delivery retry state', async () => {
  const wrapper = mount(NotificationDestinations,{props:{api:fixture()}})
  await flushPromises()
  for (const label of ['HTTP webhook','Google Chat','Home Assistant','Web Browser Push','Discord','ntfy','Telegram','Slack','Pushover','Matrix','Apprise']) expect(wrapper.get('select').text()).toContain(label)
  expect(wrapper.text()).toContain('Operations · pending · 2 attempts')
  expect(wrapper.text()).toContain('Retry pending')
  expect(enableBrowserPush).not.toHaveBeenCalled()
})
it('creates provider connections and preserves write-only credentials when editing', async () => {
  const api = fixture()
  const wrapper = mount(NotificationDestinations,{props:{api}})
  await flushPromises()
  await wrapper.get('#notification-name').setValue('Telegram ops')
  await wrapper.get('#notification-provider').setValue('telegram')
  await wrapper.get('#notification-token').setValue('secret-bot-token')
  await wrapper.get('#notification-chat_id').setValue('12345')
  await wrapper.get('form').trigger('submit');await flushPromises()
  expect(api.saveDestination).toHaveBeenCalledWith(undefined,{name:'Telegram ops',provider:'telegram',enabled:true,config:{token:'secret-bot-token',chat_id:'12345'}},expect.any(String))
  await click(wrapper,'Edit Operations')
  expect(wrapper.find('#notification-token').exists()).toBe(false)
  await wrapper.get('#notification-name').setValue('Operations renamed')
  await wrapper.get('form').trigger('submit');await flushPromises()
  expect(api.saveDestination).toHaveBeenLastCalledWith('ops',{name:'Operations renamed',provider:'ntfy',enabled:true},expect.any(String))
  expect(wrapper.html()).not.toContain('secret-bot-token')
})
it('replaces a complete connection only after the explicit switch', async () => {
  const api = fixture()
  const wrapper = mount(NotificationDestinations,{props:{api}})
  await flushPromises();await click(wrapper,'Edit Operations')
  await wrapper.get('[aria-label="Replace connection details"]').trigger('click')
  await wrapper.get('#notification-url').setValue('https://ntfy.example')
  await wrapper.get('#notification-topic').setValue('ops')
  await wrapper.get('form').trigger('submit');await flushPromises()
  expect(api.saveDestination).toHaveBeenLastCalledWith('ops',expect.objectContaining({config:{url:'https://ntfy.example',topic:'ops'}}),expect.any(String))
})
it('sends tests only explicitly, deletes destinations, and refreshes deliveries', async () => {
  const api = fixture()
  const wrapper = mount(NotificationDestinations,{props:{api}})
  await flushPromises()
  expect(api.testDestination).not.toHaveBeenCalled()
  await click(wrapper,'Send test to Operations')
  expect(api.testDestination).toHaveBeenCalledWith('ops',expect.any(String))
  expect(wrapper.text()).toContain('Test sent to Operations.')
  await click(wrapper,'Delete Operations')
  expect(api.deleteDestination).toHaveBeenCalledWith('ops',expect.any(String))
  await click(wrapper,'Refresh delivery history')
  expect(api.listDeliveries).toHaveBeenCalled()
})
it('enables and disables browser push by explicit actions and surfaces server errors', async () => {
  const api = fixture()
  const wrapper = mount(NotificationDestinations,{props:{api}})
  await flushPromises();await wrapper.get('#notification-provider').setValue('web_push')
  await click(wrapper,'Enable browser push')
  expect(enableBrowserPush).toHaveBeenCalledWith(api,'')
  await click(wrapper,'Disable push on this browser')
  expect(disableBrowserPush).toHaveBeenCalledWith(api)
  vi.mocked(api.listDestinations).mockRejectedValueOnce(new Error('Settings offline'))
  await click(wrapper,'Refresh delivery history')
  expect(wrapper.get('[role=alert]').text()).toBe('Settings offline')
})
it('edits a saved browser destination without changing its encrypted subscription', async () => {
  const api = fixture()
  vi.mocked(api.listDestinations).mockResolvedValue([{...destination,provider:'web_push'}])
  const wrapper = mount(NotificationDestinations,{props:{api}})
  await flushPromises();await click(wrapper,'Edit Operations')
  await wrapper.get('#notification-name').setValue('Work laptop')
  await wrapper.get('[aria-label="Destination enabled"]').trigger('click')
  await wrapper.get('form').trigger('submit');await flushPromises()
  expect(api.saveDestination).toHaveBeenCalledWith('ops',{name:'Work laptop',provider:'web_push',enabled:false},expect.any(String))
  expect(enableBrowserPush).not.toHaveBeenCalled()
})
