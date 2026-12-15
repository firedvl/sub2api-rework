import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import UpdateSettingsCard from '../UpdateSettingsCard.vue'

const { checkUpdates, prepareUpdate, prepareRecovery, installUpdate, rollbackUpdate, recoverUpdate, run } = vi.hoisted(() => ({
  checkUpdates: vi.fn(), prepareUpdate: vi.fn(), prepareRecovery: vi.fn(), installUpdate: vi.fn(), rollbackUpdate: vi.fn(), recoverUpdate: vi.fn(), run: vi.fn()
}))

vi.mock('@/api/admin/system', () => ({
  checkUpdates, prepareUpdate, prepareRecovery, installUpdate, rollbackUpdate, recoverUpdate,
  default: { checkUpdates, prepareUpdate, installUpdate, rollbackUpdate, recoverUpdate }
}))
vi.mock('@/composables/useStepUp', () => ({
  useStepUp: () => ({ visible: { value: false }, run }),
  isStepUpBlocked: () => false,
  isStepUpCancelled: () => false,
  stepUpBlockReason: () => ''
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key })
}))

const ConfirmDialogStub = { name: 'ConfirmDialog', props: ['show', 'title'], template: '<div v-if="show"><slot /><button type="button" @click="$emit(\'confirm\')">confirm</button></div>' }

function updateStatus(state: string, updaterState = 'idle', prepared = '', updaterVersion = '1.1.5') {
  return {
    current_version: '1.2.3-rework.1', current_git_commit: 'running-sha', upstream_baseline: 'v1.2.2', upstream_baseline_sha: 'baseline-sha', latest_rework_version: '1.2.3-rework.4', latest_upstream: 'v1.2.3', update_channel: 'stable', checked_at: '2026-08-28T00:00:00Z',
    latest_compatible_rework: '1.2.3-rework.4', state, installable: state === 'update_ready', release_notes: { upstream: '<b>safe text</b>', rework: '', compatibility: 'Review pending.', migrations: '', rollback: '' },
    updater: { healthy: updaterState !== 'unavailable', state: updaterState, updater_version: updaterVersion, busy: false, prepared_version: prepared, rollback_version: '1.2.3-rework.0' }
  }
}

function mountCard() {
  setActivePinia(createPinia())
  return mount(UpdateSettingsCard, { global: { stubs: { ConfirmDialog: ConfirmDialogStub, TotpStepUpDialog: true, Icon: true } } })
}

