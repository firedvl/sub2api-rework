// @vitest-environment node
import { describe, expect, it } from 'vitest'
import viteConfig from '../../vite.config'

const config = await viteConfig({ command: 'build', mode: 'production' })
const output = config.build?.rollupOptions?.output
const manualChunks = (Array.isArray(output) ? undefined : output?.manualChunks) as (id: string) => string | undefined

function chunkOf(library: string): string | undefined {
  return manualChunks(`/app/node_modules/.pnpm/${library.replace('/', '+')}@1.0.0/node_modules/${library}/index.js`)
}

describe('vendor chunks', () => {
  it.each(['xlsx', '@airwallex/components-sdk', 'qrcode', 'vue-draggable-plus', 'file-saver'])(
    'leaves %s with the view that imports it',
    (library) => {
      expect(chunkOf(library)).toBeUndefined()
    },
  )

  it.each([
    ['vue', 'vendor-vue'],
    ['@vueuse/core', 'vendor-ui'],
    ['vue-i18n', 'vendor-i18n'],
    ['axios', 'vendor-misc'],
  ])('keeps %s in its own cacheable %s file', (library, chunk) => {
    expect(chunkOf(library)).toBe(chunk)
  })
})
