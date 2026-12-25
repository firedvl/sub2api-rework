<template>
  <div class="auth-codex-shell">
    <div class="w-full max-w-2xl">
      <!-- Logo & Title -->
      <div class="auth-codex-brand">
        <div class="auth-codex-logo">
          <img src="/logo.svg" alt="" aria-hidden="true" class="h-full w-full object-contain" />
        </div>
        <h1>{{ t('setup.title') }}</h1>
        <p>{{ t('setup.description') }}</p>
      </div>

      <!-- Progress Steps -->
      <ol class="mb-8 flex items-center justify-center">
        <li
          v-for="(step, index) in steps"
          :key="step.id"
          class="flex items-center"
          :aria-current="currentStep === index ? 'step' : undefined"
        >
          <span
            v-if="index > 0"
            aria-hidden="true"
            class="mx-2 h-0.5 w-6 sm:mx-3 sm:w-12"
            :class="currentStep >= index ? 'bg-primary-500' : 'bg-gray-200 dark:bg-dark-700'"
          ></span>
          <span
            :class="[
              'flex h-8 w-8 flex-shrink-0 items-center justify-center rounded-full text-sm font-semibold transition-all',
              currentStep > index
                ? 'bg-primary-500 text-white'
                : currentStep === index
                  ? 'bg-primary-500 text-white ring-4 ring-primary-100 dark:ring-primary-900'
                  : 'bg-gray-200 text-gray-500 dark:bg-dark-700 dark:text-dark-400'
            ]"
          >
            <Icon v-if="currentStep > index" name="check" size="md" :stroke-width="2" />
            <template v-else>{{ index + 1 }}</template>
          </span>
          <span
            class="sr-only text-sm font-medium sm:not-sr-only sm:ml-2"
            :class="currentStep >= index ? 'text-gray-900 dark:text-white' : 'text-gray-500 dark:text-dark-400'"
          >
            {{ step.title }}
          </span>
        </li>
      </ol>

      <!-- Step Content -->
      <form class="auth-codex-card" @submit.prevent="submitStep">
        <!-- Step 1: Database -->
        <div v-if="currentStep === 0" class="space-y-6">
          <div class="mb-6 text-center">
            <h2 ref="heading" tabindex="-1" class="text-xl font-semibold text-gray-900 outline-none dark:text-white">
              {{ t('setup.database.title') }}
            </h2>
            <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
              {{ t('setup.database.description') }}
            </p>
          </div>

          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label for="setup-db-host" class="input-label">{{ t('setup.database.host') }}</label>
              <input
                id="setup-db-host"
                v-model="formData.database.host"
                type="text"
                class="input"
                placeholder="localhost"
                required
                autocomplete="off"
              />
            </div>
            <div>
              <label for="setup-db-port" class="input-label">{{ t('setup.database.port') }}</label>
              <input
                id="setup-db-port"
                v-model.number="formData.database.port"
                type="number"
                class="input"
                placeholder="5432"
                required
                min="1"
                max="65535"
              />
            </div>
          </div>

          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label for="setup-db-user" class="input-label">{{ t('setup.database.username') }}</label>
              <input
                id="setup-db-user"
                v-model="formData.database.user"
                type="text"
                class="input"
                placeholder="postgres"
                required
                autocomplete="off"
              />
            </div>
            <div>
              <label for="setup-db-password" class="input-label">{{ t('setup.database.password') }}</label>
              <input
                id="setup-db-password"
                v-model="formData.database.password"
                type="password"
                class="input"
                :placeholder="t('setup.database.passwordPlaceholder')"
                autocomplete="new-password"
              />
            </div>
          </div>

          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label for="setup-db-name" class="input-label">{{ t('setup.database.databaseName') }}</label>
              <input
                id="setup-db-name"
                v-model="formData.database.dbname"
                type="text"
                class="input"
                placeholder="sub2api"
                required
                autocomplete="off"
                aria-describedby="setup-db-name-hint"
              />
              <p id="setup-db-name-hint" class="input-hint">{{ t('setup.database.databaseNameHint') }}</p>
            </div>
            <div>
              <label for="setup-db-ssl" class="input-label">{{ t('setup.database.sslMode') }}</label>
              <Select
                id="setup-db-ssl"
                v-model="formData.database.sslmode"
                :aria-label="t('setup.database.sslMode')"
                :options="[
                  { value: 'disable', label: t('setup.database.ssl.disable') },
                  { value: 'require', label: t('setup.database.ssl.require') },
                  { value: 'verify-ca', label: t('setup.database.ssl.verifyCa') },
                  { value: 'verify-full', label: t('setup.database.ssl.verifyFull') }
                ]"
              />
            </div>
          </div>
        </div>

        <!-- Step 2: Redis -->
        <div v-if="currentStep === 1" class="space-y-6">
          <div class="mb-6 text-center">
            <h2 ref="heading" tabindex="-1" class="text-xl font-semibold text-gray-900 outline-none dark:text-white">
              {{ t('setup.redis.title') }}
            </h2>
            <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
              {{ t('setup.redis.description') }}
            </p>
          </div>

          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label for="setup-redis-host" class="input-label">{{ t('setup.redis.host') }}</label>
              <input
                id="setup-redis-host"
                v-model="formData.redis.host"
                type="text"
                class="input"
                placeholder="localhost"
                required
                autocomplete="off"
              />
            </div>
            <div>
              <label for="setup-redis-port" class="input-label">{{ t('setup.redis.port') }}</label>
              <input
                id="setup-redis-port"
                v-model.number="formData.redis.port"
                type="number"
                class="input"
                placeholder="6379"
                required
                min="1"
                max="65535"
              />
            </div>
          </div>

          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label for="setup-redis-user" class="input-label">{{ t('setup.redis.username') }}</label>
              <input
                id="setup-redis-user"
                v-model="formData.redis.username"
                type="text"
                class="input"
                :placeholder="t('setup.redis.usernamePlaceholder')"
                autocomplete="off"
              />
            </div>
            <div>
              <label for="setup-redis-password" class="input-label">{{ t('setup.redis.password') }}</label>
              <input
                id="setup-redis-password"
                v-model="formData.redis.password"
                type="password"
                class="input"
                :placeholder="t('setup.redis.passwordPlaceholder')"
                autocomplete="new-password"
              />
            </div>
            <div>
              <label for="setup-redis-db" class="input-label">{{ t('setup.redis.database') }}</label>
              <input
                id="setup-redis-db"
                v-model.number="formData.redis.db"
                type="number"
                class="input"
                placeholder="0"
                required
                min="0"
                max="15"
              />
            </div>
          </div>

          <div class="flex items-center justify-between gap-4 rounded-xl border border-gray-200 p-3 dark:border-dark-700">
            <div>
              <p id="setup-redis-tls" class="text-sm font-medium text-gray-900 dark:text-white">
                {{ t('setup.redis.enableTls') }}
              </p>
              <p id="setup-redis-tls-hint" class="text-xs text-gray-500 dark:text-dark-400">
                {{ t('setup.redis.enableTlsHint') }}
              </p>
            </div>
            <Toggle
              v-model="formData.redis.enable_tls"
              aria-labelledby="setup-redis-tls"
              aria-describedby="setup-redis-tls-hint"
            />
          </div>
        </div>

        <!-- Step 3: Admin -->
        <div v-if="currentStep === 2" class="space-y-6">
          <div class="mb-6 text-center">
            <h2 ref="heading" tabindex="-1" class="text-xl font-semibold text-gray-900 outline-none dark:text-white">
              {{ t('setup.admin.title') }}
            </h2>
            <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
              {{ t('setup.admin.description') }}
            </p>
          </div>

          <div>
            <label for="setup-admin-email" class="input-label">{{ t('setup.admin.email') }}</label>
            <input
              id="setup-admin-email"
              v-model="formData.admin.email"
              type="email"
              class="input"
              placeholder="admin@example.com"
              required
              autocomplete="username"
            />
          </div>

          <div>
            <label for="setup-admin-password" class="input-label">{{ t('setup.admin.password') }}</label>
            <input
              id="setup-admin-password"
              v-model="formData.admin.password"
              type="password"
              class="input"
              :placeholder="t('setup.admin.passwordPlaceholder')"
              required
              minlength="8"
              autocomplete="new-password"
            />
          </div>

          <div>
            <label for="setup-admin-confirm" class="input-label">{{ t('setup.admin.confirmPassword') }}</label>
            <input
              id="setup-admin-confirm"
              ref="confirmInput"
              v-model="confirmPassword"
              type="password"
              class="input"
              :class="{ 'input-error': passwordMismatch }"
              :placeholder="t('setup.admin.confirmPasswordPlaceholder')"
              required
              autocomplete="new-password"
              :aria-invalid="passwordMismatch"
              aria-describedby="setup-admin-mismatch"
            />
            <p v-if="passwordMismatch" id="setup-admin-mismatch" class="input-error-text">
              {{ t('setup.admin.passwordMismatch') }}
            </p>
          </div>
        </div>

        <!-- Step 4: Complete -->
        <div v-if="currentStep === 3" class="space-y-6">
          <div class="mb-6 text-center">
            <h2 ref="heading" tabindex="-1" class="text-xl font-semibold text-gray-900 outline-none dark:text-white">
              {{ t('setup.ready.title') }}
            </h2>
            <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
              {{ t('setup.ready.description') }}
            </p>
          </div>

          <div class="space-y-4">
            <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
              <h3 class="mb-2 text-sm font-medium text-gray-500 dark:text-dark-400">
                {{ t('setup.ready.database') }}
              </h3>
              <p class="break-all text-gray-900 dark:text-white">
                {{ formData.database.user }}@{{ formData.database.host }}:{{
                  formData.database.port
                }}/{{ formData.database.dbname }}
              </p>
            </div>

            <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
              <h3 class="mb-2 text-sm font-medium text-gray-500 dark:text-dark-400">
                {{ t('setup.ready.redis') }}
              </h3>
              <p class="break-all text-gray-900 dark:text-white">
                {{ formData.redis.host }}:{{ formData.redis.port }}
              </p>
            </div>

            <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
              <h3 class="mb-2 text-sm font-medium text-gray-500 dark:text-dark-400">
                {{ t('setup.ready.adminEmail') }}
              </h3>
              <p class="break-all text-gray-900 dark:text-white">{{ formData.admin.email }}</p>
            </div>

            <div>
              <label for="setup-timezone" class="input-label">{{ t('setup.ready.timezone') }}</label>
              <Select
                id="setup-timezone"
                v-model="formData.timezone"
                :options="timezones"
                searchable
                :aria-label="t('setup.ready.timezone')"
                aria-describedby="setup-timezone-hint"
              />
              <p id="setup-timezone-hint" class="input-hint">{{ t('setup.ready.timezoneHint') }}</p>
            </div>
          </div>
        </div>

        <!-- Error Message -->
        <div
          v-if="errorMessage"
          role="alert"
          class="mt-6 rounded-xl border border-red-200 bg-red-50 p-4 dark:border-red-800/50 dark:bg-red-900/20"
        >
          <div class="flex items-start gap-3">
            <Icon name="exclamationCircle" size="md" class="flex-shrink-0 text-red-500" />
            <p class="text-sm text-red-700 dark:text-red-400">{{ errorMessage }}</p>
          </div>
        </div>

        <!-- Success Message -->
        <div
          v-if="installSuccess"
          role="status"
          class="mt-6 rounded-xl border border-green-200 bg-green-50 p-4 dark:border-green-800/50 dark:bg-green-900/20"
        >
          <div class="flex items-start gap-3">
            <span v-if="!serviceReady" class="spinner h-5 w-5 flex-shrink-0 text-green-500" aria-hidden="true"></span>
            <Icon v-else name="checkCircle" size="md" class="flex-shrink-0 text-green-500" />
            <div>
              <p class="text-sm font-medium text-green-700 dark:text-green-400">
                {{ t('setup.status.completed') }}
              </p>
              <p class="mt-1 text-sm text-green-600 dark:text-green-500">
                {{
                  serviceReady
                    ? t('setup.status.redirecting')
                    : t('setup.status.restarting')
                }}
              </p>
            </div>
          </div>
        </div>

        <!-- Navigation Buttons -->
        <div v-if="!installSuccess" class="mt-8 flex justify-between">
          <button
            v-if="currentStep > 0"
            type="button"
            :disabled="busy"
            class="btn btn-secondary"
            @click="goToStep(currentStep - 1)"
          >
            <Icon name="chevronLeft" size="sm" class="mr-2" :stroke-width="2" />
            {{ t('common.back') }}
          </button>

          <button type="submit" :disabled="busy" class="btn btn-primary ml-auto">
            <span v-if="busy" class="spinner -ml-1 mr-2 h-4 w-4" aria-hidden="true"></span>
            {{ submitLabel }}
            <Icon v-if="!busy && currentStep < 3" name="chevronRight" size="sm" class="ml-2" :stroke-width="2" />
          </button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { testDatabase, testRedis, install, type InstallRequest } from '@/api/setup'
