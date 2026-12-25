// @vitest-environment node
import { existsSync, readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const stylesheet = resolve(dirname(fileURLToPath(import.meta.url)), '../style.css')

describe('bundled fonts', () => {
  it('go through the build, which gives them a cacheable hashed name', () => {
    const urls = [...readFileSync(stylesheet, 'utf8').matchAll(/url\("([^"]+\.woff2)"\)/g)].map(([, url]) => url)

    expect(urls).not.toHaveLength(0)
    for (const url of urls) {
      // An absolute path points into public/, which the server sends without cache headers.
      expect(url).toMatch(/^\.\//)
      expect(existsSync(resolve(dirname(stylesheet), url))).toBe(true)
    }
  })
})
