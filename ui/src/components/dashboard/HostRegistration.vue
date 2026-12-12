<script setup lang="ts">
import { onMounted, ref } from 'vue'
import type { HttpApi, Node } from '@floatlab/client'
import { coreForms } from '../../forms'
import type { FormValues } from '../../forms/schema'
import ApiForm from '../ApiForm.vue'
import UiButton from '../UiButton.vue'
import { mutate, useManagementRequest } from './management'

const props = defineProps<{ api: HttpApi; node?: Node }>()
const emit = defineEmits<{ changed: []; removed: []; unauthorized: [] }>()
const { run, busy, notice, error } = useManagementRequest(() => emit('unauthorized'))
const values = ref<FormValues>({})
const loaded = ref(!props.node)
const confirming = ref(false)
const path = props.node ? '/nodes/' + encodeURIComponent(props.node.id) : '/nodes'

function load() {
  return run(async () => {
    const { name, hostname, zfs_pool, addresses, role } = await props.api.request(path) as Node
    values.value = { name, hostname, zfs_pool, addresses: addresses ?? [], role }
    loaded.value = true
  })
}
function save(body: Record<string, unknown>) {
  return run(async () => {
    await mutate(props.api, path, props.node ? 'PUT' : 'POST', body)
    notice.value = props.node ? 'Host settings saved.' : 'Host registered.'
    if (!props.node) values.value = {}
    emit('changed')
  })
}
function deregister() {
  return run(async () => {
    await mutate(props.api, path, 'DELETE')
    emit('removed')
  })
}
onMounted(() => { if (props.node) void load() })
</script>
<template>
  <section aria-label="Host registration">
    <p v-if="!node">Register a host record manually. To enroll an appliance in this lab, use an invitation.</p>
    <ApiForm v-if="loaded" v-model="values" :schema="node ? coreForms.NodeUpdate : coreForms.NodeCreate" :submit-label="node ? 'Save changes' : 'Register host'" :busy="busy" @submit="save" />
    <p v-else-if="busy" role="status">Loading host settings…</p>
    <UiButton v-else @click="load">Retry</UiButton>
    <p v-if="notice" role="status">{{ notice }}</p>
    <section v-if="loaded && node">
      <h3>Deregister host</h3>
      <p>Only unassigned hosts can be deregistered. For enrolled hosts, use Lab members to preview removal.</p>
      <UiButton v-if="!confirming" variant="outline" :disabled="busy" @click="confirming = true">Deregister…</UiButton>
      <template v-else>
        <p>Remove the registration for {{ node.name }} ({{ node.id }})?</p>
        <UiButton :disabled="busy" @click="deregister">Confirm deregistration</UiButton>
        <UiButton :disabled="busy" variant="plain" @click="confirming = false">Cancel</UiButton>
      </template>
    </section>
    <p v-if="error" role="alert">{{ error }}</p>
  </section>
</template>
<style scoped>
h3 { margin-top: var(--space-5); font-size: var(--text-subheading); }
[role="alert"] { color: var(--status-error); }
</style>
