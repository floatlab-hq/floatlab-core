<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { parseDocument } from 'yaml'
import type { Diagnostic } from 'vscode-languageserver'
import UiButton from './UiButton.vue'
import UiCheckbox from './UiCheckbox.vue'
import UiInput from './UiInput.vue'
import UiSelect from './UiSelect.vue'
import UiTextarea from './UiTextarea.vue'
import { applyTextChanges, changeEnvironment, changePort, changeVolume, compressionModes, environments, ports, quotaPattern, recordSizes, validPort, validSchedule, volumeSettings, type ComposeAction, type Env, type Port, type VolumeSettings } from '../compose/actions'
import type { mountComposeEditor } from '../compose/monaco'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ disabled?: boolean; autofocus?: boolean; validationError?: string }>()
const source = defineModel<string>({ required: true })
const emit = defineEmits<{ validity: [valid: boolean] }>()
const container = ref<HTMLElement>()
const fallback = ref<InstanceType<typeof UiTextarea>>()
const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const action = ref<ComposeAction>()
const openedSource = ref('')
const selected = ref('new')
const settingError = ref('')
const volume = ref<VolumeSettings>()
const environment = ref<Env>({ name: '', value: '', inherited: false })
const port = ref<Port>({ target: '', published: '', protocol: 'tcp' })
const diagnostics = ref<Diagnostic[]>([])
const checking = ref(false)
const unavailable = ref('')
const plainEditor = ref(false)
let runtime: ReturnType<typeof mountComposeEditor> | undefined
let mounted = false

const environmentEntries = computed(() => action.value ? environments(openedSource.value, action.value) : [])
const portEntries = computed(() => action.value ? ports(openedSource.value, action.value) : [])
const entryIndex = computed(() => selected.value && selected.value !== 'new' ? Number(selected.value) : -1)
const status = computed(() => {
  const first = diagnostics.value.find(issue => issue.severity === 1) ?? diagnostics.value[0]
  if (first) return `Line ${first.range.start.line + 1}: ${typeof first.message === 'string' ? first.message : first.message.value}`
  if (checking.value) return 'Checking Compose…'
  return unavailable.value
})

function localValidity() {
  emit('validity', parseDocument(source.value).errors.length === 0)
}

function onChange(value: string) {
  source.value = value
  diagnostics.value = []
  checking.value = !!value.trim() && !unavailable.value
  if (unavailable.value) localValidity()
  else emit('validity', !checking.value)
}

function onDiagnostics(value: Diagnostic[]) {
  diagnostics.value = value
  checking.value = false
  emit('validity', !value.some(diagnostic => diagnostic.severity === 1))
}

function languageUnavailable() {
  checking.value = false
  unavailable.value = 'Live Compose validation is unavailable. FloatLab will validate the file on submit.'
  localValidity()
}

onMounted(async () => {
  mounted = true
  checking.value = Boolean(source.value.trim())
  if (checking.value) emit('validity', false)
  try {
    if (typeof Worker === 'undefined') throw new Error('Web Workers are unavailable')
    const { mountComposeEditor } = await import('../compose/monaco')
    if (!mounted || !container.value) return
    runtime = mountComposeEditor(container.value, { source: source.value, disabled: !!props.disabled, onChange, onAction: openSettings, onDiagnostics, onUnavailable: languageUnavailable })
    if (props.autofocus) runtime.focus()
  } catch {
    if (!mounted) return
    plainEditor.value = true
    languageUnavailable()
    if (props.autofocus) {
      await nextTick()
      fallback.value?.$el.focus()
    }
  }
})
onBeforeUnmount(() => { mounted = false; runtime?.dispose() })
watch(source, value => { runtime?.setSource(value); if (plainEditor.value) localValidity() })
watch(() => props.disabled, value => runtime?.setDisabled(!!value))
watch(selected, () => {
  settingError.value = ''
  environment.value = { ...(environmentEntries.value[entryIndex.value] ?? { name: '', value: '', inherited: false }) }
  port.value = { ...(portEntries.value[entryIndex.value] ?? { target: '', published: '', protocol: 'tcp' }) }
})

