<script setup lang="ts">
import { IconSparklesFilled } from '@tabler/icons-vue'
import type { LabEvent } from '../../dashboard/types'
import UiButton from '../UiButton.vue'
import UiNodePlate from './UiNodePlate.vue'

defineProps<{ events: LabEvent[]; readonly?: boolean; dense?: boolean }>()
defineEmits<{ select: [eventId: string] }>()
const labels = { error: 'ERR', info: 'INFO', warning: 'WARN' }
</script>

<template>
  <section class="lab-event-log" :class="{ dense }" aria-label="Recent lab events">
    <div v-for="event in events" :key="event.id" class="lab-event-row" :class="event.tone">
      <span>{{ labels[event.tone] }}</span><time>{{ event.time }}</time>
      <UiNodePlate :name="event.host" />
      <span class="event-source">{{ event.source }}</span><span class="event-message">{{ event.message }}</span>
      <UiButton v-if="event.tone === 'error' && !readonly" variant="plain" class="event-action" :aria-label="`Inspect ${event.source} event`" @click="$emit('select', event.id)"><IconSparklesFilled :size="12" aria-hidden="true" /></UiButton>
    </div>
  </section>
</template>

<style scoped>
.lab-event-log { container-type: inline-size; }
.lab-event-row { display: grid; grid-template-columns: 34px 158px auto minmax(0,1fr) auto; align-items: center; gap: 4px 12px; padding: 12px 0; color: var(--text-secondary); font-size: 13px; line-height: 1.5; overflow-wrap: anywhere; }
.lab-event-row + .lab-event-row { border-top: 1px solid var(--line); }
.lab-event-row > span:first-child { font: 500 11px var(--font-mono); }
.error > span:first-child { color: var(--status-error); }
.warning { color: var(--text-secondary); font-style: normal; }
.warning > span:first-child { color: var(--status-warning); }
.lab-event-row time { color: var(--dim); font-size: 12px; }
.event-source { font-weight: 600; }
.event-message { grid-column: 4; color: var(--dim); }
.event-action { grid-column: 5; grid-row: 1; }
@container (max-width: 610px) {
  .lab-event-row { grid-template-columns: 34px minmax(0,1fr) auto auto; gap: 6px; }
  .event-action { grid-column: 4; }
  .event-source, .event-message { grid-column: 1/-1; }
}
.lab-event-log.dense { gap: 0; }
.dense .lab-event-row { min-height: 30px; border-bottom: 1px solid var(--surface-default); border-radius: 0; background: transparent; font-size: 10px; padding: 0; }
.dense .lab-event-row time { font-size: 10px; }
</style>
