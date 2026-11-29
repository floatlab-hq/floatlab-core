<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { defaultSchedules, inspectPlacement, placementRoles, writePlacement, type Assignment, type PlacementRole } from '../../compose/placement'
import UiButton from '../UiButton.vue'
import UiCheckbox from '../UiCheckbox.vue'
import UiInput from '../UiInput.vue'
import UiSelect from '../UiSelect.vue'

const props = defineProps<{ nodes: { name: string }[]; readOnly?: boolean; disabled?: boolean; fallback?: Assignment[] }>()
const source = defineModel<string>({ required: true })
const placement = computed(() => inspectPlacement(source.value))
const assignments = computed(() => placement.value?.assignments)
const canEdit = computed(() => placement.value?.editable === true && !props.readOnly && !props.disabled)
type Section = PlacementRole | 'available'
const labels: Record<Section, string> = { primary: 'Primary', secondary: 'Secondary', backup: 'Backup', available: 'Available' }
const options = placementRoles.map(value => ({ value, label: labels[value] }))
const sections = computed(() => {
  const assigned = assignments.value?.length ? assignments.value : props.fallback ?? []
  return [...placementRoles, 'available' as const].map(role => ({
    role,
    rows: role === 'available'
      ? props.nodes.filter(node => !assigned.some(value => value.name === node.name)).map(node => ({ name: node.name, assignment: undefined }))
      : assigned.filter(value => value.role === role).map(assignment => ({ name: assignment.name, assignment })),
  })).filter(section => section.role !== 'available' || !props.readOnly)
})
const dragging = ref<string>()
const generatedSchedules = new Map<string, string>()
watch(assignments, values => {
  if (!values) return
  for (const [name, schedule] of generatedSchedules) {
    if (!values.some(node => node.name === name && node.snapshots === schedule)) generatedSchedules.delete(name)
  }
})

function assignRole(node: Assignment | undefined, name: string, role: PlacementRole): Assignment {
  let snapshots = node?.snapshots
  if (node?.role !== role && (snapshots === undefined || snapshots === generatedSchedules.get(name))) {
    snapshots = defaultSchedules[role] || undefined
    if (snapshots === undefined) generatedSchedules.delete(name)
    else generatedSchedules.set(name, snapshots)
  }
  return { ...node, name, role, snapshots }
}

function place(name: string, role: Section, before?: string) {
  if (!canEdit.value || before === name) return
  const assigned = assignments.value ?? []
  const previous = assigned.find(node => node.name === name)
  const next = assigned.filter(node => node.name !== name)
  if (role === 'available') {
    generatedSchedules.delete(name)
  } else {
    if (role === 'primary') {
      const oldPrimary = next.findIndex(node => node.role === 'primary')
      const old = next[oldPrimary]
      if (old) next.splice(oldPrimary, 1, assignRole(old, old.name, previous?.role === 'secondary' ? 'secondary' : 'backup'))
    }
    const moved = assignRole(previous, name, role)
    const index = next.findIndex(node => node.name === before && node.role === role)
    if (index < 0) next.push(moved)
    else next.splice(index, 0, moved)
  }
  const ordered = placementRoles.flatMap(current => next.filter(node => node.role === current).map((node, index) => ({
    ...node, priority: current === 'primary' ? undefined : index + 1,
  })))
  source.value = writePlacement(source.value, ordered)
}

function toggle(name: string, checked: boolean) {
  place(name, checked ? (assignments.value?.some(node => node.role === 'primary') ? 'backup' : 'primary') : 'available')
}

function chooseRole(name: string, value: string | string[]) {
  const role = placementRoles.find(role => role === value)
  if (role) place(name, role)
}

function moveInGroup(role: Section, name: string, offset: number) {
  if (role === 'available') return
  const names = assignments.value?.filter(node => node.role === role).map(node => node.name) ?? []
  const index = names.indexOf(name)
  place(name, role, names[index + (offset > 0 ? 2 : -1)])
}

function changeSchedule(name: string, value: string, useDefault = false) {
  if (!canEdit.value) return
  if (useDefault) generatedSchedules.set(name, value)
  else generatedSchedules.delete(name)
  source.value = writePlacement(source.value, (assignments.value ?? []).map(node => node.name === name ? { ...node, snapshots: value } : node))
}

