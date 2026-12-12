<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { Container, ExecResult, FloatLabApi } from '@floatlab/client'
import { idempotencyKey } from '@floatlab/client'
import type { Terminal } from '@xterm/xterm'
import type { TerminalApi } from '../../api/client'
import UiButton from '../UiButton.vue'
import UiCheckbox from '../UiCheckbox.vue'
import UiInput from '../UiInput.vue'

const props = defineProps<{ api: Pick<FloatLabApi, 'execContainer'> & Partial<TerminalApi>; container: Container }>()
const emit = defineEmits<{ close: [] }>()
const command = ref('')
const args = ref<string[]>([])
const customTerminal = ref(false)
watch([command, args], () => { customTerminal.value = false }, { deep: true })
const busy = ref(false)
const result = ref<ExecResult>()
const error = ref('')
const terminalElement = ref<HTMLElement>()
const session = ref<'connecting' | 'connected' | 'closed'>()
let socket: globalThis.WebSocket | undefined
let terminal: Terminal | undefined
let observer: globalThis.ResizeObserver | undefined
let disposed = false

async function execute() {
  if (busy.value || !command.value.trim()) return
  busy.value = true
  result.value = undefined
  error.value = ''
  try {
    result.value = await props.api.execContainer(props.container.stack_id, props.container.id, [command.value.trim(), ...args.value], idempotencyKey())
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Could not run the command.'
  } finally { busy.value = false }
}

function disconnect() {
  observer?.disconnect()
  socket?.close()
  socket = undefined
  terminal?.dispose()
  terminal = undefined
  session.value = undefined
}

async function connect() {
  if (!props.api.openTerminal || session.value) return
  session.value = 'connecting'
  error.value = ''
  result.value = undefined
  try {
    const [{ Terminal }, { FitAddon }] = await Promise.all([
      import('@xterm/xterm'), import('@xterm/addon-fit'), import('@xterm/xterm/css/xterm.css'), nextTick(),
    ])
    if (disposed || !terminalElement.value) return
    const host = terminalElement.value
    const style = globalThis.getComputedStyle(host)
    terminal = new Terminal({
      fontFamily: style.fontFamily, fontSize: parseFloat(style.fontSize), screenReaderMode: true,
      theme: { background: style.backgroundColor, foreground: style.color, cursor: style.color },
    })
    const fit = new FitAddon()
    terminal.loadAddon(fit)
    terminal.open(host)
    fit.fit()
    const argv = customTerminal.value ? [command.value.trim(), ...args.value] : []
    customTerminal.value = false
    const connection = props.api.openTerminal(props.container.stack_id, props.container.id, terminal.rows, terminal.cols, argv)
    socket = connection
    connection.binaryType = 'arraybuffer'
    connection.onopen = () => {
      if (connection !== socket) return
      session.value = 'connected'
      terminal?.focus()
      observer = new globalThis.ResizeObserver(() => fit.fit())
      observer.observe(host)
    }
    connection.onmessage = event => {
      if (connection === socket) terminal?.write(new Uint8Array(event.data))
    }
    connection.onclose = event => {
      if (connection !== socket) return
      observer?.disconnect()
      session.value = 'closed'
      if (event.code !== 1000) error.value = event.reason || 'Terminal disconnected. Check your session and the container state.'
    }
    terminal.onData(data => {
      if (connection.readyState === globalThis.WebSocket.OPEN) connection.send(new globalThis.TextEncoder().encode(data))
    })
    terminal.onResize(size => {
      if (connection.readyState === globalThis.WebSocket.OPEN) connection.send(JSON.stringify({ type: 'resize', ...size }))
    })
  } catch (cause) {
    disconnect()
    error.value = cause instanceof Error ? cause.message : 'Could not open the terminal.'
  }
}
onBeforeUnmount(() => { disposed = true; disconnect() })
</script>

<template>
  <section class="container-console" :aria-label="`Console for ${container.name}`">
    <header>
      <h3>{{ container.name }}</h3>
      <UiButton variant="plain" @click="emit('close')">Close console</UiButton>
    </header>
    <form v-if="!session" aria-label="Run a container command" @submit.prevent="execute">
      <p>Enter the executable and each argument separately. Closing the console won’t stop the command.</p>
      <label>Executable <UiInput v-model="command" variant="field" placeholder="/bin/echo" required :disabled="busy" /></label>
      <div v-for="(_, index) in args" :key="index" class="row">
        <label>Argument {{ index + 1 }} <UiInput v-model="args[index]" variant="field" :disabled="busy" /></label>
        <UiButton variant="plain" :disabled="busy" :aria-label="`Remove argument ${index + 1}`" @click="args.splice(index, 1)">Remove</UiButton>
      </div>
      <div class="row">
        <UiButton variant="surface" :disabled="busy" @click="args.push('')">Add argument</UiButton>
        <UiButton type="submit" variant="primary" :disabled="busy || !command.trim()">{{ busy ? 'Running…' : 'Run command' }}</UiButton>
      </div>
      <template v-if="result">
        <p role="status">Exit code {{ result.exit_code }}</p>
        <pre v-if="result.stdout" aria-label="Standard output">{{ result.stdout }}</pre>
        <pre v-if="result.stderr" aria-label="Standard error">{{ result.stderr }}</pre>
      </template>
      <template v-if="api.openTerminal">
        <h3>Interactive terminal</h3>
        <p>By default the terminal opens /bin/sh. Custom executables and arguments appear in the terminal URL and may be logged. Never include secrets.</p>
        <label class="row"><UiCheckbox v-model="customTerminal" :disabled="busy || !command.trim()" /> Use the executable and arguments above</label>
        <div class="row"><UiButton variant="surface" :disabled="busy" @click="connect">Open terminal</UiButton></div>
      </template>
    </form>
    <template v-else>
      <div class="row">
        <span role="status">Terminal {{ session }}</span>
        <UiButton variant="surface" @click="disconnect">Close terminal</UiButton>
      </div>
      <div ref="terminalElement" class="terminal" @keydown.stop />
    </template>
    <p v-if="error" role="alert">{{ error }}</p>
  </section>
</template>

<style scoped>
.container-console, form { display: grid; gap: var(--space-3); min-width: 0; }
.container-console { margin-top: var(--space-3); }
header, .row { display: flex; align-items: center; flex-wrap: wrap; gap: var(--space-2); }
header { justify-content: space-between; }
h3, p, pre { margin: 0; }
label { display: grid; gap: var(--space-1); flex: 1; min-width: 0; }
pre, .terminal { min-width: 0; background: var(--surface-canvas); color: var(--text-primary); font-size: var(--text-control); }
pre { max-height: 24rem; overflow: auto; white-space: pre-wrap; padding: var(--space-3); }
.terminal { height: 24rem; overflow: hidden; }
[role="alert"], [aria-label="Standard error"] { color: var(--status-error); }
</style>
