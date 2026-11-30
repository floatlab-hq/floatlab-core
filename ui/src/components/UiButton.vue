<script setup lang="ts">
withDefaults(
  defineProps<{
    variant?: 'default' | 'plain' | 'primary' | 'outline' | 'ghost' | 'surface' | 'soft'
    size?: 'default' | 'small'
  }>(),
  { variant: 'default', size: 'default' },
)
</script>

<template>
  <button
    type="button"
    class="button"
    :class="[variant !== 'default' && variant, size !== 'default' && size]"
  >
    <slot></slot>
  </button>
</template>

<style scoped>
.button.soft { min-height: 32px; padding: 0 16px; border: 0; border-radius: 8px; background: color-mix(in srgb, var(--surface-default) 65%, transparent); color: var(--text-primary); font-family: var(--font-ui); font-size: 12px; font-weight: 400; }
</style>
