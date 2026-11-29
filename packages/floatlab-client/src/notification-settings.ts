import type { HttpApi } from './types';

export type NotificationProvider = 'webhook' | 'google_chat' | 'home_assistant' | 'web_push' | 'discord' | 'ntfy' | 'telegram' | 'slack' | 'pushover' | 'matrix' | 'apprise';
export type NotificationDestination = { id: string; name: string; provider: NotificationProvider; enabled: boolean; configured: boolean; created_at?: string; updated_at?: string };
export type NotificationDestinationWrite = { name: string; provider: NotificationProvider; enabled: boolean; config?: Record<string, string> };
export type NotificationDelivery = { destination_id: string; notification_id: string; state: string; attempts: number; error?: string; last_error?: string; created_at?: string };
export interface NotificationSettingsApi {
  listDestinations(): Promise<NotificationDestination[]>;
  saveDestination(id: string | undefined, destination: NotificationDestinationWrite, key: string): Promise<NotificationDestination>;
  deleteDestination(id: string, key: string): Promise<void>;
  testDestination(id: string, key: string): Promise<unknown>;
  listDeliveries(): Promise<NotificationDelivery[]>;
  getPushKey(): Promise<{ public_key: string }>;
  subscribePush(name: string, subscription: PushSubscriptionJSON, key: string): Promise<NotificationDestination>;
  unsubscribePush(endpoint: string, key: string): Promise<void>;
}

export function notificationSettingsApi(api: HttpApi): NotificationSettingsApi {
  const request = <T>(path: string, method = 'GET', body?: unknown, key?: string) => api.request(path, {
    method, headers: key ? { 'idempotency-key': key } : undefined,
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  }) as Promise<T>;
  const destination = (id: string) => `/notification-destinations/${encodeURIComponent(id)}`;
  return {
    listDestinations: () => request('/notification-destinations'),
    saveDestination: (id, value, key) => request(id ? destination(id) : '/notification-destinations', id ? 'PUT' : 'POST', value, key),
    deleteDestination: (id, key) => request(destination(id), 'DELETE', undefined, key),
    testDestination: (id, key) => request(`${destination(id)}/test`, 'POST', undefined, key),
    listDeliveries: () => request('/notification-deliveries'),
    getPushKey: () => request('/notification-push/key'),
    subscribePush: (name, subscription, key) => request('/notification-push/subscriptions', 'POST', { name, subscription }, key),
    unsubscribePush: (endpoint, key) => request('/notification-push/subscriptions', 'DELETE', { endpoint }, key),
  };
}
