import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ApiForm from './ApiForm.vue'
import { coreForms } from '../forms'
import type { FormSchema } from '../forms/schema'

describe('API form', () => {
  it('uses contract fields, required flags, options and defaults', async () => {
    const wrapper = mount(ApiForm, { props: { schema: coreForms.NodeCreate, modelValue: { name: 'node-01', hostname: 'node-01.local', zfs_pool: 'floatlab' } } })
    expect(wrapper.findAll('input[required]')).toHaveLength(3)
    expect(wrapper.get('select').element.value).toBe('secondary')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')![0]![0]).toMatchObject({ name: 'node-01', role: 'secondary' })
    await wrapper.get('input').setValue('renamed')
    expect(wrapper.emitted('update:modelValue')![0]![0]).toMatchObject({ name: 'renamed' })
  })
  it('adds, edits and removes individual host addresses', async () => {
    const wrapper = mount(ApiForm, { props: { schema: coreForms.NodeUpdate } })
    await wrapper.get('fieldset button').trigger('click')
    await wrapper.get('fieldset select').setValue('WAN-6')
    await wrapper.get('[aria-label="IPv6 address 1"]').setValue('2001:db8::2/64')
    await wrapper.get('[aria-label="Interface 1"]').setValue('eth1')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')![0]).toEqual([{ addresses: [{ type: 'WAN-6', address: '2001:db8::2/64', interface: 'eth1' }] }])
    await wrapper.get('[aria-label="Remove address 1"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')![1]).toEqual([{ addresses: [] }])
  })
  it('rejects duplicate annotation names and sends a dictionary after correction', async () => {
    const wrapper = mount(ApiForm, { props: { schema: coreForms.AlertRuleCreate } })
    for (const n of [1, 2]) {
      await wrapper.findAll('button').find(b => b.text() === 'Add annotation')!.trigger('click')
      await wrapper.get(`[aria-label="Name ${n}"]`).setValue('summary')
      await wrapper.get(`[aria-label="Value ${n}"]`).setValue('offline')
    }
    await wrapper.get('form').trigger('submit')
    expect(wrapper.get('[role="alert"]').text()).toContain('unique')
    expect(wrapper.emitted('submit')).toBeUndefined()
    await wrapper.get('[aria-label="Remove annotation 2"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')![0]![0]).toMatchObject({ annotations: { summary: 'offline' } })
  })
  it('emits enum, boolean and multiline edits without leaking extra keys', async () => {
    const schema: FormSchema = { name: 'Controls', fields: [{ key: 'on', label: 'On', type: 'boolean' }, { key: 'mode', label: 'Mode', type: 'enum', options: [{ value: 'manual', label: 'Manual' }] }, { key: 'compose_file', label: 'Compose', type: 'multiline' }] }
    const wrapper = mount(ApiForm, { props: { schema, modelValue: { on: false, compose_file: 'services:\n  db: {}', extra: 'ignored' } } })
    await wrapper.get('[role="switch"]').trigger('click')
    await wrapper.get('select').setValue('manual')
    await wrapper.get('textarea').setValue('services: {}')
    expect(wrapper.emitted('update:modelValue')).toHaveLength(3)
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([[{ on: true, mode: 'manual', compose_file: 'services: {}' }]])
  })
  it('keeps deprecated fields out of new app creation', () => {
    expect(coreForms.StackCreate.fields.map(field => field.key)).toEqual(['name', 'compose_file', 'deployment'])
    expect(coreForms.StackCreate.fields.find(field => field.key === 'deployment')).toMatchObject({ type: 'boolean', required: false })
    expect(coreForms.AlertRuleCreate.fields.find(field => field.key === 'enabled')?.default).toBe(true)
  })
})
