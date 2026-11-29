<script setup lang="ts">
defineProps<{ accept?: string; disabled?: boolean; required?: boolean }>()
const emit = defineEmits<{ change: [file: globalThis.File | undefined] }>()
function changed(event: globalThis.Event) { emit('change', (event.target as globalThis.HTMLInputElement).files?.[0]) }
</script>
<template><input class="ui-file-input" type="file" :accept="accept" :disabled="disabled" :required="required" @change="changed" /></template>
<style scoped>
.ui-file-input { max-width: 100%; min-height: 36px; color: var(--text-primary); font: inherit; }
.ui-file-input::file-selector-button { min-height: 36px; margin-right: 12px; padding: 0 12px; border: 1px solid var(--line); border-radius: var(--radius); color: var(--text-primary); background: var(--surface-default); font: inherit; cursor: pointer; }
.ui-file-input:disabled { opacity: .5; }
.ui-file-input:focus-visible { outline: 2px solid var(--omarchy-accent); outline-offset: 2px; }
</style>
