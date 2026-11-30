import type { Meta, StoryObj } from '@storybook/vue3-vite'
import LabDNSSettings from './LabDNSSettings.vue'

const meta: Meta<typeof LabDNSSettings> = {
  title: '2. Pattern/Lab DNS Settings',
  component: LabDNSSettings,
  args: {
    status: { state: 'unconfigured', message: 'Connect a DNS provider for DNS verification and management HTTPS.' },
    save: async request => ({ provider: request.provider, domain: request.domain, hostname: request.hostname, state: 'checking', message: 'Waiting for the first DNS check.' }),
  },
}
export default meta
export const Unconfigured: StoryObj<typeof meta> = {}
export const Ready: StoryObj<typeof meta> = {
  args: { status: { state: 'ready', provider: 'digitalocean', domain: 'example.com', hostname: 'floatlab.example.com', https_url: 'https://floatlab.example.com:8443', message: 'Public DNS and management HTTPS are ready.' } },
}
