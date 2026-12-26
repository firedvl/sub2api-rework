import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'

// Mock authAPI
const mockLogin = vi.fn()
const mockLogin2FA = vi.fn()
const mockPasskeyLogin = vi.fn()
const mockLogout = vi.fn()
const mockGetCurrentUser = vi.fn()
const mockRegister = vi.fn()
const mockRefreshToken = vi.fn()

vi.mock('@/api', () => ({
  passkeyAPI: { login: (...args: unknown[]) => mockPasskeyLogin(...args) },
  authAPI: {
    login: (...args: any[]) => mockLogin(...args),
    login2FA: (...args: any[]) => mockLogin2FA(...args),
    logout: (...args: any[]) => mockLogout(...args),
    getCurrentUser: (...args: any[]) => mockGetCurrentUser(...args),
    register: (...args: any[]) => mockRegister(...args),
    refreshToken: (...args: any[]) => mockRefreshToken(...args),
  },
  isTotp2FARequired: (response: any) => response?.requires_2fa === true,
}))

const fakeUser = {
  id: 1,
  username: 'testuser',
  email: 'test@example.com',
  role: 'user' as const,
  balance: 100,
  concurrency: 5,
  status: 'active' as const,
  allowed_groups: null,
  created_at: '2024-01-01',
  updated_at: '2024-01-01',
}

const fakeAdminUser = {
  ...fakeUser,
  id: 2,
  username: 'admin',
  email: 'admin@example.com',
  role: 'admin' as const,
}

const fakeAuthResponse = {
  access_token: 'test-token-123',
  refresh_token: 'refresh-token-456',
  expires_in: 3600,
  token_type: 'Bearer',
  user: { ...fakeUser },
}

function pendingRequest<T>() {
  let resolve!: (response: T) => void
  let reject!: (reason: unknown) => void
  const request = new Promise<T>((accept, fail) => {
    resolve = accept
    reject = fail
  })
  return { request, resolve, reject }
}

