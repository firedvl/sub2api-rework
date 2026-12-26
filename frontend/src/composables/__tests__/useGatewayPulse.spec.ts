import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useGatewayPulse } from '../useGatewayPulse'

const getStats = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { dashboard: { getStats } } }))

enableAutoUnmount(afterEach)

function subscribe(admin = ref(true)) {
  let pulse!: ReturnType<typeof useGatewayPulse>
  const wrapper = mount({
    setup() {
      pulse = useGatewayPulse(() => admin.value)
      return () => null
    }
  })
  return { pulse, wrapper }
}

const stats = { error_accounts: 1, ratelimit_accounts: 2, overload_accounts: 1, total_accounts: 8 }

function deferStats(sample: Partial<typeof stats> = stats) {
  let finish!: () => void
  getStats.mockReturnValueOnce(new Promise(resolve => {
    finish = () => resolve(sample)
  }))
  return finish
}

describe('gateway pulse', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    getStats.mockReset().mockResolvedValue(stats)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it('shares a timer and keeps polling until the last subscriber leaves', async () => {
    const first = subscribe()
    const second = subscribe()
    await flushPromises()
    expect(getStats).toHaveBeenCalledTimes(1)
    expect(second.pulse.attention.value).toBe(4)
    expect(second.pulse.tone.value).toBe('warn')
    first.wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getStats).toHaveBeenCalledTimes(2)
    second.wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getStats).toHaveBeenCalledTimes(2)
  })

  it('skips hidden tabs and retries after errors without discarding the last good sample', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    const { pulse } = subscribe()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getStats).not.toHaveBeenCalled()
    visibility.mockReturnValue('visible')
    await vi.advanceTimersByTimeAsync(60_000)
    getStats.mockRejectedValueOnce(new Error('offline'))
    await vi.advanceTimersByTimeAsync(60_000)
    expect(pulse.attention.value).toBe(4)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getStats).toHaveBeenCalledTimes(3)
  })

  it('allows one outstanding request across timer and manual refreshes', async () => {
    const finish = deferStats()
    const { pulse } = subscribe()
    void pulse.refresh()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(getStats).toHaveBeenCalledTimes(1)
    finish()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getStats).toHaveBeenCalledTimes(2)
  })

  it('responds to role changes and clears counters before a new session loads', async () => {
    const admin = ref(false)
    const { pulse } = subscribe(admin)
    expect(getStats).not.toHaveBeenCalled()
    admin.value = true
    await flushPromises()
    expect(pulse.loaded.value).toBe(true)
    expect(pulse.attention.value).toBe(4)
    admin.value = false
    expect(pulse.loaded.value).toBe(false)
    expect(pulse.attention.value).toBe(0)
    expect(pulse.totalAccounts.value).toBe(0)
    await pulse.refresh()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getStats).toHaveBeenCalledTimes(1)
  })

  it('ignores a previous session response without releasing the current request', async () => {
    const finishOld = deferStats()
    const finishNew = deferStats({ total_accounts: 3 })
    const admin = ref(true)
    const { pulse } = subscribe(admin)
    admin.value = false
    admin.value = true
    finishOld()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(pulse.loaded.value).toBe(false)
    expect(getStats).toHaveBeenCalledTimes(2)
    finishNew()
    await flushPromises()
    expect(pulse.loaded.value).toBe(true)
    expect(pulse.totalAccounts.value).toBe(3)
    expect(pulse.tone.value).toBe('ok')
  })

  it('makes no calls over an hour after logout clears the role before unmount', async () => {
    const admin = ref(true)
    const { wrapper } = subscribe(admin)
    await flushPromises()
    expect(getStats).toHaveBeenCalledTimes(1)
    admin.value = false
    wrapper.unmount()
    getStats.mockClear()
    await vi.advanceTimersByTimeAsync(60 * 60_000)
    expect(getStats).not.toHaveBeenCalled()
  })
})
