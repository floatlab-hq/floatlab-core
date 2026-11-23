<script setup lang="ts">
import { ref } from 'vue'
import { ApiError, type LabDNSRequest, type LabDNSStatus } from '@floatlab/client'
import DetailPanel from '../DetailPanel.vue'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import UiSwitch from '../UiSwitch.vue'

const props = defineProps<{ status: LabDNSStatus; save: (request: LabDNSRequest) => Promise<LabDNSStatus> }>()
const emit = defineEmits<{ close: []; saved: [LabDNSStatus]; unauthorized: [] }>()
const providers = [{ value: 'cloudflare', label: 'Cloudflare' }, { value: 'digitalocean', label: 'DigitalOcean' }]
const provider = ref<string>(props.status.provider ?? 'cloudflare')
const domain = ref(props.status.domain ?? '')
const hostname = ref(props.status.hostname ?? '')
const token = ref('')
const agreed = ref(false)
const pending = ref(false)
const error = ref('')

async function connect() {
  if (pending.value || !agreed.value || (provider.value !== 'cloudflare' && provider.value !== 'digitalocean')) return
  pending.value = true
  error.value = ''
  try {
    const status = await props.save({ provider: provider.value, domain: domain.value.trim(), hostname: hostname.value.trim(), api_token: token.value.trim(), agree_to_lets_encrypt_terms: true })
    token.value = ''
    emit('saved', status)
  } catch (cause) {
    if (cause instanceof ApiError && cause.status === 401) emit('unauthorized')
    else error.value = cause instanceof Error ? cause.message : 'DNS settings could not be saved'
  } finally { pending.value = false }
}
</script>

<template>
  <DetailPanel title="Lab DNS" @close="emit('close')">
    <p role="status">{{ status.message }}</p>
    <p v-if="status.https_url"><a :href="status.https_url">Open management HTTPS</a></p>
    <form class="dns-form" @submit.prevent="connect">
      <label for="lab-dns-provider">DNS provider</label>
      <UiSelect id="lab-dns-provider" v-model="provider" :options="providers" required />
      <label for="lab-dns-domain">DNS zone</label>
      <UiInput id="lab-dns-domain" v-model="domain" placeholder="example.com" autocapitalize="none" spellcheck="false" required />
      <label for="lab-dns-hostname">Management hostname</label>
      <UiInput id="lab-dns-hostname" v-model="hostname" placeholder="floatlab.example.com" autocapitalize="none" spellcheck="false" required />
      <p class="dns-help">Point this hostname at this host with an A or AAAA record, or use your LAN DNS.</p>
      <label for="lab-dns-token">Provider API token</label>
      <UiInput id="lab-dns-token" v-model="token" type="password" autocomplete="new-password" required />
      <p class="dns-help">Allow the token to read the zone and manage DNS records.</p>
      <div class="dns-terms">
        <span>I agree to the <a href="https://letsencrypt.org/repository/" target="_blank" rel="noopener noreferrer">Let's Encrypt terms</a></span>
        <UiSwitch v-model="agreed" label="Agree to the Let's Encrypt terms" :disabled="pending" />
      </div>
      <p v-if="error" class="dns-error" role="alert">{{ error }}</p>
      <UiButton type="submit" :disabled="pending || !agreed || !domain.trim() || !hostname.trim() || !token.trim()">{{ pending ? 'Saving…' : 'Save DNS settings' }}</UiButton>
    </form>
  </DetailPanel>
</template>

<style scoped>
.dns-form { display: grid; gap: var(--space-2); }
.dns-form label { margin-top: var(--space-2); }
.dns-help { margin: 0; font-size: var(--text-meta); }
.dns-terms { display: flex; align-items: center; flex-wrap: wrap; gap: var(--space-2); }
.dns-error { color: var(--status-error); }
</style>