describe('UpdateSettingsCard', () => {
  beforeEach(() => {
    checkUpdates.mockReset(); prepareUpdate.mockReset(); prepareRecovery.mockReset(); installUpdate.mockReset(); rollbackUpdate.mockReset(); recoverUpdate.mockReset(); run.mockReset()
    run.mockImplementation((operation: () => unknown) => operation())
  })

  it('shows a compatibility-pending release without unsafe actions or HTML rendering', async () => {
    checkUpdates.mockResolvedValue(updateStatus('compatibility_pending'))
    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.text()).toContain('admin.settings.updates.states.compatibility_pending')
    expect(wrapper.text()).toContain('admin.settings.updates.embeddedUpstream')
    expect(wrapper.text()).toContain('v1.2.2')
    expect(wrapper.text()).toContain('admin.settings.updates.runningRevision')
    expect(wrapper.text()).toContain('running-sha')
    expect(wrapper.text()).toContain('admin.settings.updates.embeddedUpstreamRevision')
    expect(wrapper.text()).toContain('baseline-sha')
    expect(wrapper.text()).toContain('admin.settings.updates.latestRework')
    expect(wrapper.text()).toContain('1.2.3-rework.4')
    expect(wrapper.text()).toContain('admin.settings.updates.upstreamSyncStatus')
    expect(wrapper.text()).toContain('admin.settings.updates.latestUpstream')
    expect(wrapper.text()).toContain('v1.2.3')
    expect(wrapper.text()).toContain('admin.settings.updates.noteLabels.upstream')
    expect(wrapper.text()).toContain('admin.settings.updates.noteLabels.compatibility')
    expect(wrapper.text()).toContain('<b>safe text</b>')
    expect(wrapper.find('b').exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'ConfirmDialog' }).props('title')).toBe('')
    const prepareButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.prepare'))
    expect(prepareButton!.attributes('disabled')).toBeDefined()
  })

  it('keeps both latest versions unknown when discovery failed without a cache', async () => {
    checkUpdates.mockResolvedValue({ ...updateStatus('update_failed'), latest_upstream: '', latest_rework_version: '' })
    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.findAll('.update-version-value').map(node => node.text())).toEqual(['1.2.3-rework.1', 'common.unknown'])
    expect(wrapper.text()).toContain('v1.2.2')
    expect(wrapper.text()).not.toContain('admin.settings.updates.upstreamSyncCurrent')
    expect(wrapper.text()).not.toContain('admin.settings.updates.upstreamSyncAvailable')
  })

  it('prepares an approved release through the step-up wrapper', async () => {
    checkUpdates.mockResolvedValue(updateStatus('update_ready', 'idle'))
    prepareUpdate.mockResolvedValue({ operation_id: 'prepare-1' })
    const wrapper = mountCard()
    await flushPromises()
    const prepareButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.prepare'))
    await prepareButton!.trigger('click')
    await flushPromises()
    expect(run).toHaveBeenCalled()
    expect(prepareUpdate).toHaveBeenCalledWith('1.2.3-rework.4')
  })

  it('refreshes an accepted operation until the updater is no longer busy', async () => {
    vi.useFakeTimers()
    const preparing = updateStatus('update_ready', 'preparing')
    preparing.updater.busy = true
    checkUpdates
      .mockResolvedValueOnce(updateStatus('update_ready', 'idle'))
      .mockResolvedValueOnce(preparing)
      .mockRejectedValueOnce(new Error('application restarting'))
      .mockResolvedValueOnce(updateStatus('update_ready', 'prepared', '1.2.3-rework.4'))
    prepareUpdate.mockResolvedValue({ operation_id: 'prepare-1' })
    const wrapper = mountCard()

    try {
      await flushPromises()
      const prepareButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.prepare'))
      await prepareButton!.trigger('click')
      await flushPromises()
      expect(checkUpdates).toHaveBeenCalledTimes(2)

      await vi.advanceTimersByTimeAsync(1000)
      await flushPromises()
      expect(checkUpdates).toHaveBeenCalledTimes(3)

      await vi.advanceTimersByTimeAsync(1000)
      await flushPromises()
      expect(checkUpdates).toHaveBeenCalledTimes(4)
      const installButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.install'))
      expect(installButton!.attributes('disabled')).toBeUndefined()
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('passes exact install confirmation through the step-up wrapper', async () => {
    checkUpdates.mockResolvedValue(updateStatus('update_ready', 'prepared', '1.2.3-rework.4'))
    installUpdate.mockResolvedValue({ operation_id: 'install-1' })
    const wrapper = mountCard()
    await flushPromises()
    const installButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.install'))
    await installButton!.trigger('click')
    await wrapper.get('#update-confirmation').setValue('INSTALL 1.2.3-rework.4')
    await wrapper.findAll('button').find(button => button.text() === 'confirm')!.trigger('click')
    await flushPromises()
    expect(run).toHaveBeenCalled()
    expect(installUpdate).toHaveBeenCalledWith('1.2.3-rework.4', 'INSTALL 1.2.3-rework.4')
  })

  it('requires the destructive recovery confirmation through step-up', async () => {
    const consent = `RESTORE PREUPDATE DATABASE 1.2.3-rework.0 USING RESCUE upd-${'1'.repeat(24)} sha256:${'a'.repeat(64)} ACK upd-${'2'.repeat(24)}`
    checkUpdates.mockResolvedValue({ ...updateStatus('update_ready', 'succeeded'), recovery: { source_version: '1.2.3-rework.0', source_schema: 1, current_schema: 2, confirmation: consent, rescue_sha256: 'rescue-1' } })
    recoverUpdate.mockResolvedValue({ operation_id: 'recover-1' })
    const wrapper = mountCard()
    await flushPromises()
    const recoverButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.recover'))
    await recoverButton!.trigger('click')
    await wrapper.get('#update-confirmation').setValue('RESTORE DATABASE AND ROLLBACK 1.2.3-rework.0')
    await wrapper.findAll('button').find(button => button.text() === 'confirm')!.trigger('click')
    await flushPromises()
    expect(recoverUpdate).not.toHaveBeenCalled()
    await wrapper.get('#update-confirmation').setValue(consent)
    await wrapper.findAll('button').find(button => button.text() === 'confirm')!.trigger('click')
    await flushPromises()
    expect(recoverUpdate).toHaveBeenCalledWith('1.2.3-rework.0', consent)
  })

  it('does not offer recovery to an updater older than 1.1.5', async () => {
    checkUpdates.mockResolvedValue(updateStatus('update_ready', 'succeeded', '', '1.1.4'))
    const wrapper = mountCard()
    await flushPromises()
    const recoverButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.recover'))
    expect(recoverButton).toBeUndefined()
  })

  it('prepares recovery without executing it and stops polling while the gateway is down', async () => {
    vi.useFakeTimers()
    checkUpdates.mockResolvedValueOnce(updateStatus('update_ready', 'succeeded')).mockRejectedValue(new Error('gateway stopped'))
    prepareRecovery.mockResolvedValue({ operation_id: 'recovery-1' })
    const wrapper = mountCard()
    try {
      await flushPromises()
      await wrapper.findAll('button').find(button => button.text() === 'admin.settings.updates.prepareRecovery')!.trigger('click')
      await wrapper.get('#update-confirmation').setValue('PREPARE RECOVERY 1.2.3-rework.0')
      await wrapper.findAll('button').find(button => button.text() === 'confirm')!.trigger('click')
      await flushPromises()
      await vi.advanceTimersByTimeAsync(5000)
      await flushPromises()
      expect(prepareRecovery).toHaveBeenCalledWith('1.2.3-rework.0', 'PREPARE RECOVERY 1.2.3-rework.0')
      expect(recoverUpdate).not.toHaveBeenCalled()
      expect(checkUpdates).toHaveBeenCalledTimes(4)
      expect(wrapper.text()).toContain('admin.settings.updates.recoveryHostFollowup')
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('disables image-only rollback for critical state, schema mismatch, or missing recovery metadata', async () => {
    for (const value of [updateStatus('update_failed', 'critical'), updateStatus('update_ready'), { ...updateStatus('update_ready'), recovery: { source_schema: 1, current_schema: 2 } }]) {
      checkUpdates.mockResolvedValue(value)
      const wrapper = mountCard()
      await flushPromises()
      expect(wrapper.findAll('button').find(button => button.text() === 'admin.settings.updates.rollback')!.attributes('disabled')).toBeDefined()
      wrapper.unmount()
    }
  })

  it('keeps operations unavailable when the updater socket is unavailable', async () => {
    checkUpdates.mockResolvedValue(updateStatus('update_ready', 'unavailable', '1.2.3-rework.4'))
    const wrapper = mountCard()
    await flushPromises()
    const prepareButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.prepare'))
    const installButton = wrapper.findAll('button').find(button => button.text().includes('admin.settings.updates.install'))
    expect(prepareButton!.attributes('disabled')).toBeDefined()
    expect(installButton!.attributes('disabled')).toBeDefined()
  })
})