describe('useAuthStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.useFakeTimers()
    vi.resetAllMocks()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  // --- login ---

  describe('login', () => {
    it('成功登录后设置 token 和 user', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()

      await store.login({ email: 'test@example.com', password: '123456' })

      expect(store.token).toBe('test-token-123')
      expect(store.user).toEqual(fakeUser)
      expect(store.isAuthenticated).toBe(true)
      expect(localStorage.getItem('auth_token')).toBe('test-token-123')
      expect(localStorage.getItem('auth_user')).toBe(JSON.stringify(fakeUser))
    })

    it('登录失败时清除状态并抛出错误', async () => {
      mockLogin.mockRejectedValue(new Error('Invalid credentials'))
      const store = useAuthStore()

      await expect(store.login({ email: 'test@example.com', password: 'wrong' })).rejects.toThrow(
        'Invalid credentials'
      )

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })

    it('需要 2FA 时返回响应但不设置认证状态', async () => {
      const twoFAResponse = { requires_2fa: true, temp_token: 'temp-123' }
      mockLogin.mockResolvedValue(twoFAResponse)
      const store = useAuthStore()

      const result = await store.login({ email: 'test@example.com', password: '123456' })

      expect(result).toEqual(twoFAResponse)
      expect(store.token).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })
  })

  // --- login2FA ---

  describe('login2FA', () => {
    it('2FA 验证成功后设置认证状态', async () => {
      mockLogin2FA.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()

      const user = await store.login2FA('temp-123', '654321')

      expect(store.token).toBe('test-token-123')
      expect(store.user).toEqual(fakeUser)
      expect(user).toEqual(fakeUser)
      expect(mockLogin2FA).toHaveBeenCalledWith({
        temp_token: 'temp-123',
        totp_code: '654321',
      })
    })

    it('2FA 验证失败时清除状态并抛出错误', async () => {
      mockLogin2FA.mockRejectedValue(new Error('Invalid TOTP'))
      const store = useAuthStore()

      await expect(store.login2FA('temp-123', '000000')).rejects.toThrow('Invalid TOTP')
      expect(store.token).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })
  })

  describe('sign-in failures', () => {
    const credentials = { email: fakeUser.email, password: 'password' }
    const attempts = [
      { name: 'password', api: mockLogin, start: () => useAuthStore().login(credentials) },
      { name: '2FA', api: mockLogin2FA, start: () => useAuthStore().login2FA('temp', '000000') },
      { name: 'passkey', api: mockPasskeyLogin, start: () => useAuthStore().loginWithPasskey() },
      { name: 'registration', api: mockRegister, start: () => useAuthStore().register(credentials) },
    ]

    it.each(attempts)('keeps a newer login after a delayed $name failure', async ({ api, start }) => {
      const store = useAuthStore()
      const old = pendingRequest<never>()
      api.mockReturnValueOnce(old.request)
      const result = start()
      mockLogin.mockResolvedValueOnce(fakeAuthResponse)
      await store.login(credentials)
      const error = { status: 500 }
      old.reject(error)
      await expect(result).rejects.toBe(error)
      expect(store.user).toEqual(fakeUser)
      expect(localStorage.getItem('auth_token')).toBe(fakeAuthResponse.access_token)
    })

    it.each([{ status: 500 }, { status: 401, code: 'AUTH_SESSION_CHANGED' }])(
      'keeps a different tab session after an old $status response',
      async (error) => {
        const old = pendingRequest<never>()
        mockLogin.mockReturnValueOnce(old.request)
        const result = useAuthStore().login(credentials)
        localStorage.setItem('auth_token', 'other-tab')
        localStorage.setItem('auth_user', JSON.stringify(fakeAdminUser))
        localStorage.setItem('refresh_token', 'other-refresh')
        old.reject(error)
        await expect(result).rejects.toBe(error)
        expect(localStorage.getItem('auth_token')).toBe('other-tab')
        expect(localStorage.getItem('auth_user')).toBe(JSON.stringify(fakeAdminUser))
        expect(localStorage.getItem('refresh_token')).toBe('other-refresh')
      }
    )

    it('honors a session change signal even when the access token still matches', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce(fakeAuthResponse)
      await store.login(credentials)
      const error = { status: 401, code: 'AUTH_SESSION_CHANGED' }
      mockLogin.mockRejectedValueOnce(error)
      await expect(store.login(credentials)).rejects.toBe(error)
      expect(store.user).toEqual(fakeUser)
      expect(localStorage.getItem('auth_token')).toBe(fakeAuthResponse.access_token)
    })

    it('cleans up a partial session if the response cannot be applied', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, user: null })
      await expect(store.login(credentials)).rejects.toThrow()
      expect(store.token).toBeNull()
      expect(localStorage.getItem('refresh_token')).toBeNull()
    })

    it('clears local timers after the interceptor removes the active session', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce(fakeAuthResponse)
      await store.login(credentials)
      const old = pendingRequest<never>()
      mockLogin.mockReturnValueOnce(old.request)
      const result = store.login(credentials)
      localStorage.clear()
      old.reject({ status: 401 })
      await expect(result).rejects.toMatchObject({ status: 401 })
      expect(store.isAuthenticated).toBe(false)
      await vi.advanceTimersByTimeAsync(3600_000)
      expect(mockGetCurrentUser).not.toHaveBeenCalled()
      expect(mockRefreshToken).not.toHaveBeenCalled()
    })

    it('still clears the current session after a token rotation and a failed sign-in', async () => {
      const store = useAuthStore()
      const payload = btoa(JSON.stringify({ sid: 'same' }))
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, access_token: `a.${payload}.before` })
      await store.login(credentials)
      const old = pendingRequest<never>()
      mockLogin.mockReturnValueOnce(old.request)
      const result = store.login(credentials)
      localStorage.setItem('auth_token', `a.${payload}.after`)
      old.reject({ status: 500 })
      await expect(result).rejects.toMatchObject({ status: 500 })
      expect(store.isAuthenticated).toBe(false)
      expect(localStorage.getItem('auth_token')).toBeNull()
    })
  })

  describe('shared browser session', () => {
    it.each(['logout', 'poll', 'renewal', 'manual profile'])(
      'skips %s after another tab replaces the session',
      async action => {
        const store = useAuthStore()
        mockLogin.mockResolvedValueOnce({
          ...fakeAuthResponse,
          expires_in: action === 'renewal' ? 121 : 3600,
        })
        await store.login({ email: fakeUser.email, password: 'password' })
        localStorage.setItem('auth_token', 'new-session')
        localStorage.setItem('refresh_token', 'new-refresh')
        localStorage.setItem('auth_user', JSON.stringify(fakeAdminUser))
        mockGetCurrentUser.mockResolvedValue({ data: fakeAdminUser })
        mockRefreshToken.mockResolvedValue({ ...fakeAuthResponse, access_token: 'rotated' })

        if (action === 'logout') await store.logout()
        else if (action === 'manual profile') {
          await expect(store.refreshUser()).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
        } else await vi.advanceTimersByTimeAsync(action === 'renewal' ? 1000 : 60_000)

        expect(mockLogout).not.toHaveBeenCalled()
        expect(mockGetCurrentUser).not.toHaveBeenCalled()
        expect(mockRefreshToken).not.toHaveBeenCalled()
        expect(store.user).toBeNull()
        expect(store.token).toBeNull()
        await vi.advanceTimersByTimeAsync(3600_000)
        expect(mockGetCurrentUser).not.toHaveBeenCalled()
        expect(mockRefreshToken).not.toHaveBeenCalled()
        expect(localStorage.getItem('auth_token')).toBe('new-session')
        expect(localStorage.getItem('refresh_token')).toBe('new-refresh')
        expect(localStorage.getItem('auth_user')).toBe(JSON.stringify(fakeAdminUser))
      }
    )

    it('keeps polling, renewing and logging out after a peer rotates the same session', async () => {
      const store = useAuthStore()
      const payload = btoa(JSON.stringify({ sid: 'same' }))
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, access_token: `a.${payload}.original`, expires_in: 181 })
      await store.login({ email: fakeUser.email, password: 'password' })
      localStorage.setItem('auth_token', `a.${payload}.peer`)
      localStorage.setItem('refresh_token', 'peer-rotated')
      mockGetCurrentUser.mockResolvedValueOnce({ data: fakeUser })
      mockRefreshToken.mockResolvedValueOnce({ ...fakeAuthResponse, access_token: `a.${payload}.renewed` })
      await vi.advanceTimersByTimeAsync(61_000)
      expect(mockGetCurrentUser).toHaveBeenCalledOnce()
      expect(mockRefreshToken).toHaveBeenCalledOnce()
      expect(store.isAuthenticated).toBe(true)
      await store.logout()
      expect(mockLogout).toHaveBeenCalledOnce()
      expect(localStorage.getItem('auth_token')).toBeNull()
    })
  })

  // --- logout ---

  describe('logout', () => {
    it('stops local timers while preserving a replacement session in another tab', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: 'password' })
      const old = pendingRequest<void>()
      mockLogout.mockReturnValueOnce(old.request)
      const result = store.logout()
      localStorage.setItem('auth_token', 'other-tab')
      localStorage.setItem('auth_user', JSON.stringify(fakeAdminUser))
      localStorage.setItem('refresh_token', 'other-refresh')
      old.reject({ code: 'AUTH_SESSION_CHANGED' })
      await result
      expect(store.isAuthenticated).toBe(false)
      expect(localStorage.getItem('auth_token')).toBe('other-tab')
      expect(localStorage.getItem('auth_user')).toBe(JSON.stringify(fakeAdminUser))
      expect(localStorage.getItem('refresh_token')).toBe('other-refresh')
      await vi.advanceTimersByTimeAsync(3_600_000)
      expect(mockGetCurrentUser).not.toHaveBeenCalled()
      expect(mockRefreshToken).not.toHaveBeenCalled()
    })

    it('clears the current session even when remote sign-out fails', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: 'password' })
      mockLogout.mockRejectedValueOnce(new Error('network unavailable'))
      await store.logout()
      expect(store.isAuthenticated).toBe(false)
      expect(localStorage.getItem('auth_token')).toBeNull()
      expect(localStorage.getItem('refresh_token')).toBeNull()
    })

    it('keeps a replacement login when the earlier logout finishes', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: 'password' })
      const old = pendingRequest<void>()
      mockLogout.mockReturnValueOnce(old.request)
      const result = store.logout()
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, access_token: 'replacement', user: fakeAdminUser })
      await store.login({ email: fakeAdminUser.email, password: 'password' })
      old.resolve()
      await result
      expect(store.user).toEqual(fakeAdminUser)
      expect(localStorage.getItem('auth_token')).toBe('replacement')
    })

    it('注销后清除所有状态和 localStorage', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      mockLogout.mockResolvedValue(undefined)
      const store = useAuthStore()

      // 先登录
      await store.login({ email: 'test@example.com', password: '123456' })
      expect(store.isAuthenticated).toBe(true)

      // 注销
      await store.logout()

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(store.isAuthenticated).toBe(false)
      expect(localStorage.getItem('auth_token')).toBeNull()
      expect(localStorage.getItem('auth_user')).toBeNull()
      expect(localStorage.getItem('refresh_token')).toBeNull()
      expect(localStorage.getItem('token_expires_at')).toBeNull()
    })
  })

  // --- checkAuth ---

  describe('checkAuth', () => {
    it('从 localStorage 恢复持久化状态', () => {
      localStorage.setItem('auth_token', 'saved-token')
      localStorage.setItem('auth_user', JSON.stringify(fakeUser))

      // Mock refreshUser (getCurrentUser) 防止后台刷新报错
      mockGetCurrentUser.mockResolvedValue({ data: fakeUser })

      const store = useAuthStore()
      store.checkAuth()

      expect(store.token).toBe('saved-token')
      expect(store.user).toEqual(fakeUser)
      expect(store.isAuthenticated).toBe(true)
    })

    it('localStorage 无数据时保持未认证状态', () => {
      const store = useAuthStore()
      store.checkAuth()

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })

    it('localStorage 中用户数据损坏时清除状态', () => {
      localStorage.setItem('auth_token', 'saved-token')
      localStorage.setItem('auth_user', 'invalid-json{{{')

      const store = useAuthStore()
      store.checkAuth()

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(localStorage.getItem('auth_token')).toBeNull()
    })

    it('恢复 refresh token 和过期时间', () => {
      const futureTs = String(Date.now() + 3600_000)
      localStorage.setItem('auth_token', 'saved-token')
      localStorage.setItem('auth_user', JSON.stringify(fakeUser))
      localStorage.setItem('refresh_token', 'saved-refresh')
      localStorage.setItem('token_expires_at', futureTs)

      mockGetCurrentUser.mockResolvedValue({ data: fakeUser })

      const store = useAuthStore()
      store.checkAuth()

      expect(store.isAuthenticated).toBe(true)
    })

    it('恢复持久化 pending auth session', () => {
      localStorage.setItem(
        'pending_auth_session',
        JSON.stringify({
          token: 'pending-token',
          token_field: 'pending_auth_token',
          provider: 'wechat',
          redirect: '/profile',
        })
      )

      const store = useAuthStore()
      store.checkAuth()

      expect(store.hasPendingAuthSession).toBe(true)
      expect(store.pendingAuthSession).toEqual({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'wechat',
        redirect: '/profile',
      })
    })
  })

  describe('pending auth session', () => {
    it('persists and clears pending auth session state', () => {
      const store = useAuthStore()

      store.setPendingAuthSession({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'wechat',
        redirect: '/profile',
      })

      expect(store.hasPendingAuthSession).toBe(true)
      expect(JSON.parse(localStorage.getItem('pending_auth_session') || 'null')).toEqual({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'wechat',
        redirect: '/profile',
      })

      store.clearPendingAuthSession()

      expect(store.hasPendingAuthSession).toBe(false)
      expect(localStorage.getItem('pending_auth_session')).toBeNull()
    })

    it('restores a persisted pending oauth session without requiring a token value', () => {
      const firstStore = useAuthStore()

      firstStore.setPendingAuthSession({
        token: '',
        token_field: 'pending_oauth_token',
        provider: 'oidc',
        redirect: '/welcome',
        adoption_required: true,
        suggested_display_name: 'OIDC Nick'
      })

      setActivePinia(createPinia())
      const restoredStore = useAuthStore()
      restoredStore.checkAuth()

      expect(restoredStore.isAuthenticated).toBe(false)
      expect(restoredStore.hasPendingAuthSession).toBe(true)
      expect(restoredStore.pendingAuthSession).toEqual({
        token: '',
        token_field: 'pending_oauth_token',
        provider: 'oidc',
        redirect: '/welcome',
        adoption_required: true,
        suggested_display_name: 'OIDC Nick',
        suggested_avatar_url: undefined
      })
    })

    it('preserves pending auth session when registration fails', async () => {
      const store = useAuthStore()
      store.setPendingAuthSession({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'oidc',
        redirect: '/register',
      })
      mockRegister.mockRejectedValue(new Error('Register failed'))

      await expect(
        store.register({ email: 'user@example.com', password: 'secret-123' })
      ).rejects.toThrow('Register failed')

      expect(store.hasPendingAuthSession).toBe(true)
      expect(store.pendingAuthSession).toEqual({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'oidc',
        redirect: '/register',
      })
    })
  })

  // --- isAdmin ---

  describe('isAdmin', () => {
    it('管理员用户返回 true', async () => {
      const adminResponse = { ...fakeAuthResponse, user: { ...fakeAdminUser } }
      mockLogin.mockResolvedValue(adminResponse)
      const store = useAuthStore()

      await store.login({ email: 'admin@example.com', password: '123456' })

      expect(store.isAdmin).toBe(true)
    })

    it('普通用户返回 false', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()

      await store.login({ email: 'test@example.com', password: '123456' })

      expect(store.isAdmin).toBe(false)
    })

    it('未登录时返回 false', () => {
      const store = useAuthStore()
      expect(store.isAdmin).toBe(false)
    })
  })

  // --- refreshUser ---

  describe('refreshUser', () => {
    async function login() {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: 'password' })
      return store
    }

    it('rejects a late profile without restoring admin data after logout', async () => {
      const store = await login()
      const old = pendingRequest<unknown>()
      mockGetCurrentUser.mockReturnValueOnce(old.request)
      const result = store.refreshUser()
      await store.logout()
      old.resolve({ data: { ...fakeAdminUser, run_mode: 'simple' } })
      await expect(result).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
      expect(store.user).toBeNull()
      expect(store.isAdmin).toBe(false)
      expect(store.isSimpleMode).toBe(false)
      expect(localStorage.getItem('auth_user')).toBeNull()
    })

    it('ignores an old 401 after another sign-in, even with the same token', async () => {
      const store = await login()
      const old = pendingRequest<unknown>()
      mockGetCurrentUser.mockReturnValueOnce(old.request)
      const result = store.refreshUser()
      await store.logout()
      await login()
      old.reject({ status: 401 })
      await expect(result).rejects.toMatchObject({ status: 401 })
      expect(store.user).toEqual(fakeUser)
      expect(localStorage.getItem('auth_token')).toBe(fakeAuthResponse.access_token)
    })

    it('leaves a restored session intact when an old profile request finishes', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, expires_in: 121 })
      await store.login({ email: fakeUser.email, password: 'password' })
      const old = pendingRequest<unknown>()
      mockGetCurrentUser.mockReturnValueOnce(old.request).mockResolvedValueOnce({ data: fakeAdminUser })
      const result = store.refreshUser()
      localStorage.setItem('auth_token', 'restored')
      localStorage.setItem('auth_user', JSON.stringify(fakeAdminUser))
      localStorage.removeItem('refresh_token')
      store.checkAuth()
      old.resolve({ data: fakeUser })
      await expect(result).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
      expect(store.user).toEqual(fakeAdminUser)
      expect(localStorage.getItem('auth_user')).toBe(JSON.stringify(fakeAdminUser))
      await vi.advanceTimersByTimeAsync(1000)
      expect(mockRefreshToken).not.toHaveBeenCalled()
    })

    it('preserves a replacement OAuth login when the older callback finishes late', async () => {
      const store = useAuthStore()
      const old = pendingRequest<unknown>()
      mockGetCurrentUser.mockReturnValueOnce(old.request).mockResolvedValueOnce({ data: fakeUser })
      const result = store.setToken('old')
      await store.setToken('new')
      old.resolve({ data: fakeAdminUser })
      await expect(result).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
      expect(store.token).toBe('new')
      expect(store.user).toEqual(fakeUser)
      expect(localStorage.getItem('auth_user')).toBe(JSON.stringify(fakeUser))
      mockGetCurrentUser.mockResolvedValueOnce({ data: fakeUser })
      await vi.advanceTimersByTimeAsync(60_000)
      expect(mockGetCurrentUser).toHaveBeenCalledTimes(3)
    })

    it('respects the client session change signal and still clears a current 401', async () => {
      const store = await login()
      const changed = { status: 401, code: 'AUTH_SESSION_CHANGED' }
      mockGetCurrentUser.mockRejectedValueOnce(changed).mockRejectedValueOnce({ status: 401 })
      await expect(store.refreshUser()).rejects.toBe(changed)
      expect(store.isAuthenticated).toBe(true)
      await expect(store.refreshUser()).rejects.toMatchObject({ status: 401 })
      expect(store.isAuthenticated).toBe(false)
      expect(localStorage.getItem('auth_user')).toBeNull()
      await vi.advanceTimersByTimeAsync(60_000)
      expect(mockGetCurrentUser).toHaveBeenCalledTimes(2)
    })

    it('accepts a profile across a proactive rotation within the same session', async () => {
      const store = useAuthStore()
      const profile = pendingRequest<unknown>()
      mockGetCurrentUser.mockReturnValueOnce(profile.request)
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, expires_in: 121 })
      mockRefreshToken.mockResolvedValueOnce({ ...fakeAuthResponse, access_token: 'rotated' })
      await store.login({ email: fakeUser.email, password: 'password' })
      const result = store.refreshUser()
      await vi.advanceTimersByTimeAsync(1000)
      expect(store.token).toBe('rotated')
      profile.resolve({ data: { ...fakeUser, balance: 120 } })
      await expect(result).resolves.toMatchObject({ balance: 120 })
      expect(store.user?.balance).toBe(120)
    })

    it('discards a pending proactive refresh after logout without rescheduling', async () => {
      const store = useAuthStore()
      const rotation = pendingRequest<unknown>()
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, expires_in: 121 })
      mockRefreshToken.mockReturnValueOnce(rotation.request)
      await store.login({ email: fakeUser.email, password: 'password' })
      await vi.advanceTimersByTimeAsync(1000)
      expect(mockRefreshToken).toHaveBeenCalledOnce()
      await store.logout()
      rotation.resolve({ ...fakeAuthResponse, access_token: 'rotated' })
      await vi.advanceTimersByTimeAsync(0)
      expect(store.token).toBeNull()
      expect(localStorage.getItem('token_expires_at')).toBeNull()
      await vi.advanceTimersByTimeAsync(3600_000)
      expect(mockRefreshToken).toHaveBeenCalledOnce()
    })

    it('刷新用户数据并更新 localStorage', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()
      await store.login({ email: 'test@example.com', password: '123456' })

      const updatedUser = { ...fakeUser, username: 'updated-name' }
      mockGetCurrentUser.mockResolvedValue({ data: updatedUser })

      const result = await store.refreshUser()

      expect(result).toEqual(updatedUser)
      expect(store.user).toEqual(updatedUser)
      expect(JSON.parse(localStorage.getItem('auth_user')!)).toEqual(updatedUser)
    })

    it('未认证时抛出错误', async () => {
      const store = useAuthStore()
      await expect(store.refreshUser()).rejects.toThrow('Not authenticated')
    })
  })

  // --- isSimpleMode ---

  describe('isSimpleMode', () => {
    it('run_mode 为 simple 时返回 true', async () => {
      const simpleResponse = {
        ...fakeAuthResponse,
        user: { ...fakeUser, run_mode: 'simple' as const },
      }
      mockLogin.mockResolvedValue(simpleResponse)
      const store = useAuthStore()

      await store.login({ email: 'test@example.com', password: '123456' })

      expect(store.isSimpleMode).toBe(true)
    })

    it('默认为 standard 模式', () => {
      const store = useAuthStore()
      expect(store.isSimpleMode).toBe(false)
    })
  })
})
