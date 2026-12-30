import { card, expect, test } from './app'

test.describe('without the offline copy', () => {
test.use({ serviceWorkers: 'block' })
test('a part that a new version replaced never traps you', async ({ page, app }) => {
  const id = await app.make('note', 'Stretch guide', { body: 'Breathe out.' })
  let gone = true
  await page.route(/assets\/Note-.*\.js/, (r) => (gone ? r.fulfill({ status: 404, body: '' }) : r.continue()))
  await page.goto('/today')
  const loaded = page.waitForEvent('load')
  await page.evaluate((id) => { history.pushState(null, '', '/today?o=' + id); dispatchEvent(new PopStateEvent('popstate')) }, id)
  await loaded // it tried again by itself
  await expect(page.getByRole('alert')).toContainText('did not open')
  await page.getByRole('complementary').getByRole('button', { name: 'Close' }).first().click()
  await expect(page.getByRole('alert')).toHaveCount(0)
  gone = false
  await page.goto('/today?o=' + id)
  await expect(page.locator('.prose')).toContainText('Breathe out.')
})
})

test('an open page says when a newer version is up', async ({ page, app }) => {
  let build = 'one'
  await page.route('**/api/ws/rev', async (r) => r.fulfill({ json: { ...(await app.api('GET', '/rev')), build } }))
  await page.goto('/today')
  await expect(page.getByRole('heading', { name: 'Tasks' })).toBeVisible()
  build = 'two'
  await page.evaluate(() => dispatchEvent(new Event('online')))
  await page.getByRole('button', { name: 'Update' }).click()
  await expect(page.getByRole('button', { name: 'Update' })).toHaveCount(0)
})

test('a group shows everything in it once it is fitted, and can be dragged bigger', async ({ page, app }) => {
  const area = await app.make('area', 'Health', { place: { x: 0, y: 0 } })
  for (let i = 1; i <= 12; i++) await app.make('note', `Page ${i}`, { place: { parent_id: area } })
  await page.goto('/map')
  const c = card(page, 'Health')
  await expect(c).toContainText('and 8 more')
  await c.click()
  await page.getByRole('button', { name: 'Fit to contents' }).click()
  await expect(c).not.toContainText('more')
  await expect(c.locator('.kid')).toHaveCount(12)
  expect(await c.locator('.kids').evaluate((e) => e.scrollHeight - e.clientHeight)).toBeLessThanOrEqual(1)
  const w = (await app.state()).objects.find((o: any) => o.id === area).w
  const grip = (await c.locator('.react-flow__resize-control.handle.bottom.right').boundingBox())!
  await page.mouse.move(grip.x + 3, grip.y + 3)
  await page.mouse.down()
  await page.mouse.move(grip.x + 90, grip.y + 60, { steps: 6 })
  await page.mouse.up()
  await expect.poll(async () => (await app.state()).objects.find((o: any) => o.id === area).w).toBeGreaterThan(w)
  await page.getByRole('button', { name: 'Back to small' }).click()
  await expect(c).toContainText('and 8 more')
})

test('every button says what it does', async ({ page, app }) => {
  await app.api('POST', '/starter')
  const today = await app.today()
  await app.api('POST', '/events', { title: 'Lunch', start: `${today}T12:00`, end: `${today}T13:00` })
  const s = await app.state()
  for (const path of ['/map', '/today', '/habits', '/board', '/calendar', '/time', '/goals', '/review', `/today?o=${s.habits[0].id}`, `/today?o=${s.tasks[0]?.id ?? s.habits[1].id}`]) {
    await page.goto(path)
    await page.waitForTimeout(400)
    // Fine without a tip: tick lists, choices whose words are the whole story, and things named by their own title.
    const bare = await page.evaluate(() => [...document.querySelectorAll<HTMLElement>('button, nav a')].filter((b) => b.offsetParent && !b.closest('[data-tip]') && !b.getAttribute('aria-label') && !b.matches('[role=radio], [role=menuitem], .event, .allday, .hit, .kid, .mev, .link')).map((b) => b.outerHTML.slice(0, 160)))
    expect.soft(bare, path).toEqual([])
  }
  await page.goto('/today')
  await page.getByRole('button', { name: 'Add', exact: true }).hover()
  await expect(page.locator('.tip')).toHaveText('Add a task, habit, note and more (N)')
})
