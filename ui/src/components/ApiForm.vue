<script setup lang="ts">
import { ref, useId } from 'vue'
import type { FormSchema, FormValues } from '../forms/schema'
import UiInput from './UiInput.vue'
import UiTextarea from './UiTextarea.vue'
import UiSwitch from './UiSwitch.vue'
import UiSelect from './UiSelect.vue'
import UiButton from './UiButton.vue'
const props = withDefaults(defineProps<{ schema: FormSchema; submitLabel?: string; busy?: boolean }>(), { submitLabel: 'Save changes' })
const model = defineModel<FormValues>({ default: () => ({}) })
const emit = defineEmits<{ submit: [values: Record<string, unknown>] }>()
const id = useId()
const error = ref('')
function rows(key: string) {
  const value = model.value[key]
  return Array.isArray(value) ? value : []
}
function update(key: string, values: Record<string, string>[]) {
  model.value = { ...model.value, [key]: values }
}
function change(key: string, index: number, name: string, value: string) {
  update(key, rows(key).map((row, i) => i === index ? { ...row, [name]: value } : row))
}
function submit() {
  error.value = ''
  const payload: Record<string, unknown> = {}
  for (const field of props.schema.fields) {
    const value = model.value[field.key] ?? field.default
    if (value === undefined || value === '') continue
    if (field.type === 'annotations') {
      const entries = rows(field.key).map(row => [row.name?.trim(), row.value])
      if (entries.some(([name]) => !name) || new Set(entries.map(([name]) => name)).size !== entries.length) {
        error.value = 'Give each annotation a unique name.'
        return
      }
      payload[field.key] = Object.fromEntries(entries)
    } else payload[field.key] = value
  }
  emit('submit', payload)
}
</script>
<template>
  <form class="api-form" @submit.prevent="submit">
    <template v-for="field in schema.fields" :key="field.key">
      <fieldset v-if="field.type === 'addresses' || field.type === 'annotations'">
        <legend>{{ field.type === 'addresses' ? 'IPv6 addresses' : 'Annotations' }}</legend>
        <div v-for="(row, index) in rows(field.key)" :key="index" class="entry">
          <template v-if="field.type === 'addresses'">
            <UiSelect :aria-label="'Address type ' + (index + 1)" required :options="field.options ?? []" :model-value="row.type" @update:model-value="change(field.key, index, 'type', String($event))" />
            <UiInput variant="field" :aria-label="'IPv6 address ' + (index + 1)" placeholder="IPv6 address / prefix" required :model-value="row.address" @update:model-value="change(field.key, index, 'address', $event)" />
            <UiInput variant="field" :aria-label="'Interface ' + (index + 1)" placeholder="Interface" required :model-value="row.interface" @update:model-value="change(field.key, index, 'interface', $event)" />
          </template>
          <template v-else>
            <UiInput variant="field" :aria-label="'Name ' + (index + 1)" placeholder="Name" required :model-value="row.name" @update:model-value="change(field.key, index, 'name', $event)" />
            <UiInput variant="field" :aria-label="'Value ' + (index + 1)" placeholder="Value" :model-value="row.value" @update:model-value="change(field.key, index, 'value', $event)" />
          </template>
          <UiButton variant="plain" :aria-label="'Remove ' + (field.type === 'addresses' ? 'address ' : 'annotation ') + (index + 1)" @click="update(field.key, rows(field.key).filter((_, i) => index !== i))">Remove</UiButton>
        </div>
        <UiButton variant="soft" @click="update(field.key, [...rows(field.key), field.type === 'addresses' ? { type: 'LAN-6', address: '', interface: '' } : { name: '', value: '' }])">Add {{ field.type === 'addresses' ? 'address' : 'annotation' }}</UiButton>
      </fieldset>
      <div v-else class="form-field">
        <label :for="`${id}-${field.key}`">{{ field.label }}<span v-if="field.required"> *</span><small v-if="field.description" :id="`${id}-${field.key}-hint`">{{ field.description }}</small></label>
        <UiSwitch v-if="field.type === 'boolean'" :id="`${id}-${field.key}`" :label="field.label" :model-value="Boolean(model[field.key] ?? field.default)" @update:model-value="model = { ...model, [field.key]: $event }" />
        <UiSelect v-else-if="field.type === 'enum'" :id="`${id}-${field.key}`" :options="field.options ?? []" :model-value="String(model[field.key] ?? field.default ?? '')" :required="field.required" @update:model-value="model = { ...model, [field.key]: String($event) }" />
        <UiTextarea v-else-if="field.type === 'multiline'" :id="`${id}-${field.key}`" :model-value="String(model[field.key] ?? '')" :required="field.required" :aria-describedby="field.description ? `${id}-${field.key}-hint` : undefined" @update:model-value="model = { ...model, [field.key]: $event }" />
        <UiInput v-else :id="`${id}-${field.key}`" variant="field" :model-value="String(model[field.key] ?? '')" :required="field.required" :aria-describedby="field.description ? `${id}-${field.key}-hint` : undefined" @update:model-value="model = { ...model, [field.key]: $event }" />
      </div>
    </template>
    <p v-if="error" role="alert">{{ error }}</p>
    <UiButton type="submit" variant="surface" :disabled="busy">{{ submitLabel }}</UiButton>
  </form>
</template>
<style scoped>
fieldset { min-width: 0; padding: var(--space-3); border: 1px solid var(--line); margin: 0 0 var(--space-4); }
legend { font-size: var(--text-control); }
.entry { display: flex; flex-wrap: wrap; gap: var(--space-2); margin-bottom: var(--space-2); align-items: center; }
.entry input { min-width: 0; flex: 1 1 9rem; }
.form-field { display: flex; align-items: center; justify-content: space-between; gap: 16px; min-height: 60px; margin-bottom: 16px; }
label { min-width: 0; color: var(--text-secondary); font-size: var(--text-meta); line-height: 17px; text-transform: capitalize; }
small { display: block; max-width: 48ch; font-size: 10px; line-height: 16px; text-transform: none; }
.form-field > input, .form-field > select, textarea { width: 220px; max-width: 50%; }
[role="alert"] { color: var(--status-error); font-size: var(--text-status); }
@media (max-width: 500px) { .form-field { align-items: start; flex-direction: column; gap: 8px; } .form-field > input, .form-field > select, textarea { width: 100%; max-width: 100%; } }
</style>