async function openSettings(value: ComposeAction) {
  if (props.disabled) return
  openedSource.value = source.value
  action.value = value
  selected.value = 'new'
  settingError.value = ''
  environment.value = { name: '', value: '', inherited: false }
  port.value = { target: '', published: '', protocol: 'tcp' }
  volume.value = value.field === 'volumes' ? volumeSettings(source.value, value) : undefined
  await nextTick()
  if (mounted && dialog.value && !dialog.value.open) dialog.value.showModal()
}

function closeSettings() {
  dialog.value?.close()
}

function onClose() {
  action.value = undefined
  runtime?.focus()
}

function applySettings() {
  try { editSettings() } catch {
    settingError.value = 'This edit could not preserve the YAML structure. Edit the entry directly in Monaco.'
  }
}

function editSettings() {
  if (!action.value || props.disabled) return
  if (source.value !== openedSource.value) { settingError.value = 'Compose changed. Reopen this action to edit the current configuration.'; return }
  let changes
  if (action.value.field === 'volumes' && volume.value) {
    const settings = volume.value
    if (settings.recordsize && !recordSizes.includes(settings.recordsize.toUpperCase())) { settingError.value = 'Choose a valid ZFS record size.'; return }
    if (settings.quota && !new RegExp(quotaPattern).test(settings.quota)) { settingError.value = 'Enter a quota such as 10G or none.'; return }
    if (settings.compression && !compressionModes.includes(settings.compression.toLowerCase())) { settingError.value = 'Choose a supported compression mode.'; return }
    if (settings.snapshots.some(snapshot => !snapshot.inherit && !validSchedule(snapshot.value))) { settingError.value = 'Use a schedule such as h/24 d/60.'; return }
    changes = changeVolume(source.value, action.value, settings)
  } else if (action.value.field === 'environment') {
    const draft = environment.value
    if (!draft.name || /[=\s]/.test(draft.name)) { settingError.value = 'Enter an environment variable name without whitespace or an equals sign.'; return }
    if (environmentEntries.value.some((entry, index) => index !== entryIndex.value && entry.name === draft.name)) { settingError.value = 'This variable already exists.'; return }
    changes = changeEnvironment(source.value, action.value, environmentEntries.value[entryIndex.value]?.name ?? '', draft)
  } else if (action.value.field === 'ports') {
    const draft = port.value
    if (!validPort(draft.target) || !validPort(draft.published, true)) { settingError.value = 'Enter ports or ranges between 1 and 65535.'; return }
    if (!['tcp', 'udp'].includes(draft.protocol)) { settingError.value = 'Choose TCP or UDP.'; return }
    changes = changePort(source.value, action.value, entryIndex.value, draft)
  } else return
  if (parseDocument(applyTextChanges(source.value, changes)).errors.length) {
    settingError.value = 'This edit could not preserve the YAML structure. Edit the entry directly in Monaco.'
    return
  }
  runtime?.edit(changes)
  closeSettings()
}

const recordList = `${titleId}-recordsize`
const compressionList = `${titleId}-compression`
</script>

