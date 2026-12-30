import { addDays, monthYear, weekday } from '../src/lib'
import { expect, test, type App } from './app'

const local = (ms: number, tz: string) => { const f = new Intl.DateTimeFormat('sv-SE', { timeZone: tz, dateStyle: 'short', timeStyle: 'short' }); return f.format(ms).replace(' ', 'T') }
const event = async (app: App, title: string, from: number, to: number, more: object = {}) => { const { tz } = await app.state(); return app.api('POST', '/events', { title, start: local(Date.now() + from * 6e4, tz), end: local(Date.now() + to * 6e4, tz), ...more }) }

test('scroll sideways through the days, and jump back', async ({ page, app }) => {
  const today = await app.today()
  await app.api('POST', '/events', { title: 'Far off', start: `${addDays(today, 24)}T12:00`, end: `${addDays(today, 24)}T13:00` })
  await page.goto('/calendar')
  const grid = page.locator('.calgrid')
  await expect(page.locator('.calhead .now')).toBeInViewport()
  const heading = page.getByRole('heading', { level: 1 })
  const far = page.locator('.event').filter({ hasText: 'Far off' })
  for (let i = 0; i < 12 && !(await far.isVisible() && await far.evaluate((e) => { const r = e.getBoundingClientRect(); return r.left > 0 && r.right < innerWidth })); i++) { await grid.evaluate((e) => e.scrollBy({ left: 400 })); await page.waitForTimeout(80) }
  await expect(far).toBeInViewport({ ratio: 0 })
  await expect(page.locator('.calhead .now')).not.toBeInViewport()
  await page.getByRole('button', { name: 'Today', exact: true }).click()
  await expect(page.locator('.calhead .now')).toBeInViewport()
  await page.getByRole('button', { name: 'Later' }).click()
  await page.getByRole('button', { name: 'Later' }).click()
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(heading).toHaveText(new RegExp(`${monthYear(addDays(today, 21))}|${monthYear(addDays(today, 15))}|${monthYear(addDays(today, 24))}`))
  await expect(page.locator('.calhead').getByText(weekday(today)).first()).toBeAttached()
})

test('short events that touch can both be read', async ({ page, app }) => {
  const today = await app.today()
  await app.api('POST', '/events', { title: 'Standup', start: `${today}T12:00`, end: `${today}T12:15` })
  await app.api('POST', '/events', { title: 'Sync with Sam', start: `${today}T12:30`, end: `${today}T13:00` })
  await page.goto('/calendar')
  for (const name of ['Standup', 'Sync with Sam']) {
    const b = page.locator('.event').filter({ hasText: name }).locator('b')
    expect(await b.evaluate((e) => e.scrollWidth <= e.clientWidth && e.scrollHeight <= e.clientHeight + 2), `${name} is cut off`).toBe(true)
  }
  await page.locator('.event').filter({ hasText: 'Standup' }).hover()
  await expect(page.locator('.tip')).toContainText('12:00pm to 12:15pm')
})

test('an event opens to its details, and takes what was done in it', async ({ page, app }) => {
  const id = await app.make('task', 'Fix the login page', { task: { status: 'done' } })
  await app.make('habit', 'Read', { habit: { schedule: { kind: 'fixed', rrule: 'FREQ=DAILY', at: '23:00' }, notify: false } })
  const job = await event(app, 'Job', -120, 60, { rrule: 'FREQ=DAILY' })
  await page.goto('/today')
  await expect(page.locator('.agenda .current')).toContainText(/Now, (1h|59m|60).*left/)
  await page.locator('.agenda').getByRole('button', { name: /Job/ }).click()
  const panel = page.locator('.panel')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(panel.getByRole('heading', { name: 'Job' })).toBeVisible()
  await expect(panel).toContainText('Every day')
  await panel.locator('.suggest').getByRole('button', { name: 'Fix the login page' }).click()
  await expect(panel.locator('.linkrow')).toContainText('Fix the login page')
  await panel.getByLabel('Link a task or habit').fill('rea')
  await panel.getByRole('button', { name: 'Read', exact: true }).click()
  await panel.getByLabel('Link a task or habit').fill('Rang the bank')
  await panel.getByRole('button', { name: /Add “Rang the bank”/ }).click()
  await expect(panel.locator('.linkrow')).toHaveCount(3)
  await panel.getByRole('button', { name: 'Unlink Read' }).click()
  await expect(panel.locator('.linkrow')).toHaveCount(2)
  const day = await app.today()
  const evs = (await app.api('GET', `/range?from=${day}&to=${addDays(day, 1)}`)).events.filter((e: any) => e.event_id === job.id)
  expect(evs.map((e: any) => e.done.length), 'only this day has them').toEqual([2, 0])
  expect(evs[0].done.map((d: any) => d.id)).toContain(id)
  await panel.getByRole('button', { name: 'Edit' }).click()
  await page.getByRole('dialog', { name: 'Edit event' }).getByLabel('Where').fill('Office')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(panel).toContainText('Office')
})

test('between events, today says how long is free', async ({ page, app }) => {
  await event(app, 'Dentist', 90, 120)
  await page.goto('/today')
  await expect(page.locator('.nowrow')).toContainText('Free for 1h')
})

test.describe('phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  test('swipe from day to day, and read an event', async ({ page, app }) => {
    await event(app, 'Physio', -30, 30)
    await page.goto('/calendar')
    const heading = page.getByRole('heading', { level: 1 })
    const was = await heading.textContent()
    await page.locator('.calgrid').evaluate((e) => e.scrollBy({ left: e.clientWidth - 58 }))
    await expect(heading).not.toHaveText(was!)
    await page.getByRole('button', { name: 'Today', exact: true }).tap()
    await expect(heading).toHaveText(was!)
    await page.locator('.event').filter({ hasText: 'Physio' }).tap()
    await expect(page.locator('.panel')).toContainText('left')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  })
})

test('days move only on a clear swipe across, and come to rest on a whole one', async ({ page }) => {
  await page.goto('/calendar?cal=week')
  const grid = page.locator('.calgrid')
  const at = () => grid.evaluate((e) => ({ x: e.scrollLeft, y: e.scrollTop, col: parseFloat(getComputedStyle(e).getPropertyValue('--col')) }))
  await expect.poll(async () => (await at()).x).toBeGreaterThan(0)
  const box = (await grid.boundingBox())!
  await page.mouse.move(box.x + 400, box.y + 300)
  const push = async (dx: number, dy: number, n: number) => { for (let i = 0; i < n; i++) await page.mouse.wheel(dx, dy) }
  const was = await at()
  // Down the hours with the drift a hand has, then a slip sideways.
  await push(6, 14, 10)
  await page.waitForTimeout(300)
  await push(3, 1, 4)
  await page.waitForTimeout(700)
  let now = await at()
  expect(now.x).toBe(was.x)
  expect(now.y).toBeGreaterThan(was.y + 100)
  // Meant: a slow, short swipe stays with the hand, then lands on the next day.
  await push(4, 0, Math.ceil((was.col * 0.2) / 4))
  expect((await at()).x - was.x).toBeGreaterThan(was.col * 0.12)
  await expect.poll(async () => Math.abs((await at()).x - was.x - was.col)).toBeLessThan(2)
  await page.waitForTimeout(700)
  now = await at()
  expect(Math.abs(now.x - was.x - was.col)).toBeLessThan(2)
  // And straight back out of it, even while still scrolling down.
  await push(0, 12, 6)
  await push(-12, 1, Math.ceil((was.col * 0.3) / 12) + 3)
  await expect.poll(async () => Math.abs((await at()).x - was.x)).toBeLessThan(2)
})
