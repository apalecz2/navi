import { createHash, randomBytes } from 'node:crypto'
import { expect, test, type App } from './app'

/** Speaks MCP the way Claude does. */
async function tool(app: App, token: string, name: string, args: object) {
  const r = await fetch(app.url + '/mcp', { method: 'POST', headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream' }, body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name, arguments: args } }) })
  const text = await r.text()
  expect(r.status, text).toBe(200)
  expect(text).not.toContain('"isError":true')
  return text
}

test('what Claude adds shows up in the open page, and says so', async ({ page, app }) => {
  await page.goto('/today')
  await expect(page.getByRole('heading', { name: 'Tasks' })).toBeVisible()
  await tool(app, app.key(), 'create_task', { title: 'Book the dentist', due_on: await app.today() })
  await expect(page.locator('.row.task').filter({ hasText: 'Book the dentist' })).toBeVisible({ timeout: 13_000 })
  await page.locator('.row.task').getByText('Book the dentist').click()
  await page.getByText('History').click()
  await expect(page.getByText('Created by Claude')).toBeVisible()
})

test('connect from claude.ai: sign in with the key, get a token, use it', async ({ page, app }) => {
  const back = app.url + '/today'
  const meta = await (await fetch(app.url + '/.well-known/oauth-authorization-server')).json()
  const { client_id } = await (await fetch(meta.registration_endpoint, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ client_name: 'Claude', redirect_uris: [back] }) })).json()
  const verifier = randomBytes(32).toString('base64url')
  const q = new URLSearchParams({ response_type: 'code', client_id, redirect_uri: back, state: 'abc', code_challenge: createHash('sha256').update(verifier).digest('base64url'), code_challenge_method: 'S256' })
  await page.goto(meta.authorization_endpoint + '?' + q)
  const field = page.locator('input[type=password]')
  await field.fill('wrong')
  await field.press('Enter')
  await expect(page.locator('input[type=password]')).toBeVisible()
  await page.locator('input[type=password]').fill(app.key())
  await page.locator('input[type=password]').press('Enter')
  await page.waitForURL(/today\?.*code=/)
  const code = new URL(page.url()).searchParams.get('code')!
  const tok = await (await fetch(meta.token_endpoint, { method: 'POST', body: new URLSearchParams({ grant_type: 'authorization_code', code, client_id, redirect_uri: back, code_verifier: verifier }) })).json()
  expect(await tool(app, tok.access_token, 'create_task', { title: 'From Claude' })).toContain('From Claude')
  expect((await app.state()).tasks[0].title).toBe('From Claude')
})
