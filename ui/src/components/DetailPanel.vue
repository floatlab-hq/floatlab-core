<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { IconArrowLeft, IconX } from '@tabler/icons-vue'
import UiButton from './UiButton.vue'
defineProps<{ title: string }>()
defineEmits<{ close: [] }>()
const panel = ref<HTMLElement>()
onMounted(() => {
  panel.value?.focus({ preventScroll: true })
  panel.value?.closest('.split-detail')?.scrollTo?.(0, 0)
})
</script>
<template>
  <section ref="panel" class="detail-panel" :aria-label="title" tabindex="-1" @keydown.esc.stop="$emit('close')">
    <UiButton class="panel-back" variant="plain" @click="$emit('close')"><IconArrowLeft :size="17" aria-hidden="true" /> Back to overview</UiButton>
    <header>
      <slot name="identity" /><h1>{{ title }}</h1>
      <UiButton class="panel-close" variant="ghost" aria-label="Close detail panel" @click="$emit('close')"><IconX :size="18" aria-hidden="true" /></UiButton>
    </header>
    <slot />
  </section>
</template>
<style scoped>
.detail-panel { min-width: 0; padding: clamp(18px, 2.4vw, 36px); border-radius: 16px; background: var(--surface-recessed); color: var(--text-secondary); outline: none; overflow-wrap: anywhere; font-size: var(--text-control); line-height: 1.55; container-type: inline-size; --plate-surface: var(--surface-default); }
header { display: flex; align-items: center; gap: 12px; min-height: 40px; margin-bottom: 20px; }
h1 { flex: 1; min-width: 0; margin: 0; font-size: 24px; line-height: 1.25; font-weight: 600; color: var(--text-primary); letter-spacing: -.035em; }
.panel-close { width: 40px; padding: 0; display: grid; place-items: center; color: var(--dim); }
.panel-back { display: none; }
@media (max-width: 900px) {
  .panel-close { display: none; }
  .panel-back { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; color: var(--omarchy-accent); margin-bottom: 8px; }
  .detail-panel { padding: 8px 16px 20px; }
}
</style>
