import {afterEach,beforeEach,expect,it,vi} from 'vitest'
import type {NotificationSettingsApi} from '@floatlab/client'
import {browserPushAvailable,enableBrowserPush,disableBrowserPush} from './browser-push'
let subscription: {endpoint:string;toJSON:ReturnType<typeof vi.fn>;unsubscribe:ReturnType<typeof vi.fn>}
let api:NotificationSettingsApi
let manager:{getSubscription:ReturnType<typeof vi.fn>;subscribe:ReturnType<typeof vi.fn>}
beforeEach(() => {
  subscription = {endpoint:'https://push.example/subscription',toJSON:vi.fn(() => ({endpoint:'https://push.example/subscription',keys:{auth:'auth',p256dh:'key'}})),unsubscribe:vi.fn().mockResolvedValue(true)}
  manager = {getSubscription:vi.fn().mockResolvedValue(null),subscribe:vi.fn().mockResolvedValue(subscription)}
  const registration = {pushManager:manager}
  vi.stubGlobal('isSecureContext',true)
  vi.stubGlobal('Notification',{requestPermission:vi.fn().mockResolvedValue('granted')})
  vi.stubGlobal('PushManager',class {})
  Object.defineProperty(navigator,'serviceWorker',{value:{register:vi.fn().mockResolvedValue(registration),ready:Promise.resolve(registration),getRegistration:vi.fn().mockResolvedValue(registration)},configurable:true})
  api = {getPushKey:vi.fn().mockResolvedValue({public_key:'AQID'}),subscribePush:vi.fn().mockResolvedValue({}),unsubscribePush:vi.fn().mockResolvedValue(undefined)} as unknown as NotificationSettingsApi
})
afterEach(() => {vi.unstubAllGlobals();delete (navigator as unknown as {serviceWorker?:unknown}).serviceWorker})
it('requests permission only on enable, subscribes with VAPID, and saves the endpoint', async () => {
  expect(browserPushAvailable()).toBe(true)
  expect(Notification.requestPermission).not.toHaveBeenCalled()
  await enableBrowserPush(api,'Laptop')
  expect(Notification.requestPermission).toHaveBeenCalledOnce()
  expect(navigator.serviceWorker.register).toHaveBeenCalledWith('/floatlab-push.js',{scope:'/'})
  expect(manager.subscribe).toHaveBeenCalledWith({userVisibleOnly:true,applicationServerKey:new Uint8Array([1,2,3])})
  expect(api.subscribePush).toHaveBeenCalledWith('Laptop',expect.objectContaining({endpoint:subscription.endpoint}),expect.any(String))
})
it('reuses an existing subscription and supplies a default name', async () => {
  manager.getSubscription.mockResolvedValue(subscription)
  await enableBrowserPush(api,' ')
  expect(manager.subscribe).not.toHaveBeenCalled()
  expect(api.subscribePush).toHaveBeenCalledWith('This browser',expect.objectContaining({endpoint:subscription.endpoint}),expect.any(String))
})
it('reports insecure contexts and denied permission without subscribing', async () => {
  vi.stubGlobal('isSecureContext',false)
  await expect(enableBrowserPush(api,'Laptop')).rejects.toThrow('requires HTTPS')
  vi.stubGlobal('isSecureContext',true)
  vi.mocked(Notification.requestPermission).mockResolvedValue('denied')
  await expect(enableBrowserPush(api,'Laptop')).rejects.toThrow('permission was not granted')
  expect(api.subscribePush).not.toHaveBeenCalled()
})
it('removes server delivery before unsubscribing this browser', async () => {
  manager.getSubscription.mockResolvedValue(subscription)
  await disableBrowserPush(api)
  expect(api.unsubscribePush).toHaveBeenCalledWith(subscription.endpoint,expect.any(String))
  expect(subscription.unsubscribe).toHaveBeenCalledOnce()
  expect(vi.mocked(api.unsubscribePush).mock.invocationCallOrder[0]).toBeLessThan(subscription.unsubscribe.mock.invocationCallOrder[0]!)
  subscription.unsubscribe.mockResolvedValue(false)
  await expect(disableBrowserPush(api)).rejects.toThrow('could not remove')
})
it('does nothing when the browser has no subscription and preserves a subscription on server failure', async () => {
  await disableBrowserPush(api)
  expect(api.unsubscribePush).not.toHaveBeenCalled()
  manager.getSubscription.mockResolvedValue(subscription)
  vi.mocked(api.unsubscribePush).mockRejectedValue(new Error('Offline'))
  await expect(disableBrowserPush(api)).rejects.toThrow('Offline')
  expect(subscription.unsubscribe).not.toHaveBeenCalled()
})
