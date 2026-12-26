import { computed, onMounted, ref, watch } from 'vue'
import { adminAPI } from '@/api/admin'

const errorAccounts = ref(0)
const limitedAccounts = ref(0)
const totalAccounts = ref(0)
const loaded = ref(false)
let subscribers = 0
let timer: number | undefined
let pending: symbol | undefined

async function refresh() {
  if (!subscribers || pending || document.visibilityState === 'hidden') return
  const request = Symbol()
  pending = request
  try {
    const stats = await adminAPI.dashboard.getStats()
    if (pending !== request) return
    errorAccounts.value = Number(stats.error_accounts) || 0
    limitedAccounts.value = (Number(stats.ratelimit_accounts) || 0) + (Number(stats.overload_accounts) || 0)
    totalAccounts.value = Number(stats.total_accounts) || 0
    loaded.value = true
  } catch {
    // The shell keeps its last known state; pages report their own load errors.
  } finally {
    if (pending === request) pending = undefined
  }
}

function unsubscribe() {
  subscribers -= 1
  if (subscribers > 0) return
  window.clearInterval(timer)
  timer = undefined
  pending = undefined
  errorAccounts.value = 0
  limitedAccounts.value = 0
  totalAccounts.value = 0
  loaded.value = false
}

/**
 * A light, shared heartbeat for the shell: account fault counts from the
 * dashboard summary, refreshed every minute while any shell component uses it.
 */
export function useGatewayPulse(enabled: () => boolean) {
  onMounted(() => {
    // Release exactly once on role loss or unmount, even during a same-tick login.
    watch(enabled, (active, _, onCleanup) => {
      if (!active) return
      subscribers += 1
      onCleanup(unsubscribe)
      if (subscribers === 1) {
        timer = window.setInterval(refresh, 60_000)
        void refresh()
      }
    }, { immediate: true, flush: 'sync' })
  })

  const attention = computed(() => errorAccounts.value + limitedAccounts.value)
  const tone = computed<'ok' | 'warn' | 'bad'>(() => {
    if (errorAccounts.value > 0 && errorAccounts.value >= totalAccounts.value) return 'bad'
    return attention.value > 0 ? 'warn' : 'ok'
  })

  return { attention, errorAccounts, limitedAccounts, totalAccounts, tone, loaded, refresh }
}
