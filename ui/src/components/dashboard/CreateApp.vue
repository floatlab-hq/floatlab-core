<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, idempotencyKey, type FloatLabApi, type Node, type Stack } from '@floatlab/client'
import { composeHeader, readPlacement, writeComposeName } from '../../compose/placement'
import ComposeEditor from '../ComposeEditor.vue'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSwitch from '../UiSwitch.vue'
import ComposePlacement from './ComposePlacement.vue'

const props = defineProps<{
  nodes: Node[]
  api: Pick<FloatLabApi, 'validateCompose' | 'createStack' | 'getStack' | 'startStack'>
}>()
const emit = defineEmits<{ close: []; created: [stack: Stack]; started: [] }>()
const source = ref('')
const start = ref(false)
const valid = ref(false)
const busy = ref(false)
const created = ref<Stack>()
const error = ref('')
const notice = ref('')
const dialog = ref<HTMLElement>()
const header = computed(() => composeHeader(source.value))
const name = computed({ get: () => header.value.name, set: value => { source.value = writeComposeName(source.value, value) } })
const nameValid = computed(() => name.value.length <= 63 && /^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name.value))
const assignments = computed(() => readPlacement(source.value) ?? [])
const hasPrimary = computed(() => assignments.value.filter(node => node.role === 'primary').length === 1)
const ready = computed(() => !busy.value && !created.value && props.nodes.length > 0 && hasPrimary.value && nameValid.value && valid.value)
const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : undefined
let active = true
let timer: ReturnType<typeof setTimeout> | undefined
let request: { source: string; key: string } | undefined

onMounted(() => dialog.value?.focus({ preventScroll: true }))
onBeforeUnmount(() => {
  active = false
  clearTimeout(timer)
  previousFocus?.focus({ preventScroll: true })
})

async function startWhenProvisioned(stack: Stack, deadline: number) {
  try {
    const status = await props.api.getStack(stack.id).catch((cause: unknown) => {
      if (cause instanceof ApiError && [0, 404, 503].includes(cause.status)) return undefined
      throw cause
    })
    if (!active) return
    if (status?.state === 'Failed') throw new Error('provisioning failed')
    if (status?.state === 'Idle') {
      await props.api.startStack(stack.id, idempotencyKey())
      if (active) {
        emit('started')
        finish(`Created ${stack.name}. Start requested.`)
      }
      return
    }
    if (Date.now() >= deadline) throw new Error('timed out waiting for provisioning')
    timer = setTimeout(() => { void startWhenProvisioned(stack, deadline) }, 1_000)
  } catch (cause) {
    if (!active) return
    busy.value = false
    error.value = `Created ${stack.name}, but could not start it. ${cause instanceof Error ? cause.message : 'Start failed'}`
  }
}

function finish(message: string) {
  if (created.value?.image_warnings?.length) {
    busy.value = false
    notice.value = message
  } else emit('close')
}

async function submit() {
  if (!ready.value) return
  busy.value = true
  error.value = ''
  try {
    const body = { name: name.value, compose_file: source.value, deployment: true }
    await props.api.validateCompose(body)
    if (!active) return
    if (request?.source !== body.compose_file) request = { source: body.compose_file, key: idempotencyKey() }
    const stack = await props.api.createStack(body, request.key)
    if (!active) return
    created.value = stack
    emit('created', stack)
    if (start.value) void startWhenProvisioned(stack, Date.now() + 5 * 60_000)
    else finish(`Created ${stack.name}.`)
  } catch (cause) {
    if (!active) return
    if (!(cause instanceof ApiError) || cause.status !== 0) request = undefined
    busy.value = false
    error.value = cause instanceof Error ? cause.message : 'Could not create app'
  }
}

function close() {
  if (!busy.value) emit('close')
}

function keydown(event: KeyboardEvent) {
  if (event.defaultPrevented || (event.target instanceof HTMLElement && event.target.closest('.monaco-editor'))) return
  if (event.key === 'Escape') {
    event.preventDefault()
    close()
  }
  if (event.key !== 'Tab') return
  const controls = [...(dialog.value?.querySelectorAll<HTMLElement>('input, select, textarea, button, [tabindex]') ?? [])]
    .filter(control => control.tabIndex >= 0 && !control.matches(':disabled') && !control.closest('[hidden], [aria-hidden="true"]'))
  const edge = event.shiftKey ? controls[0] : controls.at(-1)
  if (edge !== document.activeElement) return
  event.preventDefault()
  const opposite = event.shiftKey ? controls.at(-1) : controls[0]
  opposite?.focus()
}
</script>

<template>
  <div class="palette-backdrop" @mousedown.self="close">
    <section ref="dialog" class="palette-modal create-app" role="dialog" aria-modal="true" aria-labelledby="create-app-title" tabindex="-1" @keydown="keydown">
      <h2 id="create-app-title">Add app</h2>
      <div class="name-field">
        <label for="create-app-name">App name</label>
        <UiInput id="create-app-name" v-model="name" :disabled="busy || !!created || !header.editable" :aria-invalid="!!name && !nameValid" :aria-describedby="name && !nameValid ? 'create-app-name-error' : undefined" autocomplete="off" />
        <p v-if="name && !nameValid" id="create-app-name-error" role="alert">Use up to 63 lowercase letters and digits, separated by single hyphens.</p>
      </div>
      <div class="compose-layout">
        <ComposeEditor v-model="source" :disabled="busy || !!created" autofocus @validity="valid = $event" />
        <ComposePlacement v-model="source" :nodes="nodes" :disabled="busy || !!created" />
      </div>
      <p v-if="!nodes.length" role="status">Register a node before adding an app.</p>
      <p v-if="error" role="alert">{{ error }}</p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <ul v-if="created?.image_warnings?.length" aria-label="Image resolution warnings"><li v-for="warning in created.image_warnings" :key="warning">{{ warning }}</li></ul>
      <p v-if="busy" role="status">{{ created ? 'Waiting for provisioning before starting…' : 'Validating Compose and creating the app…' }}</p>
      <div class="palette-actions">
        <UiSwitch v-if="!created" v-model="start" label="Start after creation" :disabled="busy" />
        <span v-if="!created">Start after creation</span>
        <UiButton :disabled="busy" @click="close">{{ created ? 'Close' : 'Cancel' }}</UiButton>
        <UiButton v-if="!created" variant="primary" :disabled="!ready" @click="submit">Create app</UiButton>
      </div>
    </section>
  </div>
</template>

<style scoped>
.create-app { display: grid; gap: 12px; width: min(78rem, 100%); max-height: 84vh; outline: none; }
.create-app h2, p { margin: 0; }
.name-field { display: grid; gap: 6px; max-width: 24rem; }
.compose-layout { display: grid; grid-template-columns: minmax(0, 1fr) minmax(15rem, 22rem); align-items: start; gap: 16px; }
p { font-size: var(--text-status); }
[role="alert"] { color: var(--status-error); }
@media (max-width: 780px) { .compose-layout { grid-template-columns: minmax(0, 1fr); } }
</style>
