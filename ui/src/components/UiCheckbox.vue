<script setup lang="ts">
defineProps<{ modelValue: boolean; label?: string; disabled?: boolean; indeterminate?: boolean }>()
defineEmits<{ 'update:modelValue': [value: boolean] }>()
</script>
<template>
  <input class="ui-checkbox" type="checkbox" :checked="modelValue" :indeterminate="indeterminate" :disabled="disabled" :aria-label="label" @change="$emit('update:modelValue', ($event.target as HTMLInputElement).checked)" />
</template>
<style scoped>
.ui-checkbox { appearance: none; flex: 0 0 auto; width: 14px; height: 14px; margin: 0; border: 1px solid var(--omarchy-light-foreground); border-radius: 2px; background: var(--surface-recessed); cursor: pointer; }
.ui-checkbox:checked, .ui-checkbox:indeterminate { border-color: var(--omarchy-accent); background: var(--omarchy-accent); }
.ui-checkbox:checked::after { content: '✓'; display: block; color: var(--surface-recessed); font-size: 11px; line-height: 12px; text-align: center; }
.ui-checkbox:indeterminate::after { content: '−'; display: block; color: var(--surface-recessed); font-size: 11px; line-height: 12px; text-align: center; }
.ui-checkbox:disabled { cursor: default; opacity: .4; }
</style>
