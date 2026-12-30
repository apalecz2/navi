import { expect, test as base, type Page } from '@playwright/test'
import { spawn } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../..', import.meta.url))
const freePort = () => new Promise<number>((ok) => { const s = createServer().listen(0, '127.0.0.1', () => { const p = (s.address() as any).port; s.close(() => ok(p)) }) })
// A zone where it is about midday now, so "today" means the same all day long.
const h = new Date().getUTCHours() - 12
export const tz = `Etc/GMT${h < 0 ? h : '+' + h}`

export class App {
  constructor(public url: string, public dir: string) {}
  async api<T = any>(method: string, path: string, body?: unknown): Promise<T> {
    const r = await fetch(this.url + '/api/ws' + path, { method, headers: { 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) })
    const text = await r.text()
    if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`)
    return text ? JSON.parse(text) : (undefined as T)
  }
  state = () => this.api('GET', '/state')
  today = async () => (await this.state()).today as string
  make = (type: string, title: string, more: object = {}) => this.api<{ id: string }>('POST', '/objects', { type, title, place: {}, ...more }).then((o) => o.id)
  habit = (title: string, more: object = {}, place: object = {}) => this.make('habit', title, { place, habit: { schedule: { kind: 'fixed', rrule: 'FREQ=DAILY', at: '23:00' }, notify: false, ...more } })
  key = () => readFileSync(join(this.dir, 'access_key'), 'utf8').trim()
}

export const test = base.extend<{ app: App; ready: void }>({
  timezoneId: tz,
  app: async ({}, use, info) => {
    const dir = mkdtempSync(join(tmpdir(), 'navi-e2e-'))
    const port = await freePort()
    let log = ''
    const p = spawn(join(root, 'web/test-results/navi'), { env: { PATH: process.env.PATH, HTTP_ADDR: `127.0.0.1:${port}`, DATA_DIR: dir, CONFIG_DIR: join(root, 'config'), DEFAULT_TZ: tz } })
    p.stdout.on('data', (d) => (log += d)); p.stderr.on('data', (d) => (log += d))
    const url = `http://127.0.0.1:${port}`
    for (let i = 0; ; i++) {
      if (await fetch(url + '/api/ws/state').then((r) => r.ok, () => false)) break
      if (i > 100 || p.exitCode !== null) throw new Error('the server did not start:\n' + log)
      await new Promise((r) => setTimeout(r, 50))
    }
    await use(new App(url, dir))
    p.kill()
    if (info.status !== info.expectedStatus) await info.attach('server log', { body: log })
    if (existsSync(dir)) rmSync(dir, { recursive: true, force: true })
  },
  baseURL: async ({ app }, use) => use(app.url),
  // Most tests start past the welcome page. An error in the page fails any of them.
  ready: [async ({ app, page }, use, info) => {
    if (!info.tags.includes('@first')) await app.api('PATCH', '/settings', { onboarded: true })
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    page.on('console', (m) => { if (m.type() === 'error' && !/ERR_INTERNET_DISCONNECTED|status of 4|dynamically imported module/.test(m.text())) errors.push(m.text()) })
    await use()
    expect(errors, 'errors in the page').toEqual([])
  }, { auto: true }],
})
export { expect }

/** A card on the map. */
export const card = (page: Page, title: string) => page.locator('.react-flow__node').filter({ has: page.locator(`.card[data-title="${title}"]`) })
export async function drag(page: Page, from: { x: number; y: number }, to: { x: number; y: number }) {
  await page.mouse.move(from.x, from.y)
  await page.mouse.down()
  await page.mouse.move((from.x + to.x) / 2, (from.y + to.y) / 2, { steps: 6 })
  await page.mouse.move(to.x, to.y, { steps: 6 })
  await page.waitForTimeout(60)
  await page.mouse.up()
}
export const mid = async (l: ReturnType<Page['locator']>) => { const b = (await l.boundingBox())!; return { x: b.x + b.width / 2, y: b.y + b.height / 2 } }
