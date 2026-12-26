import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick, onBeforeUnmount, onUnmounted } from 'vue'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { useAuthStore } from '@/stores/auth'
import App from '../App.vue'

const mocks = vi.hoisted(() => ({
  replace: vi.fn(),
  poll: vi.fn(),
  fetchAnnouncements: vi.fn(),
  clear: vi.fn(),
  logout: vi.fn(),
  pageUnmounted: vi.fn(),
}))
const route = { path: '/dashboard', fullPath: '/dashboard?tab=usage', meta: { requiresAuth: true, requiresAdmin: false } }
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ replace: mocks.replace, afterEach: () => () => {} }),
  RouterView: {
    setup() {
      const poll = window.setInterval(mocks.poll, 1000)
      const resume = () => {
        if (document.visibilityState === 'visible') mocks.poll()
      }
      document.addEventListener('visibilitychange', resume)
      onUnmounted(mocks.pageUnmounted)
      onBeforeUnmount(() => {
        window.clearInterval(poll)
        document.removeEventListener('visibilitychange', resume)
      })
    },
    template: '<div data-page />',
  },
}))
vi.mock('@/api', () => ({
  authAPI: { getCurrentUser: async () => ({ data: { id: 1, role: 'user' } }), logout: mocks.logout },
}))
vi.mock('@/stores', () => ({
  useAuthStore: () => useAuthStore(),
  useAppStore: () => ({ fetchPublicSettings: async () => null, publicSettingsLoaded: false }),
  useSubscriptionStore: () => ({ clear: mocks.clear }),
  useAnnouncementStore: () => ({ reset: vi.fn(), fetchAnnouncements: mocks.fetchAnnouncements }),
  useAdminComplianceStore: () => ({ reset: vi.fn(), fetchStatus: async () => undefined }),
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))
vi.mock('@/router/title', () => ({ resolveRouteDocumentTitle: () => 'Gateway' }))
vi.mock('@/api/setup', () => ({ getSetupStatus: async () => ({ needs_setup: false }) }))
vi.mock('@/utils/featureFlags', () => ({ FeatureFlags: {}, isFeatureFlagEnabled: () => false }))
vi.mock('@/components/common/Toast.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/NavigationProgress.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/AnnouncementPopup.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/admin/AdminComplianceDialog.vue', () => ({ default: { template: '<div />' } }))

enableAutoUnmount(afterEach)
const token = (sid: string, suffix = 'a') => `a.${btoa(JSON.stringify({ sid }))}.${suffix}`
function storeToken(next: string) {
  localStorage.setItem('auth_token', next)
  window.dispatchEvent(new StorageEvent('storage', { key: 'auth_token', newValue: next }))
}

beforeEach(async () => {
  setActivePinia(createPinia())
  vi.useFakeTimers()
  route.meta.requiresAuth = true
  route.meta.requiresAdmin = false
  await useAuthStore().setToken(token('first'))
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.clearAllMocks()
  vi.useRealTimers()
  localStorage.clear()
})

describe('session loss', () => {
  it('unmounts an admin page before redirecting a demoted user and keeps the session', async () => {
    route.meta.requiresAdmin = true
    const auth = useAuthStore()
    auth.user!.role = 'admin'
    const wrapper = mount(App)
    await vi.advanceTimersByTimeAsync(1000)
    expect(mocks.poll).toHaveBeenCalledOnce()
    await auth.refreshUser()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(mocks.poll).toHaveBeenCalledOnce()
    expect(wrapper.find('[data-page]').exists()).toBe(false)
    expect(mocks.replace).toHaveBeenCalledWith('/dashboard')
    expect(mocks.pageUnmounted.mock.invocationCallOrder[0]).toBeLessThan(mocks.replace.mock.invocationCallOrder[0])
    expect(auth.isAdmin).toBe(false)
    expect(auth.isAuthenticated).toBe(true)
    expect(localStorage.getItem('auth_token')).toBe(token('first'))
    expect(mocks.logout).not.toHaveBeenCalled()
    expect(mocks.clear).not.toHaveBeenCalled()
  })

  it('redirects a direct admin link if access changed before mounting', async () => {
    route.meta.requiresAdmin = true
    const wrapper = mount(App)
    await nextTick()
    expect(wrapper.find('[data-page]').exists()).toBe(false)
    expect(mocks.replace).toHaveBeenCalledWith('/dashboard')
  })

  it('keeps an ordinary signed-in page on role loss', async () => {
    const auth = useAuthStore()
    auth.user!.role = 'admin'
    const wrapper = mount(App)
    await auth.refreshUser()
    await nextTick()
    expect(wrapper.find('[data-page]').exists()).toBe(true)
    expect(mocks.replace).not.toHaveBeenCalled()
  })

  it('takes a signed-out administrator to login with the original destination', async () => {
    route.meta.requiresAdmin = true
    const auth = useAuthStore()
    auth.user!.role = 'admin'
    mount(App)
    await auth.logout()
    await nextTick()
    expect(mocks.replace).toHaveBeenCalledOnce()
    expect(mocks.replace).toHaveBeenCalledWith({ path: '/login', query: { redirect: route.fullPath } })
  })

  it.each(['storage', 'visible', 'focus', 'clear', 'store'])('stops page work on %s', async trigger => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    const wrapper = mount(App)
    await vi.advanceTimersByTimeAsync(1000)
    expect(mocks.poll).toHaveBeenCalledOnce()
    mocks.fetchAnnouncements.mockClear()
    localStorage.setItem('auth_token', token('second'))
    localStorage.setItem('auth_user', '{"id":2}')
    if (trigger === 'storage') storeToken(token('second'))
    if (trigger === 'clear') {
      localStorage.clear()
      window.dispatchEvent(new StorageEvent('storage', { key: null }))
    }
    if (trigger === 'visible') {
      document.dispatchEvent(new Event('visibilitychange'))
      expect(useAuthStore().isAuthenticated).toBe(true)
      visibility.mockReturnValue('visible')
      document.dispatchEvent(new Event('visibilitychange'))
    }
    if (trigger === 'focus') window.dispatchEvent(new Event('focus'))
    if (trigger === 'store') await expect(useAuthStore().refreshUser()).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
    await vi.advanceTimersByTimeAsync(60_000)
    expect(mocks.poll).toHaveBeenCalledOnce()
    expect(wrapper.find('[data-page]').exists()).toBe(false)
    expect(mocks.replace).toHaveBeenCalledWith({ path: '/login', query: { redirect: route.fullPath } })
    expect(mocks.clear).toHaveBeenCalledOnce()
    expect(mocks.fetchAnnouncements).not.toHaveBeenCalled()
    expect(mocks.logout).not.toHaveBeenCalled()
    expect(localStorage.getItem('auth_token')).toBe(trigger === 'clear' ? null : token('second'))
    expect(localStorage.getItem('auth_user')).toBe(trigger === 'clear' ? null : '{"id":2}')
  })

  it('keeps the page active on peer rotation and removes listeners at unmount', async () => {
    const wrapper = mount(App)
    storeToken(token('first', 'rotated'))
    await vi.advanceTimersByTimeAsync(1000)
    expect(mocks.poll).toHaveBeenCalledOnce()
    wrapper.unmount()
    storeToken(token('second'))
    window.dispatchEvent(new Event('focus'))
    expect(useAuthStore().isAuthenticated).toBe(true)
    expect(mocks.replace).not.toHaveBeenCalled()
  })

  it('keeps public pages mounted on peer logout', async () => {
    route.meta.requiresAuth = false
    const wrapper = mount(App)
    localStorage.removeItem('auth_token')
    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_token' }))
    await nextTick()
    expect(useAuthStore().isAuthenticated).toBe(false)
    expect(wrapper.find('[data-page]').exists()).toBe(true)
    expect(mocks.replace).not.toHaveBeenCalled()
  })

  it('stops protected content during regular sign-out', async () => {
    const wrapper = mount(App)
    await useAuthStore().logout()
    await nextTick()
    expect(mocks.logout).toHaveBeenCalledOnce()
    expect(wrapper.find('[data-page]').exists()).toBe(false)
  })
})
