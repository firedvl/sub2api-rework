import { afterEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'

import enSettings from '../locales/en/admin/settings'
import zhSettings from '../locales/zh/admin/settings'

function keys(value: object, prefix = ''): string[] {
  return Object.entries(value).flatMap(([key, child]) =>
    typeof child === 'string' ? [prefix + key] : keys(child, `${prefix}${key}.`)
  )
}

describe('settings messages', () => {
  afterEach(() => vi.restoreAllMocks())

  // vue-i18n prints a warning in the browser console for each of them.
  it.each([
    ['en', enSettings],
    ['zh', zhSettings]
  ])('%s has none that vue-i18n takes for HTML', (locale, messages) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined)
    const { t } = createI18n({ legacy: false, locale, messages: { [locale]: messages } }).global
    const reported = keys(messages.settings, 'settings.').filter((key) => {
      warn.mockClear()
      t(key)
      return warn.mock.calls.some(([text]) => String(text).includes('Detected HTML'))
    })
    expect(reported).toEqual([])
  })
})
