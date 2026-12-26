import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, type Component } from 'vue'
import BaseDialog from '../BaseDialog.vue'
import HelpTooltip from '../HelpTooltip.vue'
import ProxySelector from '../ProxySelector.vue'
import Select from '../Select.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/admin', () => ({ adminAPI: { proxies: {} } }))

enableAutoUnmount(afterEach)
afterEach(() => { document.body.innerHTML = '' })

async function pressEscape() {
  document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
  await flushPromises()
}

const options = [{ value: 1, label: 'First' }, { value: 2, label: 'Second' }]
const proxies = [{ id: 1, name: 'Relay', host: 'proxy.example.test', port: 8080, protocol: 'http' }]

describe('Escape in a dialog', () => {
  it.each<[string, Component, Record<string, unknown>, string]>([
    ['list', Select, { modelValue: 1, options, searchable: false }, '.select-dropdown-portal'],
    ['list with search', Select, { modelValue: 1, options, searchable: true }, '.select-dropdown-portal'],
    ['list of proxies', ProxySelector, { modelValue: null, proxies }, '.select-dropdown'],
  ])('closes an open %s first and the dialog only after that', async (_name, field, props, listSelector) => {
    const close = vi.fn()
    mount(defineComponent({
      render: () => h(BaseDialog, { show: true, title: 'Create account', onClose: close }, () => h(field, props)),
    }), { attachTo: document.body })
    await flushPromises()
    const trigger = document.querySelector<HTMLButtonElement>('.select-trigger')!
    trigger.focus()
    trigger.click()
    await flushPromises()
    expect(document.querySelector(listSelector)).not.toBeNull()

    await pressEscape()
    expect(trigger.classList).not.toContain('select-trigger-open')
    expect(close).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(trigger)

    await pressEscape()
    expect(close).toHaveBeenCalledOnce()
  })

  it.each([
    ['clicked', { interactive: true }],
    ['of an icon that opens on click', { trigger: 'click' }],
  ] as const)('closes the help text (%s) and keeps what was typed', async (_name, props) => {
    const close = vi.fn()
    mount(defineComponent({
      render: () => h(BaseDialog, { show: true, title: 'Settings', onClose: close }, () => [
        h('input', { class: 'field' }),
        h(HelpTooltip, { ...props, ariaLabel: 'About', content: 'Help' }),
      ]),
    }), { attachTo: document.body })
    await flushPromises()
    document.querySelector<HTMLElement>('.modal-body .group')!.click()
    await flushPromises()
    const help = [...document.querySelectorAll<HTMLElement>('.fixed')].find((element) => element.textContent?.includes('Help'))!
    expect(help.style.display).not.toBe('none')
    const field = document.querySelector<HTMLInputElement>('.field')!
    field.focus()

    await pressEscape()
    expect(help.style.display).toBe('none')
    expect(close).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(field)

    await pressEscape()
    expect(close).toHaveBeenCalledOnce()
  })
})

describe('Escape on a page with help icons', () => {
  it('leaves the focus where it is when no help text is open', async () => {
    mount(defineComponent({
      render: () => [h('input', { class: 'search' }), h(HelpTooltip, { interactive: true, ariaLabel: 'About', content: 'Help' })],
    }), { attachTo: document.body })
    const search = document.querySelector<HTMLInputElement>('.search')!
    search.focus()

    await pressEscape()

    expect(document.activeElement).toBe(search)
  })
})
