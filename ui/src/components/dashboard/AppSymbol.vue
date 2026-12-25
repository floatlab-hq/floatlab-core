<script setup lang="ts">
import { computed } from 'vue'
import { IconCameraFilled, IconCloudFilled, IconDatabaseFilled, IconHomeFilled, IconLockFilled, IconPlayerPlayFilled, IconServer } from '@tabler/icons-vue'
import UiAssetIcon from './UiAssetIcon.vue'

const props = defineProps<{ name: string; logo?: string }>()
const logos = new Map([
  ['postgres', 'Postgresql'], ['postgresql', 'Postgresql'], ['immich', 'Immich'],
  ['nginx', 'Nginx'], ['paperless', 'PaperlessNgx'], ['paperless-ngx', 'PaperlessNgx'],
])

const symbols = new Map([
  ['homeassistant', IconHomeFilled], ['jellyfin', IconPlayerPlayFilled], ['plex', IconPlayerPlayFilled],
  ['nextcloud', IconCloudFilled], ['vaultwarden', IconLockFilled], ['frigate', IconCameraFilled],
  ['portainer', IconServer], ['mysql', IconDatabaseFilled], ['mariadb', IconDatabaseFilled],
])
const normalized = computed(() => props.name.toLowerCase().replace(/ \(cached\)$/, ''))
const asset = computed(() => {
  const logo = logos.get(normalized.value)
  return props.logo || (logo && `/assets/dashboard/imgSelfhSt${logo}Monochrome.svg`)
})
const symbol = computed(() => symbols.get(normalized.value.replace(/[-_ ]/g, '')))
</script>

<template>
  <span class="app-symbol" aria-hidden="true">
    <UiAssetIcon v-if="asset" :src="asset" :size="19" />
    <component :is="symbol" v-else-if="symbol" :size="18" />
    <template v-else>{{ name.slice(0, 2).toUpperCase() }}</template>
  </span>
</template>

<style scoped>
.app-symbol { flex: none; font: 600 13px var(--font-mono); display: grid; place-items: center; width: 34px; height: 34px; background: var(--surface-default); border-radius: 10px; color: var(--text-secondary); }
</style>