import { buildGatewayUrl } from '@/api/client'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()

const steps = computed(() => [
  { id: 'database', title: t('setup.steps.database') },
  { id: 'redis', title: t('setup.steps.redis') },
  { id: 'admin', title: t('setup.steps.admin') },
  { id: 'review', title: t('setup.steps.review') }
])

const currentStep = ref(0)
const heading = ref<HTMLElement | null>(null)
const confirmInput = ref<HTMLInputElement | null>(null)
const errorMessage = ref('')
const busy = ref(false)
const installSuccess = ref(false)
const confirmPassword = ref('')
const serviceReady = ref(false)

const browserTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const timezones = [...new Set([browserTimezone, 'UTC', ...(Intl.supportedValuesOf?.('timeZone') ?? [])])].map((zone) => ({
  value: zone,
  label: zone.replace(/_/g, ' ')
}))

const formData = reactive<InstallRequest>({
  database: {
    host: 'localhost',
    port: 5432,
    user: 'postgres',
    password: '',
    dbname: 'sub2api',
    sslmode: 'disable'
  },
  redis: {
    host: 'localhost',
    port: 6379,
    username: '',
    password: '',
    db: 0,
    enable_tls: false
  },
  admin: {
    email: '',
    password: ''
  },
  timezone: browserTimezone
})

