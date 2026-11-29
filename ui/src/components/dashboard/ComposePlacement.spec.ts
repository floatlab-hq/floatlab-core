import { mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { readPlacement } from '../../compose/placement'
import ComposePlacement from './ComposePlacement.vue'

function view(initial = 'services: {}\n', readOnly = false) {
  const draft = ref(initial)
  const nodes = [{ name: 'alpha' }, { name: 'beta' }, { name: 'gamma' }]
  const wrapper = mount(defineComponent({
    components: { ComposePlacement },
    setup: () => ({ draft, nodes, readOnly }),
    template: '<ComposePlacement v-model="draft" :nodes="nodes" :read-only="readOnly" />',
  }))
  return { wrapper, assignments: () => readPlacement(draft.value) }
}

describe('Compose placement sidebar', () => {
  it('assigns defaults, preserves explicit schedules and reorders groups through keyboard controls', async () => {
    const { wrapper, assignments } = view()
    await wrapper.findAll('input[type="checkbox"]')[0]!.setValue(true)
    await wrapper.findAll('input[type="checkbox"]')[1]!.setValue(true)
    await wrapper.findAll('input[type="checkbox"]')[2]!.setValue(true)
    expect(assignments()?.map(node => [node.name, node.role, node.snapshots])).toEqual([['alpha', 'primary', undefined], ['beta', 'backup', 'h/24 d/60'], ['gamma', 'backup', 'h/24 d/60']])
    await wrapper.get('[aria-label="Move gamma earlier"]').trigger('click')
    expect(assignments()?.map(node => [node.name, node.priority])).toEqual([['alpha', undefined], ['gamma', 1], ['beta', 2]])
    await wrapper.get('[aria-label="Role for gamma"]').setValue('secondary')
    expect(assignments()?.find(node => node.name === 'gamma')?.snapshots).toBe('h/24')
    await wrapper.get('[aria-label="Snapshot schedule for gamma"]').setValue('d/7')
    await wrapper.get('[aria-label="Role for gamma"]').setValue('primary')
    expect(assignments()?.map(node => [node.name, node.role, node.snapshots])).toEqual([['gamma', 'primary', 'd/7'], ['alpha', 'secondary', 'h/24'], ['beta', 'backup', 'h/24 d/60']])
    await wrapper.get('[aria-label="Role for gamma"]').setValue('backup')
    await wrapper.findAll('button').find(button => button.text() === 'Use default')!.trigger('click')
    expect(assignments()?.find(node => node.name === 'gamma')?.snapshots).toBe('h/24 d/60')
    await wrapper.get('[aria-label="Secondary"] input[type="checkbox"]').setValue(false)
    expect(assignments()?.map(node => node.name)).toEqual(['beta', 'gamma'])
    wrapper.unmount()
  })

  it('promotes a node by drag and swaps its old role while preserving pasted schedules', async () => {
    const { wrapper, assignments } = view('x-fl-stack:\n  nodes:\n    alpha: {type: primary}\n    beta: {type: backup, snapshots: h/24 d/60}\n')
    await wrapper.get('[aria-label="Backup"] li').trigger('dragstart', { dataTransfer: { setData: vi.fn() } })
    await wrapper.get('[aria-label="Primary"] li').trigger('drop')
    expect(assignments()?.map(node => [node.name, node.role, node.snapshots])).toEqual([['beta', 'primary', 'h/24 d/60'], ['alpha', 'backup', 'h/24 d/60']])
    wrapper.unmount()
  })

  it('shows saved placement without controls and disables mutation for invalid YAML', () => {
    const saved = view('x-fl-stack: {nodes: {alpha: {type: primary}, beta: {type: secondary, snapshots: h/24}}}', true)
    expect(saved.wrapper.text()).toContain('h/24')
    expect(saved.wrapper.find('input').exists()).toBe(false)
    const invalid = view('x-fl-stack: [')
    expect(invalid.wrapper.text()).toContain('Fix the YAML')
    expect(invalid.wrapper.get('input').attributes('disabled')).toBeDefined()
    saved.wrapper.unmount()
    invalid.wrapper.unmount()
  })

  it('shows assigned nodes while keeping shared placement anchors editable only in YAML', () => {
    const { wrapper } = view('x-fl-stack: {nodes: {alpha: &rule {type: primary}, beta: {type: secondary}}}\nx-rule: *rule\n')
    expect(wrapper.get('[aria-label="Primary"]').text()).toContain('alpha')
    expect(wrapper.get('[aria-label="Secondary"]').text()).toContain('beta')
    expect(wrapper.get('[aria-label="Primary"] input[type="checkbox"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('Edit shared placement anchors in the YAML.')
    wrapper.unmount()
  })
})
