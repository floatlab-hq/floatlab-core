<script setup lang="ts">
import { applyCompletion, CommandEngine, type CommandResult, type CommandRuntime, type Completion, type FloatLabApi, type HttpApi } from "@floatlab/client";
import UiInput from "./UiInput.vue";
import UiButton from "./UiButton.vue";
import ComposeEditor from "./ComposeEditor.vue";
import UiSelect from "./UiSelect.vue";
import ApiForm from "./ApiForm.vue";
import { labOperations } from "../forms/lab-api";
import { IconSearch } from '@tabler/icons-vue';
import '../command-console.css';
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue";

type Destination = { id: string; name: string; kind: 'host' | 'app' };
const props = defineProps<{ api: FloatLabApi; inline?: boolean; destinations?: Destination[] }>();
const emit = defineEmits<{ completed: []; mutation: [path: string]; navigate: [destination: Destination] }>();

const open = ref(false);
const query = ref("");
const completions = ref<(Completion & { destination?: Destination })[]>([]);
const active = ref(0);
const result = ref<CommandResult>();
const running = ref(false);
const labOpen = ref(false);
const operationId = ref("");
const operation = computed(() => labOperations.find(item => item.value === operationId.value));
const labPanel = ref<HTMLElement>();
const cancelButton = ref<InstanceType<typeof UiButton>>();
const downloadUrl = ref<string>();
let controller: InstanceType<typeof window.AbortController> | undefined;
function clearDownload() {
  if (downloadUrl.value) window.URL.revokeObjectURL(downloadUrl.value);
  downloadUrl.value = undefined;
}
const input = ref<InstanceType<typeof UiInput>>();
const root = ref<HTMLElement>();
const trigger = ref<InstanceType<typeof UiButton>>();
const previousFocus = ref<HTMLElement>();
const confirmMessage = ref<string>();
const confirmResolve = ref<(answer: boolean) => void>();
const composeOpen = ref(false);
const composeDraft = ref("");
const composeValid = ref(false);
const composeError = ref("");
const composeResolve = ref<(value: string | undefined) => void>();
const composeWaiting = ref(false);
const promptMessage = ref<string>();
const promptChoices = ref<Completion[]>();
const promptValue = ref("");
const promptResolve = ref<(value: string | undefined) => void>();

const runtime: CommandRuntime = {
  interactive: true,
  confirm: (message) => new Promise((resolve) => {
    confirmMessage.value = message;
    confirmResolve.value = resolve;
    if (labOpen.value) void nextTick(() => cancelButton.value?.$el.focus());
  }),
  ask: (message) => prompt(message),
  choose: (message, choices) => prompt(message, choices),
  editCompose: (initial) => new Promise((resolve) => {
    if (!composeOpen.value) {
      composeDraft.value = initial;
      composeValid.value = false;
      composeError.value = "";
      composeOpen.value = true;
    }
    composeResolve.value = resolve;
  }),
  cleanupCompose: async () => {
    composeOpen.value = false;
    composeWaiting.value = false;
    composeResolve.value = undefined;
  },
  present: async (next) => {
    clearDownload();
    if (next.kind === "binary") downloadUrl.value = window.URL.createObjectURL(new window.Blob([new Uint8Array(next.data)], { type: next.contentType }));
    result.value = next;
    if (composeWaiting.value) {
      composeWaiting.value = false;
      if (next.kind === "error") {
        composeError.value = next.message;

      } else {
        void nextTick(() => input.value?.$el.focus());
      }
    }
  },
};

const engineApi = props.api as FloatLabApi & Partial<HttpApi>;
const engine = new CommandEngine(engineApi.request ? {
  ...engineApi,
  request: async (path, init) => {
    const response = await engineApi.request!(path, init);
    if (!["GET", "HEAD", "OPTIONS"].includes(init?.method?.toUpperCase() ?? "GET")) emit('mutation', path);
    return response;
  },
} : engineApi, runtime);

let completionRequest = 0;
async function updateCompletions() {
  const request = ++completionRequest;
  const next = await engine.complete(query.value).catch(() => []);
  if (request !== completionRequest) return;
  const search = query.value.trim().toLowerCase();
  const matches = search ? props.destinations?.filter(item => item.name.toLowerCase().includes(search)) ?? [] : [];
  completions.value = [...next, ...matches.map(destination => ({
    value: destination.name, description: destination.kind === 'host' ? 'Open host' : 'Open app', destination,
  }))];
  active.value = Math.min(active.value, Math.max(completions.value.length - 1, 0));
}