const passwordMismatch = computed(
  () => confirmPassword.value !== '' && formData.admin.password !== confirmPassword.value
)

const submitLabel = computed(() => {
  if (currentStep.value === 3) {
    return busy.value ? t('setup.status.installing') : t('setup.status.completeInstallation')
  }
  return busy.value ? t('setup.status.testing') : t('common.next')
})

async function goToStep(step: number) {
  errorMessage.value = ''
  currentStep.value = step
  await nextTick()
  heading.value?.focus()
}

// Each connection is tested with the values on screen before the wizard moves on.
async function submitStep() {
  if (busy.value) return
  if (currentStep.value === 2 && passwordMismatch.value) {
    confirmInput.value?.focus()
    return
  }

  busy.value = true
  errorMessage.value = ''
  try {
    if (currentStep.value === 0) await testDatabase(formData.database)
    if (currentStep.value === 1) await testRedis(formData.redis)
    if (currentStep.value === 3) {
      await install(formData)
      installSuccess.value = true
      // Start polling for service restart
      void waitForServiceRestart()
      return
    }
    await goToStep(currentStep.value + 1)
  } catch (error: unknown) {
    const err = error as { response?: { data?: { detail?: string; message?: string } }; message?: string }
    errorMessage.value =
      err.response?.data?.detail || err.response?.data?.message || err.message || t('setup.status.failed')
  } finally {
    busy.value = false
  }
}

// Wait for service to restart and become available
async function waitForServiceRestart() {
  const maxAttempts = 60 // Increase to 60 attempts, ~60 seconds max
  const interval = 1000 // 1 second between attempts

  // Wait a moment for the service to start restarting
  await new Promise((resolve) => setTimeout(resolve, 3000))

  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    try {
      // Use setup status endpoint as it tells us the real mode
      // Service might return 404 or connection refused while restarting
      const response = await fetch(buildGatewayUrl('/setup/status'), {
        method: 'GET',
        cache: 'no-store'
      })

      if (response.ok) {
        const data = await response.json()
        // If needs_setup is false, service has restarted in normal mode
        if (data.data && !data.data.needs_setup) {
          serviceReady.value = true
          // Redirect to login page after a short delay
          setTimeout(() => {
            window.location.href = '/login'
          }, 1500)
          return
        }
      }
    } catch {
      // Service not ready or network error during restart, continue polling
    }

    await new Promise((resolve) => setTimeout(resolve, interval))
  }

  // If we reach here, service didn't restart in time
  // Show a message to refresh manually
  errorMessage.value = t('setup.status.timeout')
}
</script>
