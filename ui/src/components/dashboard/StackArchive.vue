<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { idempotencyKey, type ArchiveCompression, type Operation, type StackArchiveApi } from '@floatlab/client'
import UiButton from '../UiButton.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'
import UiFileInput from '../UiFileInput.vue'
import { downloadArchive } from '../../archive-download'

const props = defineProps<{ api: StackArchiveApi & { getOperation?(id: string): Promise<Operation> }; stack?: { id: string; name: string; state: string; replica?: boolean } }>()
const emit = defineEmits<{ imported: [stackId: string] }>()
const name = ref('')
const networkPool = ref('')
const file = ref<globalThis.File>()
const compression = ref<ArchiveCompression>('gzip')
const busy = ref(false)
const error = ref('')
const message = ref('')
const operation = ref<Operation>()
const accepted = ref<{ operationId: string; stackId: string }>()
const controller = new globalThis.AbortController()
const canExport = computed(() => (props.stack?.state === 'Idle' || props.stack?.state === 'Stopped' || props.stack?.state === 'Terminated') && !props.stack.replica)
let timer: ReturnType<typeof setTimeout> | undefined
let active = true
let retryKey = ''
let retryFile: globalThis.File | undefined
let retrySignature = ''
function failure(cause: unknown) { if (active) error.value = cause instanceof Error ? cause.message : 'Archive request failed' }
async function exportArchive() {
  if (!props.stack || !canExport.value || busy.value) return
  busy.value = true; error.value = ''; message.value = ''
  const suffix = { gzip: 'gz', bzip2: 'bz2', zstd: 'zst' }[compression.value]
  try {
    await downloadArchive(() => props.api.exportStackArchive(props.stack!.id, compression.value, controller.signal), `${props.stack.name}.tar.${suffix}`)
    if (active) message.value = 'Archive download completed. Keep this file private; it contains project files, secrets, and workload data.'
  } catch (cause) { if (!(cause instanceof globalThis.DOMException && cause.name === 'AbortError')) failure(cause) }
  finally { if (active) busy.value = false }
}
async function poll() {
  if (!active || !accepted.value || !props.api.getOperation) return
  try {
    const result = await props.api.getOperation(accepted.value.operationId)
    if (!active) return
    operation.value = result
    if (result.state === 'succeeded') { message.value = 'Imported app is stopped. Review its Compose and networking before starting it.'; emit('imported', accepted.value.stackId); return }
    if (result.state === 'failed') { error.value = result.error || 'Import failed'; return }
  } catch (cause) { failure(cause) }
  if (active) timer = setTimeout(() => { void poll() }, 2000)
}
async function importArchive() {
  if (!file.value || !name.value.trim() || busy.value || accepted.value) return
  busy.value = true; error.value = ''; message.value = ''
  const signature = JSON.stringify([name.value.trim(), networkPool.value.trim()])
  if (retryFile !== file.value || retrySignature !== signature) { retryKey = idempotencyKey(); retryFile = file.value; retrySignature = signature }
  try {
    const result = await props.api.importStackArchive(file.value, name.value.trim(), networkPool.value.trim() || undefined, retryKey, controller.signal)
    if (!active) return
    accepted.value = { operationId: result.operation_id, stackId: result.stack_id }
    message.value = `Import accepted · Operation ${result.operation_id}`
    await poll()
    if (!props.api.getOperation) emit('imported', result.stack_id)
  } catch (cause) { failure(cause) }
  finally { if (active) busy.value = false }
}
onBeforeUnmount(() => { active = false; controller.abort(); clearTimeout(timer) })
</script>
<template>
  <section class="stack-archive" :aria-label="stack ? 'Export app' : 'Import app'">
    <template v-if="stack">
      <p>Export {{ stack.name }} with its Compose file, metadata, project files, and persistent data.</p>
      <p v-if="!canExport">Stop the app on its owning host before exporting.</p>
      <label for="archive-compression">Compression</label>
      <UiSelect id="archive-compression" v-model="compression" :disabled="busy" :options="[{value:'gzip',label:'tar.gz'}, {value:'bzip2',label:'tar.bz2'}, {value:'zstd',label:'tar.zst'}]" />
      <p>The archive may contain credentials and secrets. Store and share it securely.</p>
      <UiButton variant="primary" :disabled="!canExport || busy" @click="exportArchive">{{ busy ? 'Exporting…' : 'Download archive' }}</UiButton>
    </template>
    <form v-else @submit.prevent="importArchive">
      <p>Import onto the appliance you are connected to. Volumes become local mounts in the new app’s ZFS filesystem; source addresses and host assignments are remapped.</p>
      <label for="archive-file">Stack archive</label>
      <UiFileInput id="archive-file" accept=".tar.gz,.tar.bz2,.tar.zst" required :disabled="busy || Boolean(accepted)" @change="file = $event" />
      <label for="archive-name">New app name</label>
      <UiInput id="archive-name" v-model="name" variant="field" required :disabled="busy || Boolean(accepted)" />
      <label for="archive-network-pool">Destination network pool (optional)</label>
      <UiInput id="archive-network-pool" v-model="networkPool" variant="field" :disabled="busy || Boolean(accepted)" />
      <p>Import only trusted projects. The app stays stopped until you review and start it.</p>
      <UiButton variant="primary" type="submit" :disabled="!file || !name.trim() || busy || Boolean(accepted)">{{ busy ? 'Uploading…' : 'Import archive' }}</UiButton>
    </form>
    <p v-if="operation && !['succeeded','failed'].includes(operation.state)" role="status">{{ operation.state }} · {{ operation.checkpoint }}</p>
    <p v-if="message" role="status">{{ message }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
  </section>
</template>
<style scoped>
.stack-archive, .stack-archive form { display: grid; gap: 12px; justify-items: start; min-width: 0; }
.stack-archive p { overflow-wrap: anywhere; }
[role="alert"] { color: var(--status-error); }
</style>