function show() {
  if (open.value || confirmMessage.value || composeOpen.value || promptMessage.value) return;
  previousFocus.value = document.activeElement instanceof HTMLElement ? document.activeElement : undefined;
  open.value = true;
  void nextTick(() => {
    input.value?.$el.focus();
    void updateCompletions();
  });
}

function close(restoreFocus = true) {
  if (confirmMessage.value || composeOpen.value || promptMessage.value) return;
  if (labOpen.value) {
    if (running.value) return;
    labOpen.value = false;
    operationId.value = "";
    result.value = undefined;
  }
  open.value = false;
  completionRequest++;
  completions.value = [];
  if (restoreFocus) void nextTick(() => {
    if (previousFocus.value?.isConnected && previousFocus.value !== document.body) previousFocus.value.focus();
    else trigger.value?.$el.focus();
  });
}

function outside(event: { target: unknown }) {
  if (!labOpen.value && props.inline && open.value && event.target instanceof HTMLElement && !root.value?.contains(event.target)) close(false);
}

function focusout(event: { relatedTarget: unknown }) {
  if (!labOpen.value && props.inline && event.relatedTarget instanceof HTMLElement && !root.value?.contains(event.relatedTarget)) close(false);
}

function openLab() {
  labOpen.value = true;
  result.value = undefined;
  clearDownload();
  void nextTick(() => labPanel.value?.querySelector("select")?.focus());
}

function submitLab(values: Record<string, unknown>) {
  if (!operation.value) return;
  try {
    void execute(operation.value.args(values));
  } catch (error) {
    result.value = { kind: "error", message: error instanceof Error ? error.message : "Invalid request" };
    void nextTick(() => labPanel.value?.querySelector("output")?.focus());
  }
}

function acceptCompletion() {
  const completion = completions.value[active.value];
  if (!completion) return;
  if (completion.destination) {
    query.value = "";
    result.value = undefined;
    clearDownload();
    close(false);
    emit('navigate', completion.destination);
    return;
  }
  query.value = applyCompletion(query.value, completion);
  active.value = 0;
  if (completion.appendSpace) void updateCompletions();
  else completions.value = [];
  void nextTick(() => input.value?.$el.focus());
}

async function execute(args?: string[]) {
  if ((!args && !query.value.trim()) || running.value || confirmMessage.value || composeOpen.value || promptMessage.value) return;
  running.value = true;
  controller = new window.AbortController();
  runtime.signal = controller.signal;
  clearDownload();
  result.value = undefined;
  try {
    await engine.dispatch(args ?? query.value);
    emit('completed');
    if (!args) await updateCompletions();
  } catch (error) {
    result.value = { kind: "error", message: error instanceof Error ? error.message : "Command failed" };
  } finally {
    running.value = false;
    controller = undefined;
    if (args) void nextTick(() => labPanel.value?.querySelector("output")?.focus());
  }
}

function launch(args: string[], run = true) {
  if (labOpen.value || running.value || confirmMessage.value || composeOpen.value || promptMessage.value) return;
  show();
  query.value = args.map(value => JSON.stringify(value)).join(' ') + (run ? '' : ' ');
  result.value = undefined;
  if (run) void execute();
  else void updateCompletions();
}

function onInput() {
  completions.value = [];
  active.value = 0;
  void updateCompletions();
}

function onKeydown(event: KeyboardEvent) {
  if (labOpen.value) {
    if (event.key === "Escape") close();
    else trapModalFocus(event);
    return;
  }
  if (event.target instanceof HTMLElement && event.target.closest("button") && event.key !== "Escape") return;
  if (event.key === "Escape") {
    event.preventDefault();
    close();
  } else if (event.key === "ArrowDown" && completions.value.length) {
    event.preventDefault();
    active.value = (active.value + 1) % completions.value.length;
  } else if (event.key === "ArrowUp" && completions.value.length) {
    event.preventDefault();
    active.value = (active.value - 1 + completions.value.length) % completions.value.length;
  } else if (event.key === "Tab" && event.shiftKey && engineApi.request) {
    event.preventDefault();
    (event.currentTarget as HTMLElement).querySelector<HTMLButtonElement>(".palette-lab-trigger")?.focus();
  } else if (event.key === "Tab" && completions.value.length) {
    event.preventDefault();
    acceptCompletion();
  } else if (event.key === "Tab") {
    if (props.inline) return;
    event.preventDefault();
    input.value?.$el.focus();
  } else if (event.key === "Enter") {
    event.preventDefault();
    if (completions.value[active.value]?.destination) acceptCompletion();
    else void execute();
  }
}

