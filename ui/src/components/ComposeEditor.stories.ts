import type { Meta, StoryObj } from '@storybook/vue3-vite'
import { ref } from 'vue'
import ComposeEditor from './ComposeEditor.vue'

const meta = {
  title: '2. Pattern/Compose Editor',
  component: ComposeEditor,
  args: { modelValue: 'name: example\nservices:\n  app:\n    image: alpine\n    volumes:\n      - data:/app\n    environment:\n      DEBUG: "false"\n    ports:\n      - "8080:80"\nvolumes:\n  data: {}\nx-fl-stack:\n  nodes:\n    local: {type: primary, snapshots: h/24}\n' },
  render: args => ({
    components: { ComposeEditor },
    setup: () => ({ args, source: ref(args.modelValue) }),
    template: '<ComposeEditor v-bind="args" v-model="source" />',
  }),
} satisfies Meta<typeof ComposeEditor>

export default meta
type Story = StoryObj<typeof meta>
export const Default: Story = {}
export const Empty: Story = { args: { modelValue: '' } }
export const ExtensionCompletion: Story = {
  args: { modelValue: '\nservices:\n  app:\n    image: alpine\n', autofocus: true },
  parameters: { docs: { description: { story: 'Type `x-fl-` on the first line and select `x-fl-stack` to insert the complete key above services.' } } },
}
export const ValidationError: Story = { args: { modelValue: 'services:\n  app:\n    image: alpine\n    network_mode: host\n' } }
