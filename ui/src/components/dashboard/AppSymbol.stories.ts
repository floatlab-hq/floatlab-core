import type { Meta, StoryObj } from '@storybook/vue3-vite'
import AppSymbol from './AppSymbol.vue'

const meta: Meta<typeof AppSymbol> = {
  title: '2. Pattern/App Symbol', component: AppSymbol, args: { name: 'Immich' },
}
export default meta
export const LocalLogo: StoryObj<typeof meta> = {}
export const Symbol: StoryObj<typeof meta> = { args: { name: 'Home Assistant' } }
export const Initials: StoryObj<typeof meta> = { args: { name: 'internal' } }