function answerConfirmation(answer: boolean) {
  const resolve = confirmResolve.value;
  confirmMessage.value = undefined;
  confirmResolve.value = undefined;
  resolve?.(answer);
  void nextTick(() => input.value?.$el.focus());
}

function saveCompose() {
  const resolve = composeResolve.value;
  if (!resolve || !composeValid.value) return;
  composeWaiting.value = true;
  composeOpen.value = false;
  composeResolve.value = undefined;
  resolve(composeDraft.value);
}

function cancelCompose() {
  composeOpen.value = false;
  composeError.value = "";
  composeWaiting.value = false;
  const resolve = composeResolve.value;
  composeResolve.value = undefined;
  resolve?.(undefined);
  void nextTick(() => input.value?.$el.focus());
}

function prompt(message: string, choices?: Completion[]) {
  promptMessage.value = message;
  promptChoices.value = choices;
  promptValue.value = choices?.[0]?.value ?? "";
  return new Promise<string | undefined>((resolve) => {
    promptResolve.value = resolve;
    void nextTick(() => document.querySelector<HTMLElement>(".palette-prompt select, .palette-prompt input")?.focus());
  });
}

function answerPrompt(value?: string) {
  const resolve = promptResolve.value;
  promptMessage.value = undefined;
  promptChoices.value = undefined;
  promptResolve.value = undefined;
  resolve?.(value);
  void nextTick(() => {
    if (!promptMessage.value) input.value?.$el.focus();
  });
}

function trapModalFocus(event: KeyboardEvent) {
  if (event.key !== "Tab") return;
  const root = event.currentTarget as HTMLElement;
  const elements = [...root.querySelectorAll<HTMLElement>("button, textarea, input, select, [tabindex]")]
    .filter(element => element.tabIndex >= 0 && !element.matches(":disabled") && !element.closest("[hidden], [aria-hidden='true']"));
  const current = elements.indexOf(document.activeElement as HTMLElement);
  event.preventDefault();
  elements[(current + (event.shiftKey ? elements.length - 1 : 1)) % elements.length]?.focus();
}

function onConfirmKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") {
    event.preventDefault();
    answerConfirmation(false);
    return;
  }
  trapModalFocus(event);
}

function onComposeKeydown(event: KeyboardEvent) {
  if (event.defaultPrevented) return;
  if (event.key === "Escape") {
    if (event.target instanceof HTMLElement && event.target.closest(".monaco-editor")) return;
    event.preventDefault();
    cancelCompose();
    return;
  }
  trapModalFocus(event);
}

function onPromptKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") {
    event.preventDefault();
    answerPrompt();
    return;
  }
  trapModalFocus(event);
}

