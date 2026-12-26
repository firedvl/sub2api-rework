import { expect, test } from '@playwright/test'
import { readFile } from 'node:fs/promises'
import { installOperatorApiMock, seedSession } from './fixtures/operatorApi'
import { getOperatorFixtureData } from './fixtures/operatorData'

for (const width of [390, 1280]) {
  test(`usage export retains its first filter snapshot at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    await seedSession(page, 'user')
    await installOperatorApiMock(page, 'user')
    const errors: string[] = []
    page.on('pageerror', error => errors.push(error.message))
    const fixture = getOperatorFixtureData('/api/v1/admin/usage') as { items: Record<string, unknown>[] }
    await page.route('**/api/v1/groups/available*', route => route.fulfill({ json: { code: 0, data: [] } }))
    await page.route('**/api/v1/usage/stats*', route => route.fulfill({ json: { code: 0, data: getOperatorFixtureData('/api/v1/admin/usage/stats') } }))
    await page.route('**/api/v1/usage/dashboard/*', route => route.fulfill({ json: { code: 0, data: { trend: [], groups: [], models: [] } } }))
    const exportQueries: URLSearchParams[] = []
    let release!: () => void
    const held = new Promise<void>(resolve => { release = resolve })
    await page.route(/\/api\/v1\/usage(?:\?.*)?$/, async route => {
      const params = new URL(route.request().url()).searchParams
      if (params.get('page_size') === '100') {
        exportQueries.push(params)
        if (params.get('page') === '1') await held
      }
      const pageSize = Number(params.get('page_size'))
      const current = Number(params.get('page'))
      const start = (current - 1) * pageSize
      const items = Array.from({ length: Math.min(101 - start, pageSize) }, (_, i) => ({
        ...fixture.items[0], id: start + i + 1,
      }))
      await route.fulfill({ json: { code: 0, data: { items, total: 101, pages: Math.ceil(101 / pageSize), page: current, page_size: pageSize } } })
    })
    await page.goto('/usage')
    await expect(page.getByRole('button', { name: 'Export CSV', exact: true })).toBeEnabled()
    await expect(page.getByText(String(fixture.items[0].model), { exact: true }).first()).toBeVisible()
    const downloadPromise = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Export CSV', exact: true }).click()
    await expect.poll(() => exportQueries.length).toBe(1)
    // Type now lives in the toolbar's Filters popover.
    await page.getByTestId('usage-more-filters').click()
    await page.locator('#usage-more-filters label').filter({ has: page.getByText('Type', { exact: true }) }).getByRole('button').first().click()
    await page.getByRole('option', { name: 'Sync', exact: true }).click()
    release()
    const download = await downloadPromise
    expect(exportQueries).toHaveLength(2)
    const initial = Object.fromEntries(exportQueries[0])
    expect(Object.fromEntries(exportQueries[1])).toEqual({ ...initial, page: '2' })
    expect(exportQueries[1].get('request_type')).toBeNull()
    expect(download.suggestedFilename()).toBe(`usage_${initial.start_date}_to_${initial.end_date}.csv`)
    const csv = await readFile(await download.path(), 'utf8')
    expect(csv.trim().split(/\r?\n/)).toHaveLength(102) // header and both pages
    expect(errors).toEqual([])
  })
}
