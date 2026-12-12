<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import UiFlipCount from '../UiFlipCount.vue'
import { IconSettings, IconSparklesFilled } from '@tabler/icons-vue'
import UiButton from '../UiButton.vue'
import UiAssetIcon from './UiAssetIcon.vue'

const props = withDefaults(defineProps<{ errorCount?: number; warningCount?: number; eventsOpen?: boolean; live?: boolean }>(), { errorCount: 0, warningCount: 0, eventsOpen: false })
const eventSummary = computed(() => `${props.errorCount} recent errors, ${props.warningCount} recent warnings`)
const emit = defineEmits<{ (event: 'command' | 'settings' | 'notifications' | 'events' | 'nodeKey' | 'logout'): void; (event: 'manage', name: string): void }>()
const management = [
  ['members', 'Lab members'], ['network', 'Network settings'], ['system', 'System settings'],
  ['activity', 'Activity & logs'],
] as const
const settingsOpen = ref(false)
const settingsRoot = ref<HTMLElement>()
const settingsId = useId()
function closeSettings(focus = false) {
  settingsOpen.value = false
  if (focus) settingsRoot.value?.querySelector('button')?.focus()
}
function outside(event: globalThis.PointerEvent) {
  if (!settingsRoot.value?.contains(event.target as globalThis.Node)) closeSettings()
}
function focusOut(event: globalThis.FocusEvent) {
  if (!settingsRoot.value?.contains(event.relatedTarget as globalThis.Node)) closeSettings()
}
function selectSetting(action: 'settings' | 'notifications' | 'nodeKey' | 'logout') {
  closeSettings(true)
  emit(action)
}
onMounted(() => document.addEventListener('pointerdown', outside))
onBeforeUnmount(() => document.removeEventListener('pointerdown', outside))
</script>

<template>
  <header class="dashboard-navigation">
    <a class="dashboard-brand" href="#dashboard" aria-label="FloatLab dashboard">
      <UiAssetIcon src="/assets/dashboard/figma/direction/logo.svg" :size="30" />
      <span>FloatLab</span>
    </a>
    <div class="dashboard-command-container">
      <slot name="command">
        <UiButton class="dashboard-command" variant="surface" aria-haspopup="dialog" aria-label="Command Palette" @click="$emit('command')">
          <span class="command-title">Command Palette <span class="command-hint">Search apps, hosts, actions, cli and more</span></span>
          <IconSparklesFilled :size="12" aria-hidden="true" />
        </UiButton>
      </slot>
    </div>
    <UiButton variant="surface" class="dashboard-events" :class="{ 'has-errors': errorCount > 0, 'has-warnings': !errorCount && warningCount > 0 }" :aria-label="`Events: ${eventSummary}`" :aria-expanded="eventsOpen" :title="eventSummary" @click="$emit('events')">
      <span>Events</span><UiFlipCount :count="errorCount || warningCount" />
    </UiButton>
    <div ref="settingsRoot" class="dashboard-settings-container" @keydown.esc.stop="closeSettings(true)" @focusout="focusOut">
      <UiButton variant="surface" class="dashboard-settings" aria-label="Settings" :aria-expanded="settingsOpen" :aria-controls="settingsId" @click="settingsOpen = !settingsOpen"><IconSettings :size="20" aria-hidden="true" /></UiButton>
      <div v-if="settingsOpen" :id="settingsId" class="dashboard-settings-dropdown" role="group" aria-label="Settings actions">
        <template v-if="live">
          <UiButton v-for="[action, label] in management" :key="action" variant="ghost" @click="closeSettings(true); emit('manage', action)">{{ label }}</UiButton>
        </template>
        <UiButton variant="ghost" @click="selectSetting('settings')">Alert rules</UiButton>
        <UiButton variant="ghost" @click="selectSetting('notifications')">Notification destinations</UiButton>
        <UiButton variant="ghost" @click="selectSetting('nodeKey')">Node key</UiButton>
        <UiButton variant="ghost" @click="selectSetting('logout')">Sign out</UiButton>
      </div>
    </div>
  </header>
</template>

<style scoped>
.dashboard-navigation { display: flex; align-items: center; gap: 10px; height: 48px; font-family: var(--font-ui); }
.dashboard-brand { display: inline-flex; align-items: center; gap: 10px; color: var(--text-primary); text-decoration: none; font-size: 24px; font-weight: 600; line-height: 35px; }
.dashboard-brand .asset-icon { color: var(--omarchy-accent); }
.dashboard-command-container { margin-left: auto; min-width: 0; }.dashboard-command-container:has(.command-console) { flex: 1; }
.dashboard-command { width: 32px; min-height: 32px; padding: 0; justify-content: center; border-radius: 8px; background: transparent; }.command-title { display: none; }
.command-hint { color: var(--text-placeholder); }
.dashboard-events { gap: 5px; min-height: 32px; padding: 0 8px; border-radius: 8px; background: transparent; font-size: 12px; }.dashboard-events > span:first-child { display: none; }
.dashboard-events.has-errors { color: var(--status-error); }
.dashboard-events.has-warnings { color: var(--status-warning); }
.dashboard-settings-container { position: relative; }
.dashboard-settings { width: 32px; min-height: 32px; padding: 0; border-radius: 8px; background: transparent; }
.dashboard-settings-dropdown { position: absolute; z-index: 5; right: 0; top: calc(100% + 8px); display: grid; min-width: 220px; max-height: 75vh; overflow-y: auto; padding: 4px; background: var(--surface-recessed); border: 1px solid var(--line); border-radius: var(--radius); }
.dashboard-settings-dropdown .button { text-align: left; }
@media (max-width: 800px) { .command-hint { display: none; } }
@media (max-width: 500px) { .command-title { display: none; } .dashboard-command { padding: 0; justify-content: center; } }
</style>
