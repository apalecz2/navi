import { expect, test } from './app'

const long = 'Half-kneeling hip flexor stretch with the back knee on a cushion, squeezing the glute on that side'
const cue = 'Ribs down, tuck the pelvis, and breathe out slowly for the whole hold. Both sides, no bouncing.'

test('a habit opens ready to do, with every word of its steps, and settings behind Edit', async ({ page, app }) => {
  const id = await app.habit('Evening stretch', { notes: 'See https://example.com/stretches', steps: [{ title: long, note: cue, kind: 'check' }, { title: 'Pancake', kind: 'check' }], attrs: { tiny: 'one minute', why: 'So my back stops hurting' } })
  await page.goto('/today')
  await page.locator('[data-habit="Evening stretch"]').getByRole('button', { name: /^Evening stretch/ }).nth(1).click()
  const panel = page.locator('.panel')
  await expect(panel.getByText(long)).toBeVisible()
  await expect(panel.getByText(cue)).toBeVisible()
  await expect(panel.getByRole('link', { name: 'example.com/stretches' })).toBeVisible()
  await expect(panel.getByLabel('How often')).toBeHidden()
  await panel.getByRole('button', { name: /^Pancake, not done/ }).click()
  await expect(panel.getByText('1 of 2')).toBeVisible()
  await panel.getByRole('button', { name: 'Done', exact: true }).click()
  await expect(panel.getByText('Done today')).toBeVisible()

  await panel.getByRole('button', { name: 'Edit' }).click()
  const box = panel.getByRole('textbox', { name: 'Step 1', exact: true })
  await expect(box).toHaveValue(long)
  expect(await box.evaluate((e) => e.scrollHeight <= e.clientHeight + 1), 'the whole step can be read while editing').toBe(true)
  await box.fill('Hip flexors')
  await panel.getByRole('button', { name: 'Save steps' }).click()
  await panel.getByRole('button', { name: 'Finish editing' }).click()
  await expect(panel.locator('.doing')).toContainText('Hip flexors')
  expect((await app.state()).habits.find((h: any) => h.id === id).steps).toHaveLength(2)
})

test('a task opens ready to do, and its list ticks', async ({ page, app }) => {
  const today = await app.today()
  const id = await app.make('task', 'Pack for the trip', { task: { due_on: today, due_time: '17:00', reminders: ['d:0:09:00', 'm:60'], notes: 'Take:\n- [ ] Passport\n- [ ] Charger' } })
  await page.goto('/today?o=' + id)
  const panel = page.locator('.panel')
  await expect(panel).toContainText('Due today at 5:00pm')
  await expect(panel).toContainText('Reminds you that day at 9:00am, 1 hour before')
  await panel.getByRole('checkbox', { name: 'Passport' }).check()
  await expect.poll(async () => (await app.state()).tasks[0].notes).toBe('Take:\n- [x] Passport\n- [ ] Charger')
  await panel.getByRole('button', { name: 'Done', exact: true }).click()
  await expect(panel.getByRole('button', { name: 'Not done after all' })).toBeVisible()
  await expect.poll(async () => (await app.state()).tasks[0].status).toBe('done')
})
