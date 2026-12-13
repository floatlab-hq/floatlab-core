import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import LoginForm from './LoginForm.vue'
describe('Login form', () => {
  it('emits credentials and clears the password', async () => {
    const wrapper = mount(LoginForm)
    await wrapper.get('#username').setValue('admin')
    await wrapper.get('#password').setValue('secret')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([[{ username: 'admin', password: 'secret' }]])
    expect((wrapper.get('#password').element as HTMLInputElement).value).toBe('')
  })
  it('validates six digits, preserves leading zeroes and clears the authenticator code', async () => {
    const wrapper = mount(LoginForm)
    const code = wrapper.get<HTMLInputElement>('#code')
    await code.setValue('12345')
    expect(code.element.validity.patternMismatch).toBe(true)
    await code.setValue('012345')
    expect(code.element.checkValidity()).toBe(true)
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([[{ username: '', password: '', totp_code: '012345' }]])
    expect(code.element.value).toBe('')
  })
  it('clears the code when switching methods and sends only the single-use recovery code', async () => {
    const wrapper = mount(LoginForm)
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('[type=checkbox]').setValue(true)
    const code = wrapper.get<HTMLInputElement>('#code')
    expect(code.element.value).toBe('')
    expect(code.element.validity.valueMissing).toBe(true)
    await code.setValue('saved-code')
    expect(code.element.checkValidity()).toBe(true)
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([[{ username: '', password: '', recovery_code: 'saved-code' }]])
    expect(code.element.value).toBe('')
  })
  it('disables controls while signing in and displays server errors', () => {
    const wrapper = mount(LoginForm, { props: { busy: true, error: 'Invalid credentials' } })
    expect(wrapper.get('button').attributes('disabled')).toBeDefined()
    expect(wrapper.findAll('input').every(input => input.element.disabled)).toBe(true)
    expect(wrapper.get('[role="alert"]').text()).toBe('Invalid credentials')
  })
})
