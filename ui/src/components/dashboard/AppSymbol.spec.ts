import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import AppSymbol from './AppSymbol.vue'

it('uses local artwork, matching symbols and initials for custom stacks', async () => {
  const view = mount(AppSymbol, { props: { name: 'Immich (cached)' } })
  expect(view.attributes('aria-hidden')).toBe('true')
  expect(view.get('.asset-icon').attributes('style')).toContain('imgSelfhStImmichMonochrome.svg')
  await view.setProps({ name: 'home-assistant' })
  expect(view.find('svg').exists()).toBe(true)
  await view.setProps({ name: 'internal' })
  expect(view.text()).toBe('IN')
  await view.setProps({ logo: '/logo.svg' })
  expect(view.get('.asset-icon').attributes('style')).toContain('/logo.svg')
})
