import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import BulkEditAccountModal from '../BulkEditAccountModal.vue'
import CreateAccountModal from '../CreateAccountModal.vue'
import EditAccountModal from '../EditAccountModal.vue'

vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn(), showInfo: vi.fn() }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isSimpleMode: false }) }))
vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: { getById: vi.fn().mockResolvedValue({}), list: vi.fn().mockResolvedValue({ items: [], total: 0 }) },
    settings: {
      getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false, providers: [] }),
      getSettings: vi.fn().mockResolvedValue({}),
    },
    tlsFingerprintProfiles: { list: vi.fn().mockResolvedValue([]) },
  },
}))
vi.mock('@/api/admin/accounts', () => ({ getAntigravityDefaultModelMapping: vi.fn().mockResolvedValue({}) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key }),
}))

enableAutoUnmount(afterEach)

const stubs = {
  BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
  ...Object.fromEntries(['ConfirmDialog', 'GroupSelector', 'HeaderOverrideEditor', 'ModelWhitelistSelector', 'OAuthAuthorizationFlow',
    'PlatformIcon', 'ProxyAdBanner', 'ProxySelector', 'Select'].map((name) => [name, true])),
}

/** Buttons that a screen reader announces only as "button". */
const nameless = (wrapper: VueWrapper) => wrapper.findAll('button')
  .filter((button) => !button.text() && !button.attributes('aria-label') && !button.attributes('title'))
  .map((button) => button.html().slice(0, 160))

describe('switches in the account forms', () => {
  it.each(['Anthropic', 'OpenAI', 'Gemini', 'Antigravity', 'Grok', 'Kimi', 'Zhipu GLM', 'DeepSeek', 'MiniMax', 'OpenCode', 'TypeSafe / Jev'])(
    'have a name when an account of %s is created', async (platform) => {
      const wrapper = mount(CreateAccountModal, { props: { show: true, proxies: [], groups: [] }, global: { stubs } })
      await wrapper.findAll('button').find((button) => button.text() === platform)!.trigger('click')
      await flushPromises()
      expect(nameless(wrapper)).toEqual([])

      for (const type of ['admin.accounts.types.responsesApi', 'admin.accounts.claudeConsole']) {
        const card = wrapper.findAll('button').find((button) => button.text().includes(type))
        if (!card) continue
        await card.trigger('click')
        await flushPromises()
        expect(nameless(wrapper)).toEqual([])
      }
    },
  )

  it.each([['anthropic', 'oauth'], ['anthropic', 'apikey'], ['anthropic', 'bedrock'], ['openai', 'oauth'], ['openai', 'apikey'], ['gemini', 'apikey'], ['grok', 'oauth']])(
    'have a name when an account of %s (%s) is changed', async (platform, type) => {
      const wrapper = mount(EditAccountModal, {
        props: {
          show: true, proxies: [], groups: [],
          account: { id: 1, name: 'Main', platform, type, credentials: {}, extra: {}, status: 'active', group_ids: [], concurrency: 1, priority: 1 },
        } as never,
        global: { stubs },
      })
      await flushPromises()

      expect(nameless(wrapper)).toEqual([])
    },
  )

  it.each([['openai', 'oauth'], ['openai', 'apikey'], ['anthropic', 'oauth'], ['anthropic', 'apikey']])(
    'have a name when several accounts of %s (%s) are changed', async (platform, type) => {
      const wrapper = mount(BulkEditAccountModal, {
        props: { show: true, accountIds: [1, 2], selectedPlatforms: [platform], selectedTypes: [type], proxies: [], groups: [] } as never,
        global: { stubs },
      })
      await wrapper.get('#bulk-edit-intercept-warmup-enabled').setValue(true).catch(() => undefined)
      await flushPromises()

      expect(nameless(wrapper)).toEqual([])
    },
  )

  it('say whether they are on', async () => {
    const wrapper = mount(CreateAccountModal, { props: { show: true, proxies: [], groups: [] }, global: { stubs } })
    const limit = () => wrapper.get('[role="switch"][aria-label="admin.accounts.quotaControl.windowCost.label"]')
    expect(limit().attributes('aria-checked')).toBe('false')

    await limit().trigger('click')

    expect(limit().attributes('aria-checked')).toBe('true')
  })
})