function onGlobalKeydown(event: KeyboardEvent) {
  if (event.defaultPrevented || event.isComposing || event.repeat) return;
  const slash = event.key === '/' && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey;
  const commandK = event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey && event.key.toLowerCase() === 'k';
  const controlShiftP = event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey && event.key.toLowerCase() === 'p';
  const legacySlash = (event.altKey || event.metaKey || event.ctrlKey) && event.code === 'Slash';
  if ((slash || legacySlash) && event.target instanceof HTMLElement && (event.target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"]') || event.target.isContentEditable)) return;
  if ((slash || commandK || controlShiftP || legacySlash) && !open.value && !confirmMessage.value && !composeOpen.value && !promptMessage.value) {
    event.preventDefault();
    show();
  }
}

onMounted(() => {
  window.addEventListener("keydown", onGlobalKeydown);
  document.addEventListener('pointerdown', outside);
});
defineExpose({ show, launch });
onBeforeUnmount(() => {
  controller?.abort();
  clearDownload();
  window.removeEventListener("keydown", onGlobalKeydown);
  document.removeEventListener('pointerdown', outside);
  confirmResolve.value?.(false);
  composeResolve.value?.(undefined);
  promptResolve.value?.(undefined);
});
</script>

<template>
  <div ref="root" :class="{ 'palette-inline': inline }" @focusout="focusout">
    <UiButton
      v-if="!inline || !open"
      ref="trigger"
      :class="inline ? 'palette-inline-trigger' : 'palette-trigger'"
      :variant="inline ? 'surface' : undefined"
      type="button"
      aria-label="Open command palette"
      aria-keyshortcuts="/ Meta+K Control+Shift+P"
      title="Command palette: /, ⌘K, Ctrl+Shift+P"
      @click="show"
    >
      <template v-if="inline"><IconSearch :size="18" aria-hidden="true" /><span class="command-title">Search or run a command…</span><kbd>/</kbd></template>
      <template v-else>⌘K <span>/</span></template>
    </UiButton>

    <Teleport to="body" :disabled="inline && !labOpen">
      <div
        v-if="open"
        :class="inline && !labOpen ? 'palette-inline-popover' : 'palette-backdrop'"
        @mousedown.self="close()"
      >
        <section
          ref="labPanel"
          class="palette"
          :class="{ 'palette-lab': labOpen }"
          :role="inline && !labOpen ? 'region' : 'dialog'"
          :aria-modal="inline && !labOpen ? undefined : true"
          :inert="labOpen && confirmMessage ? true : undefined"
          aria-labelledby="palette-title"
          @keydown="onKeydown"
        >
          <template v-if="labOpen">
            <div class="palette-lab-heading">
              <h2 id="palette-title">Lab API</h2>
              <UiButton variant="outline" :disabled="running" @click="close()">Close</UiButton>
            </div>
            <UiSelect
              aria-label="Lab operation"
              :options="labOperations"
              :model-value="operationId"
              :disabled="running"
              @update:model-value="operationId = String($event); result = undefined"
            />
            <template v-if="operation">
              <p>{{ operation.description }}</p>
              <fieldset :disabled="running">
                <ApiForm
                  :key="operationId"
                  :schema="operation.schema"
                  submit-label="Send request"
                  @submit="submitLab"
                />
              </fieldset>
            </template>
          </template>
          <template v-else>
            <h2
              id="palette-title"
              class="sr-only"
            >
              FloatLab command palette
            </h2>
            <div class="palette-command">
              <UiButton
                v-if="engineApi.request"
                class="palette-lab-trigger"
                variant="outline"
                size="small"
                aria-label="Lab API"
                aria-haspopup="dialog"
                :disabled="running"
                @click="openLab"
              >
                Lab API
              </UiButton>
              <label
                class="sr-only"
                for="palette-input"
              >Command</label>
              <UiInput
                id="palette-input"
                ref="input"
                v-model="query"
                class="palette-input"
                role="combobox"
                autocomplete="off"
                spellcheck="false"
                :placeholder="destinations ? 'Search hosts, apps or commands…' : 'Type a FloatLab command…'"
                aria-autocomplete="list"
                aria-controls="palette-options"
                :aria-expanded="completions.length > 0"
                :aria-activedescendant="completions.length ? `palette-option-${active}` : undefined"
                @input="onInput"
              />
            </div>
            <ul
              v-if="completions.length"
              id="palette-options"
              class="palette-options"
              role="listbox"
              aria-label="Command suggestions"
            >
              <li
                v-for="(completion, index) in completions"
                :id="`palette-option-${index}`"
                :key="completion.destination ? completion.destination.kind + completion.destination.id : completion.value"
                role="option"
                :aria-selected="index === active"
                :class="{ active: index === active }"
                @mousedown.prevent="active = index; acceptCompletion()"
              >
                <code>{{ completion.value }}</code><small v-if="completion.description">{{ completion.description }}</small>
              </li>
            </ul>
            <p
              v-else
              class="palette-hint"
            >
              Tab completes · Enter runs · Esc closes
            </p>
          </template>

          <output
            v-if="result"
            class="palette-result"
            :class="`palette-result-${result.kind}`"
            :tabindex="labOpen ? -1 : undefined"
            aria-live="polite"
          >
            <pre v-if="result.kind === 'text'">{{ result.text || 'Request completed.' }}</pre>
            <a v-else-if="result.kind === 'binary'" :href="downloadUrl" download="floatlab-response">Download response ({{ result.data.byteLength }} bytes)</a>
            <table v-else-if="result.kind === 'table'">
              <thead><tr><th
                v-for="column in result.columns"
                :key="column"
              >{{ column }}</th></tr></thead>
              <tbody><tr
                v-for="(row, rowIndex) in result.rows"
                :key="rowIndex"
              ><td
                v-for="(cell, cellIndex) in row"
                :key="cellIndex"
              >{{ cell }}</td></tr></tbody>
            </table>
            <pre v-else-if="result.kind === 'logs'">{{ result.lines.map((line) => `${line.ts} ${line.stream}: ${line.msg}`).join('\n') }}</pre>
            <pre v-else-if="result.kind === 'exec'">{{ result.stdout }}{{ result.stderr }}</pre>
            <p v-else-if="result.kind === 'operation'">{{ result.text ?? `${result.action}${result.state ? `: ${result.state}` : ""}` }}</p>
            <p
              v-else
              role="alert"
            >{{ result.message }}</p>
          </output>
          <p
            v-if="running"
            class="palette-running"
            role="status"
          >
            Running…
            <UiButton type="button" @click="controller?.abort()">Stop</UiButton>
          </p>
        </section>
      </div>
    </Teleport>
  </div>
  <Teleport to="body">
    <div
      v-if="confirmMessage"
      class="palette-backdrop"
      role="presentation"
    >
      <section
        class="palette-modal"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="palette-confirm-title"
        @keydown="onConfirmKeydown"
      >
        <h2 id="palette-confirm-title">
          Confirm command
        </h2>
        <p
          v-if="result?.kind === 'error'"
          role="alert"
        >
          {{ result.message }}
        </p>
        <p>{{ confirmMessage }}</p>
        <div class="palette-actions">
          <UiButton
            ref="cancelButton"
            type="button"
            @click="answerConfirmation(false)"
          >
            Cancel
          </UiButton><UiButton
            type="button"
            class="danger"
            autofocus
            @click="answerConfirmation(true)"
          >
            Confirm
          </UiButton>
        </div>
      </section>
    </div>

    <div
      v-if="composeOpen"
      class="palette-backdrop palette-compose"
      role="presentation"
    >
      <section
        class="palette-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="palette-compose-title"
        @keydown="onComposeKeydown"
      >
        <h2 id="palette-compose-title">
          Edit Compose
        </h2>
        <ComposeEditor
          id="palette-compose-input"
          v-model="composeDraft"
          :validation-error="composeError"
          autofocus
          @validity="composeValid = $event"
        />
        <div class="palette-actions">
          <UiButton
            type="button"
            @click="cancelCompose"
          >
            Cancel
          </UiButton><UiButton
            type="button"
            class="primary"
            :disabled="!composeValid"
            @click="saveCompose"
          >
            Save
          </UiButton>
        </div>
      </section>
    </div>

    <div
      v-if="promptMessage"
      class="palette-backdrop palette-prompt"
      role="presentation"
    >
      <form
        class="palette-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="palette-prompt-title"
        @keydown="onPromptKeydown"
        @submit.prevent="answerPrompt(promptValue)"
      >
        <h2 id="palette-prompt-title">
          {{ promptMessage }}
        </h2>
        <label
          class="sr-only"
          for="palette-prompt-input"
        >{{ promptMessage }}</label>
        <UiSelect
          v-if="promptChoices"
          id="palette-prompt-input"
          v-model="promptValue"
          :options="promptChoices.map(choice => ({ value: choice.value, label: `${choice.value}${choice.description ? ` — ${choice.description}` : ''}` }))"
        />
        <UiInput
          v-else
          id="palette-prompt-input"
          v-model="promptValue"
          autocomplete="off"
        />
        <div class="palette-actions">
          <UiButton
            type="button"
            @click="answerPrompt()"
          >
            Cancel
          </UiButton>
          <UiButton
            type="submit"
            class="primary"
          >
            Continue
          </UiButton>
        </div>
      </form>
    </div>
  </Teleport>
</template>
