import { expect, test } from '@playwright/test'
import { installOperatorApiMock, seedSession } from './fixtures/operatorApi'
import { operatorFixtureUser } from './fixtures/operatorData'

test('a replaced session stops the old Accounts tab without logging out the new tab', async ({ page, context }) => {
  const peer = await context.newPage()
  await peer.route('**/session-fixture', route => route.fulfill({ contentType: 'text/html', body: '<title>Fixture</title>' }))
  await peer.goto('/session-fixture')
  const signIn = async (role: 'admin' | 'user', sid: string, version: number) => {
    return peer.evaluate(({ user, sid, version }) => {
      const token = 'fixture.' + btoa(JSON.stringify({ sid })) + '.' + version
      localStorage.setItem('auth_user', JSON.stringify(user))
      localStorage.setItem('auth_token', token)
      return token
    }, { user: operatorFixtureUser(role), sid, version })
  }
  await signIn('admin', 'first', 1)
  await installOperatorApiMock(page)
  await page.clock.install()
  await page.goto('/admin/accounts')
  const actions = page.getByRole('button', { name: 'More Actions' })
  await expect(actions).toBeVisible()

  await signIn('admin', 'first', 2)
  await page.clock.fastForward(61_000)
  await expect(actions).toBeVisible()
  const unexpected: string[] = []
  page.on('request', req => {
    const path = new URL(req.url()).pathname
    if (path.startsWith('/api/v1/admin/') || path === '/api/v1/auth/logout') unexpected.push(path)
  })
  const token = await signIn('user', 'second', 1)
  await expect(page).toHaveURL(url => url.pathname === '/login' && url.searchParams.get('redirect') === '/admin/accounts')
  await expect(actions).toHaveCount(0)
  await page.clock.fastForward(65_000)
  expect(unexpected).toEqual([])
  expect(await peer.evaluate(() => localStorage.getItem('auth_user'))).toBe(JSON.stringify(operatorFixtureUser('user')))
  expect(await peer.evaluate(() => localStorage.getItem('auth_token'))).toBe(token)
})

test('signing out through the user menu leaves the protected page and clears this session', async ({ page }) => {
  await seedSession(page)
  await installOperatorApiMock(page)
  await page.goto('/admin/accounts')
  await page.getByRole('button', { name: 'User menu' }).click()
  await page.locator('#app-user-menu').getByRole('button', { name: /log ?out/i }).click()
  await expect(page).toHaveURL('/login')
  await expect(page.getByRole('button', { name: 'More Actions' })).toHaveCount(0)
  expect(await page.evaluate(() => localStorage.getItem('auth_token'))).toBeNull()
  expect(await page.evaluate(() => localStorage.getItem('auth_user'))).toBeNull()
})

for (const view of ['accounts', 'settings']) {
  test(`a profile refresh closes ${view} when an administrator becomes a regular user`, async ({ page }) => {
    await seedSession(page)
    await installOperatorApiMock(page)
    await page.clock.install()
    const writes: string[] = []
    page.on('request', request => {
      const path = new URL(request.url()).pathname
      if (request.method() !== 'GET' && path === '/api/v1/admin/settings') writes.push(path)
    })
    await page.goto('/admin/' + view)
    const control = view === 'settings'
      ? page.getByTestId('settings-site-name')
      : page.getByRole('button', { name: 'More Actions' })
    await expect(control).toBeVisible()
    if (view === 'settings') await control.fill('Unsaved site name')
    const token = await page.evaluate(() => localStorage.getItem('auth_token'))
    const user = { ...operatorFixtureUser('admin'), role: 'user' }
    await page.route('**/api/v1/auth/me*', route => route.fulfill({ json: { code: 0, data: user } }))
    await page.clock.fastForward(61_000)
    await expect(page).toHaveURL('/dashboard')
    await expect(control).toHaveCount(0)
    expect(await page.evaluate(() => localStorage.getItem('auth_token'))).toBe(token)
    expect(writes).toEqual([])
  })
}
