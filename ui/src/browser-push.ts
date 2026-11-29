import { idempotencyKey, type NotificationSettingsApi } from '@floatlab/client'

export function browserPushAvailable(): boolean {
  return window.isSecureContext && 'Notification' in window && 'serviceWorker' in navigator && 'PushManager' in window
}

export async function enableBrowserPush(api: NotificationSettingsApi, name: string): Promise<void> {
  if (!browserPushAvailable()) throw new Error('Browser push requires HTTPS (or localhost) and a browser with Push support.')
  // Permission is requested only from the explicit Enable browser push action.
  if (await Notification.requestPermission() !== 'granted') throw new Error('Notification permission was not granted. Check this site’s browser permissions.')
  const { public_key } = await api.getPushKey()
  const key = Uint8Array.from(atob(public_key.replace(/-/g, '+').replace(/_/g, '/')), character => character.charCodeAt(0))
  await navigator.serviceWorker.register('/floatlab-push.js', { scope: '/' })
  const registration = await navigator.serviceWorker.ready
  const subscription = await registration.pushManager.getSubscription() ?? await registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key })
  await api.subscribePush(name.trim() || 'This browser', subscription.toJSON(), idempotencyKey())
}

export async function disableBrowserPush(api: NotificationSettingsApi): Promise<void> {
  const registration = await navigator.serviceWorker.getRegistration('/')
  const subscription = await registration?.pushManager.getSubscription()
  if (!subscription) return
  await api.unsubscribePush(subscription.endpoint, idempotencyKey())
  if (!await subscription.unsubscribe()) throw new Error('The browser could not remove its local Push subscription. Try disabling again.')
}
