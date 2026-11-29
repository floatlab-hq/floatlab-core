import type { Meta, StoryObj } from '@storybook/vue3-vite'
import ComposePlacement from './ComposePlacement.vue'

const meta = {
  title: '2. Pattern/Compose Placement', component: ComposePlacement,
  args: {
    nodes: [{ name: 'lab-alpha' }, { name: 'lab-beta' }, { name: 'lab-gamma' }],
    modelValue: 'x-fl-stack:\n  nodes:\n    lab-alpha: {type: primary}\n    lab-beta: {type: secondary, snapshots: h/24, priority: 1}\n',
  },
} satisfies Meta<typeof ComposePlacement>
export default meta
export const Editable: StoryObj<typeof meta> = {}
export const ReadOnly: StoryObj<typeof meta> = { args: { readOnly: true } }