<template>
  <section v-bind="$attrs" class="compose-editor" aria-label="Compose editor" :aria-busy="checking">
    <UiTextarea v-if="plainEditor" ref="fallback" v-model="source" class="compose-fallback" aria-label="Compose configuration" spellcheck="false" :disabled="disabled" />
    <div v-else ref="container" class="compose-monaco" />
    <p v-if="status" class="compose-status" role="status">{{ status }}</p>
    <p v-if="validationError" class="compose-error" role="alert">{{ validationError }}</p>
  </section>
  <Teleport to="body">
    <dialog ref="dialog" class="compose-settings" :aria-labelledby="titleId" @close="onClose">
      <form v-if="action" @submit.prevent="applySettings">
        <h3 :id="titleId">{{ action.title }}</h3>
        <p>{{ action.service }}</p>
        <template v-if="action.field === 'volumes' && volume">
          <label>Record size <UiInput v-model="volume.recordsize" :list="recordList" placeholder="32K (default)" /></label>
          <datalist :id="recordList"><option v-for="option of recordSizes" :key="option" :value="option" /></datalist>
          <label>Quota <UiInput v-model="volume.quota" placeholder="No quota" /></label>
          <label>Compression <UiInput v-model="volume.compression" :list="compressionList" placeholder="lz4 (default)" /></label>
          <datalist :id="compressionList"><option v-for="option of compressionModes" :key="option" :value="option" /></datalist>
          <fieldset v-if="volume.snapshots.length">
            <legend>Snapshot schedules</legend>
            <div v-for="snapshot of volume.snapshots" :key="snapshot.node" class="compose-snapshot">
              <label><UiCheckbox v-model="snapshot.inherit" /> {{ snapshot.node }} · Inherit {{ snapshot.inherited || 'no schedule' }}</label>
              <label v-if="!snapshot.inherit">Schedule for {{ snapshot.node }} <UiInput v-model="snapshot.value" placeholder="h/24 d/60" /></label>
            </div>
          </fieldset>
        </template>
        <template v-else-if="action.field === 'environment'">
          <label>Variable <UiSelect v-model="selected" :options="[{ value: 'new', label: 'New variable' }, ...environmentEntries.map(({ name }, index) => ({ value: String(index), label: name }))]" /></label>
          <label>Name <UiInput v-model="environment.name" autocomplete="off" required /></label>
          <label><UiCheckbox v-model="environment.inherited" /> Inherit the runtime environment value</label>
          <label v-if="!environment.inherited">Value <UiInput v-model="environment.value" autocomplete="off" /></label>
        </template>
        <template v-else-if="action.field === 'ports'">
          <label>Port mapping <UiSelect v-model="selected" :options="[{ value: 'new', label: 'New port mapping' }, ...portEntries.map(({ target, published, protocol }, index) => ({ value: String(index), label: `#${index + 1} ${published ? `${published} → ` : ''}${target}/${protocol}` }))]" /></label>
          <label>Container port <UiInput v-model="port.target" inputmode="numeric" required /></label>
          <label>Published port <UiInput v-model="port.published" inputmode="numeric" placeholder="Automatically assigned" /></label>
          <label>Protocol <UiSelect v-model="port.protocol" required :options="[{ value: 'tcp', label: 'TCP' }, { value: 'udp', label: 'UDP' }]" /></label>
        </template>
        <p v-if="settingError" role="alert" class="compose-error">{{ settingError }}</p>
        <div class="compose-setting-buttons">
          <UiButton @click="closeSettings">Cancel</UiButton>
          <UiButton variant="primary" type="submit" :disabled="disabled">Apply</UiButton>
        </div>
      </form>
    </dialog>
  </Teleport>
</template>

<style scoped>
.compose-editor { display: grid; gap: 8px; min-width: 0; }
.compose-monaco, .compose-fallback { min-height: 340px; height: min(54vh, 560px); width: 100%; border: 1px solid var(--line); border-radius: var(--radius); }
.compose-monaco { overflow: hidden; }
.compose-settings { background: var(--surface-default); color: var(--text-primary); border: 1px solid var(--line); border-radius: var(--radius); width: min(480px, 92vw); max-height: 88vh; padding: 18px; }
.compose-settings::backdrop { background: rgb(0 0 0 / 55%); }
.compose-settings form, .compose-snapshot { display: grid; gap: 12px; }
.compose-settings h3, .compose-settings p, .compose-status { margin: 0; }
.compose-settings label { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: space-between; }
.compose-settings label:has([type='checkbox']) { justify-content: flex-start; }
.compose-settings fieldset { display: grid; gap: 12px; }
.compose-setting-buttons { display: flex; justify-content: flex-end; gap: 8px; }
.compose-error { color: var(--status-error); }
</style>
