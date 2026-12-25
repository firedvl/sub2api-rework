import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SetupWizardView from '../SetupWizardView.vue'

const api = vi.hoisted(() => ({ testDatabase: vi.fn(), testRedis: vi.fn(), install: vi.fn() }))

vi.mock('@/api/setup', () => api)
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

const currentStep = (wrapper: VueWrapper) => wrapper.get('[aria-current="step"]').text()

async function submit(wrapper: VueWrapper) {
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

async function submitAdmin(wrapper: VueWrapper) {
  await wrapper.get('#setup-admin-email').setValue('owner@example.com')
  await wrapper.get('#setup-admin-password').setValue('synthetic-password')
  await wrapper.get('#setup-admin-confirm').setValue('synthetic-password')
  await submit(wrapper)
}

describe('SetupWizardView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.testDatabase.mockResolvedValue(undefined)
    api.testRedis.mockResolvedValue(undefined)
    api.install.mockResolvedValue({ message: 'ok', restart: true })
  })

  it('tests the database with the values on screen before it moves on', async () => {
    const wrapper = mount(SetupWizardView, { attachTo: document.body })
    api.testDatabase.mockRejectedValueOnce({ response: { data: { message: 'Connection failed: refused' } } })
    await wrapper.get('#setup-db-host').setValue('db.internal')

    await submit(wrapper)
    expect(api.testDatabase).toHaveBeenLastCalledWith(expect.objectContaining({ host: 'db.internal', port: 5432 }))
    expect(currentStep(wrapper)).toContain('setup.steps.database')
    expect(wrapper.get('[role="alert"]').text()).toBe('Connection failed: refused')

    await submit(wrapper)
    expect(currentStep(wrapper)).toContain('setup.steps.redis')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(document.activeElement?.textContent).toContain('setup.redis.title')
    wrapper.unmount()
  })

  it('offers the Redis TLS switch only with the Redis settings', async () => {
    const wrapper = mount(SetupWizardView)
    expect(wrapper.find('[role="switch"]').exists()).toBe(false)

    await submit(wrapper)
    expect(wrapper.findAll('[role="switch"]')).toHaveLength(1)
  })

  it('links every label to a control', async () => {
    const wrapper = mount(SetupWizardView)
    const expectLinkedLabels = () => {
      const labels = wrapper.findAll('label')
      expect(labels.length).toBeGreaterThan(0)
      for (const label of labels) expect(wrapper.find(`#${label.attributes('for')}`).exists()).toBe(true)
    }
    expectLinkedLabels()
    await submit(wrapper)
    expectLinkedLabels()
    await submit(wrapper)
    expectLinkedLabels()
    await submitAdmin(wrapper)
    expectLinkedLabels()
  })

  it('keeps the admin step open until the passwords match', async () => {
    const wrapper = mount(SetupWizardView)
    await submit(wrapper)
    await submit(wrapper)
    await wrapper.get('#setup-admin-email').setValue('owner@example.com')
    await wrapper.get('#setup-admin-password').setValue('synthetic-password')
    await wrapper.get('#setup-admin-confirm').setValue('something else')

    await submit(wrapper)
    expect(currentStep(wrapper)).toContain('setup.steps.admin')
    expect(wrapper.text()).toContain('setup.admin.passwordMismatch')
  })

  it('sends the time zone and leaves the listen address to the server', async () => {
    const wrapper = mount(SetupWizardView)
    await submit(wrapper)
    await submit(wrapper)
    await submitAdmin(wrapper)
    await submit(wrapper)

    expect(api.install).toHaveBeenCalledOnce()
    const request = api.install.mock.calls[0][0]
    expect(request.timezone).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone)
    expect(request.admin.email).toBe('owner@example.com')
    expect(request).not.toHaveProperty('server')
  })
})
