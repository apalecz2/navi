import AxeBuilder from '@axe-core/playwright'
import { devices } from '@playwright/test'
import { expect, test } from './app'

const { defaultBrowserType: _, ...phone } = devices['iPhone 14']
const pages = ['/map', '/today', '/habits', '/board', '/calendar', '/calendar?cal=month', '/time', '/goals', '/review', '/settings', '/today?add=habit', '/today?timer=1', '/calendar?ev=new']

for (const scheme of ['light', 'dark'] as const) {
  test(`every page can be read and used without a mouse, ${scheme}`, async ({ page, app }) => {
    test.setTimeout(90_000)
    await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' })
    await app.api('POST', '/starter')
    const id = (await app.state()).habits[0].id
    await app.make('task', 'Late one', { task: { due_on: '2026-01-02', priority: 3 } })
    for (const p of [...pages, '/map?o=' + id, '/workout/' + id]) {
      await page.goto(p)
      await page.locator('main .page, main .map').first().waitFor()
      await page.waitForTimeout(150)
      const { violations } = await new AxeBuilder({ page: page as any }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa']).analyze()
      expect.soft(violations.map((v) => `${p} ${v.id}: ${v.nodes.slice(0, 3).map((n) => n.target + ' ' + (n.any[0]?.message ?? '')).join(' | ')}`)).toEqual([])
    }
  })
}

test.describe('phone', () => {
  test.use(phone)
  test('opens on today, and one thumb is enough', async ({ page, app }) => {
    await app.habit('Read')
    await page.goto('/')
    await expect(page).toHaveURL(/\/today$/)
    await page.getByRole('region', { name: 'Next up' }).getByRole('button', { name: 'Done' }).tap()
    await expect(page.getByText('1 of 1 done')).toBeVisible()
    await page.getByRole('button', { name: 'More', exact: true }).tap()
    await page.getByRole('menuitem', { name: 'Review' }).tap()
    await expect(page.getByRole('heading', { name: 'Review' })).toBeVisible()
  })
  test('go into an area with one tap', async ({ page, app }) => {
    const id = await app.make('area', 'Garden', { place: { x: 0, y: 200 } })
    await page.goto('/map')
    await page.locator('.card[data-title="Garden"]').tap()
    await expect(page).toHaveURL('/map/' + id)
  })
  test('nothing runs off the side', async ({ page, app }) => {
    await app.api('POST', '/starter')
    for (const p of pages) {
      await page.goto(p)
      await page.locator('main .page, main .map').first().waitFor()
      await page.waitForTimeout(100)
      expect.soft(await page.evaluate(() => Math.max(document.documentElement.scrollWidth - innerWidth, ...[...document.querySelectorAll('main, dialog')].map((e) => e.scrollWidth - e.clientWidth))), p).toBeLessThanOrEqual(0)
    }
  })
})
