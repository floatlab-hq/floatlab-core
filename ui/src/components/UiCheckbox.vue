<script setup lang="ts">
const checked = defineModel<boolean>({ default: false })
</script>

<template><input v-model="checked" type="checkbox" class="ui-checkbox" /></template>

<style scoped>
.ui-checkbox { width: 16px; height: 16px; margin: 0; padding: 0; accent-color: var(--omarchy-accent); }
.ui-checkbox:focus-visible { outline: 2px solid var(--omarchy-accent); outline-offset: 3px; }
</style>
