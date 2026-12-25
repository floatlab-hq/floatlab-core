<script setup lang="ts">
withDefaults(defineProps<{ open?: boolean }>(), { open: false })
defineEmits<{ closed: [] }>()
</script>
<template>
  <div class="split-view" :class="{ 'is-open': open, persistent: $slots.idle }">
    <div class="split-main"><slot /></div>
    <div v-if="!open && $slots.idle" class="split-idle"><slot name="idle" /></div>
    <Transition name="detail-slide" @after-leave="$emit('closed')"><div v-if="open" class="split-detail"><slot name="detail" /></div></Transition>
  </div>
</template>
<style scoped>
.split-view { display: grid; grid-template-columns: minmax(0, 1fr) 0fr; gap: 0; align-items: start; transition: grid-template-columns 280ms cubic-bezier(.22,1,.36,1), gap 280ms ease; }
.split-view.is-open { grid-template-columns: minmax(320px, .46fr) minmax(0, 1fr); gap: 18px; }
.split-main, .split-detail { min-width: 0; }
.split-detail { position: sticky; top: 16px; max-height: calc(100dvh - 32px); overflow: auto; }
.detail-slide-enter-active, .detail-slide-leave-active { transition: transform 280ms cubic-bezier(.22,1,.36,1), opacity 200ms ease; }
.detail-slide-enter-from, .detail-slide-leave-to { transform: translateX(32px); opacity: 0; }
.split-view.persistent { min-height: 0; flex: 1; grid-template-columns: clamp(352px, 32%, 464px) minmax(0, 1fr); grid-template-rows: minmax(0, 1fr); gap: 16px; align-items: stretch; transition: none; }
.persistent > * { grid-row: 1; overflow: auto; min-width: 0; scrollbar-width: thin; scrollbar-color: var(--line) transparent; }
.persistent .split-main { grid-column: 1; }
.persistent :is(.split-detail, .split-idle) { grid-column: 2; }
.persistent .detail-slide-leave-active { display: none; }
@media (max-width: 900px) {
.split-view.persistent { grid-template-columns: minmax(0,1fr); }
.persistent .split-idle { display: none; }
.persistent .split-detail { grid-column: 1; }
.split-view.is-open { grid-template-columns: minmax(0,1fr); gap: 0; } .is-open .split-main { display: none; } }
@media (prefers-reduced-motion: reduce) { .split-view, .detail-slide-enter-active, .detail-slide-leave-active { transition: none; } .detail-slide-enter-from, .detail-slide-leave-to { transform: none; } }
</style>
