import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import ProxySelector from '../ProxySelector.vue'
import type { Proxy } from '@/types'

const testProxy = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { proxies: { testProxy } } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
beforeEach(() => { vi.clearAllMocks() })

async function openSelector() {
  const wrapper = mount(ProxySelector, {
    attachTo: document.body,
    props: { modelValue: null, proxies: [1, 2].map(id => ({
      id, name: `Proxy ${id}`, host: 'localhost', port: 8080, protocol: 'http'
    } as Proxy)) },
    global: { stubs: { Icon: true } }
  })
  await wrapper.get('.select-trigger').trigger('click')
  return wrapper
}

describe('proxy keyboard selection', () => {
  it('offers separate native buttons for choosing a proxy and testing it', async () => {
    const wrapper = await openSelector()
    const trigger = wrapper.get('.select-trigger')
    expect(trigger.attributes('aria-expanded')).toBe('true')
    const choices = wrapper.findAll<HTMLButtonElement>('.select-options button[aria-pressed]')
    expect(choices.map(choice => choice.attributes('aria-pressed'))).toEqual(['true', 'false', 'false'])
    expect(choices.every(choice => choice.attributes('type') === 'button')).toBe(true)
    expect(wrapper.find('button button').exists()).toBe(false)
    expect(choices[2].text()).toContain('Proxy 2')
    choices[2].element.focus()
    expect(document.activeElement).toBe(choices[2].element)
    await choices[2].trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[2]])
    expect(testProxy).not.toHaveBeenCalled()
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(trigger.element)

    await wrapper.setProps({ modelValue: 2 })
    await trigger.trigger('click')
    expect(wrapper.get('button[aria-pressed="true"]').text()).toContain('Proxy 2')
    await wrapper.get('button[aria-pressed="false"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[2], [null]])
  })

  it('keeps Enter in the search field from submitting the surrounding form', async () => {
    const wrapper = await openSelector()
    const search = wrapper.get('input')
    await search.setValue('Proxy 2')
    const enter = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
    search.element.dispatchEvent(enter)
    expect(enter.defaultPrevented).toBe(true)
    expect(wrapper.text()).not.toContain('Proxy 1')
    expect(wrapper.text()).toContain('Proxy 2')
    expect(testProxy).not.toHaveBeenCalled()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(document.activeElement).toBe(search.element)
  })
})

describe('proxy connection tests', () => {
  it('does not restart an individual test when a batch is started', async () => {
    let finish!: (result: object) => void
    testProxy.mockImplementation((id: number) => id === 1
      ? new Promise(resolve => { finish = resolve })
      : Promise.resolve({ success: true, country: 'GB' }))
    const wrapper = await openSelector()
    await wrapper.findAll('.test-btn')[0].trigger('click')
    await wrapper.get('.batch-test-btn').trigger('click')
    await flushPromises()
    expect(testProxy.mock.calls.map(([id]) => id)).toEqual([1, 2])
    expect(wrapper.findAll('.test-btn')[0].attributes('disabled')).toBeDefined()
    finish({ success: true, country: 'US' })
    await flushPromises()
    expect(wrapper.text()).toContain('US')
    expect(wrapper.findAll('.test-btn')[0].attributes('disabled')).toBeUndefined()
  })

  it('shows per-proxy outcomes and allows another batch after a failure', async () => {
    testProxy.mockImplementation((id: number) => id === 1
      ? Promise.reject(new Error('offline'))
      : Promise.resolve({ success: true, country: 'GB' }))
    const wrapper = await openSelector()
    await wrapper.get('.batch-test-btn').trigger('click')
    await flushPromises()
    expect(testProxy).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('admin.proxies.testFailed')
    expect(wrapper.text()).toContain('GB')
    expect(wrapper.get('.batch-test-btn').attributes('disabled')).toBeUndefined()
    await wrapper.get('.batch-test-btn').trigger('click')
    await flushPromises()
    expect(testProxy).toHaveBeenCalledTimes(4)
  })
})
