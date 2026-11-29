<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { idempotencyKey, type NotificationDestination, type NotificationProvider, type NotificationDelivery, type NotificationSettingsApi } from '@floatlab/client'
import { browserPushAvailable, enableBrowserPush, disableBrowserPush } from '../../browser-push'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import UiSwitch from '../UiSwitch.vue'

const props = defineProps<{ api: NotificationSettingsApi }>()
const destinations = ref<NotificationDestination[]>([])
const deliveries = ref<NotificationDelivery[]>([])
const selected = ref('')
const name = ref('')
const provider = ref<NotificationProvider>('webhook')
const enabled = ref(true)
const replaceConfig = ref(false)
const config = ref<Record<string, string>>({})
const busy = ref(false)
const error = ref('')
const message = ref('')
const pushAvailable = browserPushAvailable()
let active = true
const providers: { value: NotificationProvider; label: string }[] = [
  {value:'webhook',label:'HTTP webhook'}, {value:'google_chat',label:'Google Chat'}, {value:'home_assistant',label:'Home Assistant'}, {value:'web_push',label:'Web Browser Push'}, {value:'discord',label:'Discord'}, {value:'ntfy',label:'ntfy'}, {value:'telegram',label:'Telegram'}, {value:'slack',label:'Slack'}, {value:'pushover',label:'Pushover'}, {value:'matrix',label:'Matrix'}, {value:'apprise',label:'Apprise'},
]
type ConnectionField = { key: string; label: string; required?: boolean; secret?: boolean; help?: string }
const url: ConnectionField = { key:'url',label:'Endpoint URL',required:true }
const token: ConnectionField = { key:'token',label:'Token',secret:true }
const connectionFields: Record<Exclude<NotificationProvider,'web_push'>, ConnectionField[]> = {
  webhook: [url, {...token,label:'Bearer token (optional)'}],
  google_chat: [{...url,label:'Google Chat webhook URL'}],
  home_assistant: [{...url,help:'Full notify service URL, for example https://ha.example/api/services/notify/notify'}, {...token,label:'Long-lived access token',required:true}],
  discord: [{...url,label:'Discord webhook URL'}],
  ntfy: [{...url,label:'Server URL',help:'For example https://ntfy.sh'}, {key:'topic',label:'Topic',required:true}, {...token,label:'Access token (optional)'}],
  telegram: [{...token,label:'Bot token',required:true}, {key:'chat_id',label:'Chat ID',required:true}],
  slack: [{...url,label:'Slack incoming webhook URL'}],
  pushover: [{...token,label:'Application token',required:true}, {key:'user',label:'User or group key',secret:true,required:true}],
  matrix: [{...url,label:'Homeserver URL'}, {...token,label:'Access token',required:true}, {key:'room_id',label:'Room ID',required:true}],
  apprise: [{...url,label:'Apprise notify endpoint',help:'Full /notify or /notify/{key} endpoint'}, {key:'urls',label:'Notification URLs (optional)',secret:true}, {...token,label:'Bearer token (optional)'}],
}
const fields = computed(() => provider.value === 'web_push' ? [] : connectionFields[provider.value])
const connectionRequired = computed(() => !selected.value || replaceConfig.value)
const providerLabel = (value: NotificationProvider) => providers.find(option => option.value === value)?.label ?? value
function fail(cause: unknown) { if (active) error.value = cause instanceof Error ? cause.message : 'Notification settings unavailable' }
async function refresh() {
  const [saved, history] = await Promise.all([props.api.listDestinations(), props.api.listDeliveries()])
  if (active) { destinations.value = saved; deliveries.value = history }
}
function edit(destination?: NotificationDestination) {
  selected.value = destination?.id ?? ''; name.value = destination?.name ?? ''; provider.value = destination?.provider ?? 'webhook'; enabled.value = destination?.enabled ?? true
  config.value = {}; replaceConfig.value = false; error.value = ''; message.value = ''
}
async function perform(action?: () => Promise<void>) {
  if (busy.value) return
  busy.value = true; error.value = ''; message.value = ''
  try { await action?.(); await refresh() } catch (cause) { fail(cause) }
  finally { if (active) busy.value = false }
}
async function save() {
  if (!name.value.trim() || provider.value === 'web_push' && !selected.value) return
  await perform(async () => {
    const value = { name:name.value.trim(), provider:provider.value, enabled:enabled.value, ...(provider.value !== 'web_push' && connectionRequired.value ? {config:Object.fromEntries(Object.entries(config.value).filter(([,value]) => value !== ''))} : {}) }
    const destination = await props.api.saveDestination(selected.value || undefined, value, idempotencyKey())
    if (active) { edit(destination); message.value = 'Destination saved. Existing notification history is not resent.' }
  })
}
async function test(destination: NotificationDestination) {
  await perform(async () => { await props.api.testDestination(destination.id, idempotencyKey()); if (active) message.value = `Test sent to ${destination.name}.` })
}
async function remove(destination: NotificationDestination) {
  await perform(async () => { await props.api.deleteDestination(destination.id, idempotencyKey()); if (active) { if (selected.value === destination.id) edit(); message.value = 'Destination deleted.' } })
}
async function push(enable: boolean) {
  await perform(async () => {
    if (enable) await enableBrowserPush(props.api, name.value)
    else await disableBrowserPush(props.api)
    if (active) message.value = enable ? 'Browser push enabled.' : 'Browser push disabled on this device.'
  })
}
onMounted(() => { void perform() })
onBeforeUnmount(() => { active = false })
</script>
<template>
  <section class="notification-settings" aria-label="Notification destinations">
    <p>Destinations deliver new notifications from this appliance. Connection details are encrypted and are never returned by the API.</p>
    <ul class="destination-list">
      <li v-for="destination in destinations" :key="destination.id">
        <span>{{ destination.name }} · {{ providerLabel(destination.provider) }} · {{ destination.enabled ? 'Enabled' : 'Disabled' }}</span>
        <UiButton variant="ghost" :disabled="busy" @click="edit(destination)">Edit {{ destination.name }}</UiButton>
        <UiButton :disabled="busy || !destination.enabled" @click="test(destination)">Send test to {{ destination.name }}</UiButton>
        <UiButton variant="ghost" :disabled="busy" @click="remove(destination)">Delete {{ destination.name }}</UiButton>
      </li>
    </ul>
    <p v-if="!destinations.length && !busy">No notification destinations configured.</p>
    <UiButton v-if="selected" :disabled="busy" @click="edit()">Add destination</UiButton>
    <form class="destination-form" @submit.prevent="save">
      <label for="notification-name">Name</label><UiInput id="notification-name" v-model="name" variant="field" :required="provider !== 'web_push'" :disabled="busy" />
      <label for="notification-provider">Provider</label><UiSelect id="notification-provider" v-model="provider" :options="providers" :disabled="busy || Boolean(selected)" required @change="config = {}" />
      <template v-if="provider === 'web_push'">
        <p>Enable notifications explicitly on each browser. HTTPS (or localhost), permission, and browser Push support are required.</p>
        <p v-if="!pushAvailable" role="status">Browser push is unavailable here. Open FloatLab over HTTPS in a supported browser.</p>
        <UiButton :disabled="busy || !pushAvailable" @click="push(true)">Enable browser push</UiButton>
        <UiButton :disabled="busy || !pushAvailable" @click="push(false)">Disable push on this browser</UiButton>
        <template v-if="selected">
          <UiSwitch v-model="enabled" label="Destination enabled" :disabled="busy" />
          <UiButton variant="primary" type="submit" :disabled="busy || !name.trim()">Save destination</UiButton>
        </template>
      </template>
      <template v-else>
        <UiSwitch v-model="enabled" label="Destination enabled" :disabled="busy" />
        <template v-if="selected"><p>Saved connection details are hidden. Leave them unchanged or replace the complete connection.</p><UiSwitch v-model="replaceConfig" label="Replace connection details" :disabled="busy" /></template>
        <template v-if="connectionRequired">
          <template v-for="field in fields" :key="field.key">
            <label :for="`notification-${field.key}`">{{ field.label }}</label>
            <UiInput :id="`notification-${field.key}`" v-model="config[field.key]" variant="field" :type="field.secret ? 'password' : field.key === 'url' ? 'url' : 'text'" :required="field.required" :disabled="busy" autocomplete="off" />
            <small v-if="field.help">{{ field.help }}</small>
          </template>
        </template>
        <UiButton variant="primary" type="submit" :disabled="busy || !name.trim()">{{ selected ? 'Save destination' : 'Add destination' }}</UiButton>
      </template>
    </form>
    <p v-if="message" role="status">{{ message }}</p><p v-if="error" role="alert">{{ error }}</p>
    <h3>Recent deliveries</h3>
    <UiButton :disabled="busy" @click="perform()">Refresh delivery history</UiButton>
    <ul class="destination-list"><li v-for="delivery in deliveries" :key="`${delivery.notification_id}:${delivery.destination_id}`">{{ destinations.find(item => item.id === delivery.destination_id)?.name ?? delivery.destination_id }} · {{ delivery.state }} · {{ delivery.attempts }} attempts<span v-if="delivery.last_error || delivery.error"> · {{ delivery.last_error || delivery.error }}</span></li></ul>
    <p v-if="!deliveries.length">No delivery attempts yet.</p>
  </section>
</template>
<style scoped>
.notification-settings, .destination-form { display: grid; gap: 12px; justify-items: start; min-width: 0; }
.destination-list { list-style: none; padding: 0; margin: 0; width: 100%; }
.destination-list li { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 12px 0; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
.notification-settings p, .notification-settings small { overflow-wrap: anywhere; }
[role="alert"] { color: var(--status-error); }
</style>