function beginDrag(event: globalThis.DragEvent, name: string) {
  if (!canEdit.value || !event.dataTransfer) return
  dragging.value = name
  event.dataTransfer.effectAllowed = 'move'
  event.dataTransfer.setData('text/plain', name)
}

function dragOver(event: globalThis.DragEvent) {
  if (canEdit.value && dragging.value) event.preventDefault()
}

function drop(event: globalThis.DragEvent, role: Section, before?: string) {
  if (!canEdit.value || !dragging.value) return
  event.preventDefault()
  place(dragging.value, role, before)
  dragging.value = undefined
}
</script>

<template>
  <aside class="placement" aria-label="Node placement">
    <h3>Node placement</h3>
    <p v-if="readOnly">Saved placement</p>
    <p v-if="assignments === undefined && !readOnly" role="status">Fix the YAML to use the node list.</p>
    <p v-else-if="!readOnly && placement && !placement.editable" role="status">Edit shared placement anchors in the YAML.</p>
    <section v-for="{ role, rows } in sections" :key="role" :aria-label="labels[role]" @dragover="dragOver" @drop="drop($event, role)">
      <h4>{{ labels[role] }}</h4>
      <p v-if="!rows.length" class="empty">{{ role === 'primary' ? 'No primary selected' : 'None' }}</p>
      <ul v-else>
        <li v-for="({ name, assignment }, index) in rows" :key="name" :draggable="canEdit" @dragstart="beginDrag($event, name)" @dragend="dragging = undefined" @drop.stop="drop($event, role, name)">
          <div class="node-line">
            <label><UiCheckbox v-if="!readOnly" :model-value="!!assignment" :disabled="!canEdit" @update:model-value="toggle(name, $event)" />{{ name }}</label>
            <template v-if="!readOnly && assignment">
              <UiSelect :aria-label="`Role for ${name}`" :model-value="role" :options="options" :disabled="!canEdit" @update:model-value="chooseRole(name, $event)" />
              <template v-if="role === 'secondary' || role === 'backup'">
                <UiButton variant="plain" size="small" :aria-label="`Move ${name} earlier`" :disabled="!canEdit || index === 0" @click="moveInGroup(role, name, -1)">↑</UiButton>
                <UiButton variant="plain" size="small" :aria-label="`Move ${name} later`" :disabled="!canEdit || index === rows.length - 1" @click="moveInGroup(role, name, 1)">↓</UiButton>
              </template>
            </template>
          </div>
          <div v-if="assignment && !readOnly" class="schedule">
            <UiInput :model-value="assignment.snapshots ?? ''" :aria-label="`Snapshot schedule for ${name}`" placeholder="No snapshot schedule" :disabled="!canEdit" @update:model-value="changeSchedule(name, $event)" />
            <UiButton v-if="role !== 'available' && defaultSchedules[role] && assignment.snapshots !== defaultSchedules[role]" variant="plain" size="small" :disabled="!canEdit" @click="changeSchedule(name, defaultSchedules[role], true)">Use default</UiButton>
          </div>
          <p v-if="readOnly && assignment?.snapshots" class="schedule">{{ assignment.snapshots }}</p>
        </li>
      </ul>
    </section>
  </aside>
</template>

<style scoped>
.placement { display: grid; align-content: start; gap: 8px; min-width: 0; }
h3, h4, p, ul { margin: 0; }
section { padding: 8px; border: 1px solid var(--line); border-radius: var(--radius); }
h4, .empty, .schedule { font-size: var(--text-meta); }
ul { padding: 0; list-style: none; }
li { padding: 6px 0; }
li[draggable='true'] { cursor: grab; }
li + li { border-top: 1px solid var(--line); }
.node-line, .node-line label, .schedule { display: flex; align-items: center; gap: 6px; }
.node-line { flex-wrap: wrap; }
.node-line label, .schedule input { min-width: 0; flex: 1; overflow-wrap: anywhere; }
.schedule { margin-top: 4px; }
</style>
