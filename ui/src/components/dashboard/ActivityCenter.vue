<script setup lang="ts">
import { ref } from 'vue'
import UiTabs from '../UiTabs.vue'
import ActivityInbox from './ActivityInbox.vue'
import AlertRules from './AlertRules.vue'
import ActivityExplorer from './ActivityExplorer.vue'
import type { ActivityEvents, ActivityProps } from './activity'

const props = defineProps<ActivityProps & { initialTab?: 'alerts' | 'rules' | 'notifications' | 'logs' | 'audit' | 'metrics' | 'events' }>()
const emit = defineEmits<ActivityEvents>()
const tab = ref(props.initialTab ?? 'alerts')
const tabs = [
  { id: 'alerts', label: 'Alerts' }, { id: 'rules', label: 'Alert rules' }, { id: 'notifications', label: 'Notifications' },
  { id: 'logs', label: 'Log search' }, { id: 'audit', label: 'Audit log' }, { id: 'metrics', label: 'Metrics' }, { id: 'events', label: 'Live events' },
]
</script>

<template>
  <UiTabs v-model="tab" :tabs="tabs" label="Lab activity">
    <AlertRules v-if="tab === 'rules'" :api="api" :nodes="nodes" :stacks="stacks" @changed="emit('changed')" @unauthorized="emit('unauthorized')" />
    <ActivityInbox v-else-if="tab === 'alerts' || tab === 'notifications'" :key="tab" :view="tab" :api="api" :nodes="nodes" :stacks="stacks" @changed="emit('changed')" @unauthorized="emit('unauthorized')" />
    <ActivityExplorer v-else :key="tab" :view="tab" :api="api" :stacks="stacks" @unauthorized="emit('unauthorized')" />
  </UiTabs>
</template>
