import type { Page } from '@playwright/test'
import { expect, test } from './app'

const steps = [
  { title: 'Deep squat hold', kind: 'timed', sets: 1, seconds: 2, note: 'Heels down, hold a doorframe if needed.' },
  { title: 'Hip flexor stretch, each side', kind: 'timed', sets: 1, seconds: 4, note: 'Squeeze the back glute.' },
  { title: 'Cat-cow, 10 slow', kind: 'check', note: 'One segment at a time.' },
]
const button = (page: Page, name: string | RegExp) => page.getByRole('dialog').getByRole('button', { name, exact: true })

test('the guide leads through a routine, times each step and ticks it off', async ({ page, app }) => {
  await app.habit('Evening stretch', { steps })
  await page.goto('/today')
  await page.locator('.next').getByRole('button', { name: 'Start' }).click()
  const guide = page.getByRole('dialog', { name: 'Guide: Evening stretch' })
  await expect(guide.getByRole('listitem')).toHaveCount(3)
  await button(page, 'Begin').click()
  await expect(guide.getByText('Get ready')).toBeVisible()
  await expect(guide.getByRole('heading')).toHaveText('Deep squat hold')
  await button(page, 'Go').click()
  await expect(guide.getByText('Hold', { exact: true })).toBeVisible()
  // It moves on by itself and says what is next.
  await expect(guide.getByRole('heading')).toHaveText('Hip flexor stretch, each side')
  await button(page, 'Go').click()
  await expect(guide.getByText('Side 1 of 2')).toBeVisible()
  await expect(guide.getByText('Switch sides')).toBeVisible()
  await button(page, 'Pause').click()
  const at = await guide.getByRole('timer').textContent()
  await page.waitForTimeout(1300)
  await expect(guide.getByRole('timer')).toHaveText(at!)
  await button(page, 'Resume').click()
  await button(page, 'Go').click()
  await expect(guide.getByText('Side 2 of 2')).toBeVisible()
  await expect(guide.getByRole('heading')).toHaveText('Cat-cow, 10 slow')
  await button(page, 'Go').click()
  // No time set, so it waits.
  await expect(guide.getByText('Take your time')).toBeVisible()
  await button(page, 'Done').click()
  await expect(guide.getByRole('heading')).toHaveText('All done')
  await expect.poll(async () => (await app.state()).habits[0].stats.total).toBe(1)
  await button(page, 'Log 1m').click()
  await expect(guide.getByText('1m logged')).toBeVisible()
  await button(page, 'Back to today').click()
  await expect(page).toHaveURL(/today$/)
})

test('a skipped step stays open, and leaving part way keeps what is done', async ({ page, app }) => {
  const id = await app.habit('Morning flow', { steps })
  await page.goto('/workout/' + id)
  await page.getByRole('button', { name: 'Guide me' }).click()
  const guide = page.getByRole('dialog')
  await button(page, 'Begin').click()
  await button(page, 'Go').click()
  await button(page, 'Done').click()
  await expect(guide.getByRole('heading')).toHaveText('Hip flexor stretch, each side')
  await guide.getByRole('button', { name: 'Start this step over, or go back one' }).click()
  await expect(guide.getByRole('heading')).toHaveText('Deep squat hold')
  await page.keyboard.press('Escape')
  await expect(guide).toHaveCount(0)
  await expect(page.getByText('1 of 3 done')).toBeVisible()
  await page.getByRole('button', { name: 'Guide me' }).click()
  await expect(guide.getByRole('listitem')).toHaveCount(2)
  await button(page, 'Begin').click()
  await guide.getByRole('button', { name: 'Skip this step and leave it unticked' }).click()
  await button(page, 'Go').click()
  await button(page, 'Done').click()
  await expect(guide.getByText('Left out: Hip flexor stretch, each side.')).toBeVisible()
  expect((await app.state()).habits[0].stats.total).toBe(0)
  await button(page, 'Count it as done').click()
  await expect.poll(async () => (await app.state()).habits[0].stats.total).toBe(1)
})

test.describe('phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  test('the guide fits', async ({ page, app }) => {
    const id = await app.habit('Evening stretch', { steps: [{ title: "World's greatest stretch, 5 each side", kind: 'timed', sets: 2, seconds: 100, note: 'Lunge, elbow to front instep, rotate that arm up, then straighten the front leg.' }, ...steps] })
    await page.goto(`/workout/${id}?guide=1`)
    await button(page, 'Begin').click()
    await button(page, 'Go').click()
    for (const b of await page.locator('.gacts button').all()) { const r = (await b.boundingBox())!; expect(r.x).toBeGreaterThanOrEqual(0); expect(r.x + r.width).toBeLessThanOrEqual(390); expect(r.y + r.height).toBeLessThanOrEqual(844) }
  })
})
