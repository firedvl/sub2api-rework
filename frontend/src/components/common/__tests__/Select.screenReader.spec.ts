import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import Select from '../Select.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)

const mountSelect = (props: Record<string, unknown> = {}) => mount(Select, {
  attachTo: document.body,
  props: { modelValue: 1, options: [{ value: 1, label: 'First' }, { value: 2, label: 'Second' }], ...props },
})

const textOf = (ids: string | undefined) => (ids ?? '').split(' ').map((id) => document.getElementById(id)?.textContent?.trim())

describe('what a screen reader says about a Select', () => {
  it('is the chosen value when the field has no name of its own', () => {
    const trigger = mountSelect().get('button')

    expect(trigger.attributes('aria-label')).toBeUndefined()
    expect(trigger.text()).toBe('First')
  })

  it('is the name and the chosen value', async () => {
    const hint = document.createElement('p')
    hint.id = 'hint'
    hint.textContent = 'Applies to new keys'
    document.body.append(hint)
    const wrapper = mountSelect({ ariaLabel: 'Status', ariaDescribedby: 'hint' })
    const trigger = wrapper.get('button')

    expect(trigger.attributes('aria-label')).toBe('Status')
    expect(textOf(trigger.attributes('aria-describedby'))).toEqual(['First', 'Applies to new keys'])

    await wrapper.setProps({ modelValue: 2 })
    expect(textOf(trigger.attributes('aria-describedby'))[0]).toBe('Second')
    hint.remove()
  })

  it.each([false, true])('is the option that the arrow keys reached (search: %s)', async (searchable) => {
    const trigger = mountSelect({ searchable, ariaLabel: 'Account' }).get('button')
    await trigger.trigger('click')
    await nextTick()
    await nextTick()
    const focused = document.activeElement!
    const list = document.getElementById(trigger.attributes('aria-controls')!)
    expect(list?.getAttribute('role')).toBe('listbox')
    expect(list?.getAttribute('aria-label')).toBe('Account')
    if (searchable) {
      expect(focused.getAttribute('aria-controls')).toBe(list?.id)
      expect(list?.contains(focused)).toBe(false)
    } else {
      expect(focused).toBe(list)
    }
    expect(textOf(focused.getAttribute('aria-activedescendant')!)).toEqual(['First'])

    focused.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
    await nextTick()

    expect(textOf(focused.getAttribute('aria-activedescendant')!)).toEqual(['Second'])
    expect(list?.contains(document.getElementById(focused.getAttribute('aria-activedescendant')!))).toBe(true)
    focused.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(trigger.attributes('aria-controls')).toBeUndefined()
    expect(document.activeElement).toBe(trigger.element)
  })

  it('is in the language of the console for the clear button', () => {
    const wrapper = mountSelect({ clearable: true })

    expect(wrapper.get('.select-clear').attributes('aria-label')).toBe('common.clear')
  })
})
