import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useAnnouncementStore } from '@/stores/announcements'
import App from '../App.vue'

const mocks = vi.hoisted(() => ({
  fetchSubscriptions: vi.fn().mockResolvedValue(undefined), startPolling: vi.fn(), clear: vi.fn(),
  fetchSettings: vi.fn().mockResolvedValue(null),
  list: vi.fn().mockResolvedValue([]),
}))
const routes = new Set<() => void>()
function afterNavigation() {
  routes.forEach(fetch => fetch())
}
vi.mock('@/api', () => ({ announcementsAPI: { list: mocks.list } }))
const app = reactive({
  publicSettingsLoaded: false, cachedPublicSettings: { subscription_enabled: false },
  siteName: 'Gateway', siteLogo: '', fetchPublicSettings: mocks.fetchSettings,
})
const auth = reactive({ isAuthenticated: true, isAdmin: false })
vi.mock('@/stores', () => ({
  useAppStore: () => app, useAuthStore: () => auth,
  useSubscriptionStore: () => ({ fetchActiveSubscriptions: mocks.fetchSubscriptions, startPolling: mocks.startPolling, clear: mocks.clear }),
  useAnnouncementStore: () => useAnnouncementStore(),
  useAdminComplianceStore: () => ({ reset: vi.fn(), requireAcknowledgement: vi.fn() }),
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('vue-router', () => ({
  RouterView: { template: '<div />' },
  useRouter: () => ({
    afterEach(fetch: () => void) {
      routes.add(fetch)
      return () => routes.delete(fetch)
    },
    replace: vi.fn(),
  }),
  useRoute: () => ({ path: '/dashboard', meta: {} }),
}))
vi.mock('@/router/title', () => ({ resolveRouteDocumentTitle: () => 'Gateway' }))
vi.mock('@/api/setup', () => ({ getSetupStatus: async () => ({ needs_setup: false }) }))
vi.mock('@/utils/branding', () => ({ updateFavicon: vi.fn() }))
vi.mock('@/components/common/Toast.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/NavigationProgress.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/AnnouncementPopup.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/admin/AdminComplianceDialog.vue', () => ({ default: { template: '<div />' } }))

enableAutoUnmount(afterEach)
beforeEach(() => {
  setActivePinia(createPinia())
  auth.isAuthenticated = false
  app.publicSettingsLoaded = false
})
afterEach(() => {
  routes.clear()
  vi.useRealTimers()
  vi.clearAllMocks()
})

describe('announcement login fallback', () => {
  beforeEach(() => { vi.useFakeTimers() })

  it('reuses the navigation fetch until the 20-minute throttle expires', async () => {
    mount(App)
    auth.isAuthenticated = true
    await nextTick()
    afterNavigation()
    await vi.advanceTimersByTimeAsync(3000)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(20 * 60_000 - 3000)
    afterNavigation()
    expect(mocks.list).toHaveBeenCalledTimes(2)
  })

  it('retries after a failed navigation request', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    mocks.list.mockRejectedValueOnce(new Error('offline'))
    mount(App)
    auth.isAuthenticated = true
    await nextTick()
    afterNavigation()
    await vi.advanceTimersByTimeAsync(3000)
    error.mockRestore()
    expect(mocks.list).toHaveBeenCalledTimes(2)
  })

  it('cancels pending fetches on logout and unmount', async () => {
    const wrapper = mount(App)
    auth.isAuthenticated = true
    await nextTick()
    auth.isAuthenticated = false
    await vi.advanceTimersByTimeAsync(3000)
    expect(mocks.list).not.toHaveBeenCalled()
    auth.isAuthenticated = true
    await nextTick()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(3000)
    afterNavigation()
    expect(mocks.list).not.toHaveBeenCalled()
  })

  it('resets the throttle across same-tick logout and login without navigation', async () => {
    auth.isAuthenticated = true
    mount(App)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    auth.isAuthenticated = false
    auth.isAuthenticated = true
    await vi.advanceTimersByTimeAsync(2999)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(mocks.list).toHaveBeenCalledTimes(2)
  })
})

describe('subscription sync follows loaded settings', () => {
  it('waits for settings, starts on enable, stops on disable and restarts after login', async () => {
    app.publicSettingsLoaded = false
    app.cachedPublicSettings.subscription_enabled = false
    auth.isAuthenticated = true
    const wrapper = mount(App)
    await flushPromises()
    expect(mocks.fetchSubscriptions).not.toHaveBeenCalled()
    expect(mocks.startPolling).not.toHaveBeenCalled()
    app.publicSettingsLoaded = true
    await flushPromises()
    expect(mocks.fetchSubscriptions).not.toHaveBeenCalled()
    app.cachedPublicSettings.subscription_enabled = true
    await flushPromises()
    expect(mocks.fetchSubscriptions).toHaveBeenCalledTimes(1)
    expect(mocks.startPolling).toHaveBeenCalledTimes(1)
    app.cachedPublicSettings.subscription_enabled = false
    await flushPromises()
    expect(mocks.clear).toHaveBeenCalledTimes(1)
    auth.isAuthenticated = false
    await flushPromises()
    app.cachedPublicSettings.subscription_enabled = true
    await flushPromises()
    expect(mocks.fetchSubscriptions).toHaveBeenCalledTimes(1)
    auth.isAuthenticated = true
    await flushPromises()
    expect(mocks.fetchSubscriptions).toHaveBeenCalledTimes(2)
    expect(mocks.startPolling).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })
})
