import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { AxiosInstance } from 'axios'

vi.mock('@/i18n', () => ({ getLocale: () => 'en' }))

/** What the pages read after a failed request, for example `error.response?.data?.detail || t('...')`. */
interface PageError {
  status: number
  code?: number | string
  message: string
  response?: {
    status: number
    data: { detail?: string; message?: string; reason?: string; error?: string; code?: string }
  }
}

describe('reason of a failed request', () => {
  let apiClient: AxiosInstance

  beforeEach(async () => {
    localStorage.clear()
    vi.resetModules()
    apiClient = (await import('@/api/client')).apiClient
  })

  async function failWith(status: number, data: unknown): Promise<PageError> {
    apiClient.defaults.adapter = vi.fn().mockRejectedValue({
      message: `Request failed with status code ${status}`,
      code: 'ERR_BAD_REQUEST',
      response: { status, data },
      config: { url: '/admin/proxies', headers: {} },
    })
    return apiClient.post('/admin/proxies').then(
      () => { throw new Error('the request must fail') },
      (error: PageError) => error,
    )
  }

  it('is where the pages look for it', async () => {
    const error = await failWith(400, { code: 400, message: 'proxy host is private', reason: 'PROXY_HOST_PRIVATE' })

    expect(error.response?.data.detail).toBe('proxy host is private')
    expect(error.response?.data.message).toBe('proxy host is private')
    expect(error).toMatchObject({ status: 400, code: 400, message: 'proxy host is private' })
  })

  it('names the case in the fields that the pages compare', async () => {
    const error = await failWith(409, { code: 409, message: 'email already exists', reason: 'EMAIL_EXISTS' })

    expect(error.response?.status).toBe(409)
    expect(error.response?.data.reason).toBe('EMAIL_EXISTS')
    // The sign-in pages call trim() on it, so it must never be the numeric status.
    expect(error.response?.data.code).toBe('EMAIL_EXISTS')
  })

  it('keeps a code that is a word', async () => {
    const error = await failWith(403, { code: 'INSUFFICIENT_BALANCE', message: 'balance is used up' })

    expect(error.response?.data.code).toBe('INSUFFICIENT_BALANCE')
  })

  it('keeps other fields of the answer', async () => {
    const error = await failWith(409, { error: 'mixed_channel_warning', message: 'Group mixes two platforms' })

    expect(error.response?.data.error).toBe('mixed_channel_warning')
    expect(error.response?.data.code).toBeUndefined()
  })

  it.each([
    ['an unexpected failure', 500, { code: 500, message: 'internal error' }],
    ['an error page of a proxy', 502, '<html><body>Bad Gateway</body></html>'],
  ])('is left out for %s, so that the page says what failed', async (_name, status, data) => {
    const error = await failWith(status, data)

    expect(error.response?.status).toBe(status)
    expect(error.response?.data.detail).toBeUndefined()
    expect(error.response?.data.message).toBeUndefined()
    expect(error.message).toBeTruthy()
  })

  it('reaches the page when an answer with status 200 carries an error', async () => {
    apiClient.defaults.adapter = vi.fn().mockResolvedValue({
      status: 200, data: { code: 1001, message: 'name is taken' }, headers: {}, config: {}, statusText: 'OK',
    })

    await expect(apiClient.get('/test')).rejects.toMatchObject({
      code: 1001,
      message: 'name is taken',
      response: { status: 200, data: { detail: 'name is taken' } },
    })
  })
})
