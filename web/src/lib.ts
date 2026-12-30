import type { Category, Obj, State, TimeEntry } from './types'

// --- dates -------------------------------------------------------------------
// Dates are 'YYYY-MM-DD' and wall-clock times 'YYYY-MM-DDTHH:MM', both in the
// workspace's own zone, which need not be the browser's. Only wall() and
// toUTC() cross between that and the server's UTC stamps.

const fmts = new Map<string, Intl.DateTimeFormat>()
function fmt(tz: string) {
  let f = fmts.get(tz)
  if (!f) {
    f = new Intl.DateTimeFormat('en-CA', { timeZone: tz, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
    fmts.set(tz, f)
  }
  return f
}
export function wall(utc: string | number, tz: string): string {
  const p: Record<string, string> = {}
  for (const x of fmt(tz).formatToParts(new Date(utc))) p[x.type] = x.value
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`
}
export function toUTC(w: string, tz: string): number {
  const guess = Date.parse(w + ':00Z')
  let t = guess
  // Twice, because the first guess can sit on the other side of a clock change.
  for (let i = 0; i < 2; i++) t = guess - (Date.parse(wall(t, tz) + ':00Z') - t)
  return t
}
export const addDays = (d: string, n: number) => new Date(Date.parse(d + 'T00:00Z') + n * 864e5).toISOString().slice(0, 10)
export const daysBetween = (a: string, b: string) => Math.round((Date.parse(b + 'T00:00Z') - Date.parse(a + 'T00:00Z')) / 864e5)
export const dow = (d: string) => new Date(d + 'T00:00Z').getUTCDay()
export const weekOf = (d: string, start: number) => addDays(d, -((dow(d) - start + 7) % 7))
export const range = (from: string, n: number) => Array.from({ length: n }, (_, i) => addDays(from, i))
export const mins = (hhmm: string) => +hhmm.slice(0, 2) * 60 + +hhmm.slice(3, 5)
export const hhmm = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(Math.round(m) % 60).padStart(2, '0')}`

const day = (o: Intl.DateTimeFormatOptions) => {
  const f = new Intl.DateTimeFormat(undefined, { ...o, timeZone: 'UTC' })
  return (d: string) => f.format(new Date(d + 'T00:00Z'))
}
export const longDay = day({ weekday: 'long', month: 'long', day: 'numeric' })
export const shortDay = day({ weekday: 'short', month: 'short', day: 'numeric' })
export const monthDay = day({ month: 'short', day: 'numeric' })
export const monthYear = day({ month: 'long', year: 'numeric' })
export const monthShort = day({ month: 'short' })
export const weekday = day({ weekday: 'short' })
export const weekdayLetter = day({ weekday: 'narrow' })

/** A time of day the way it is shown everywhere, here and in messages: 8:00am. */
export const clock = (t: string) => { const [h, m] = t.slice(-5).split(':'); return `${+h % 12 || 12}:${m}${+h < 12 ? 'am' : 'pm'}` }
/** The same without the minutes when there are none, for tight places: 8am. */
export const clockShort = (t: string) => clock(t).replace(':00', '')

export function relDay(d: string, today: string): string {
  const n = daysBetween(today, d)
  if (n === 0) return 'Today'
  if (n === 1) return 'Tomorrow'
  if (n === -1) return 'Yesterday'
  if (n > 1 && n < 7) return weekday(d)
  return monthDay(d)
}
/** relDay for the middle of a sentence: names of days and months keep their capital. */
export const relDayIn = (d: string, today: string) => relDay(d, today).replace(/^(Today|Tomorrow|Yesterday)$/, (w) => w.toLowerCase())
export function dur(m: number): string {
  m = Math.round(m)
  if (m < 60) return `${m}m`
  return m % 60 ? `${Math.floor(m / 60)}h ${m % 60}m` : `${m / 60}h`
}
/** An estimate, said like one: to the nearest five minutes. */
export const about = (m: number) => `about ${dur(Math.max(5, Math.round(m / 5) * 5))}`
export const plural = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`

/** The owner's clock right now, as a date and a time. */
export const nowIn = (tz: string) => { const w = wall(Date.now(), tz); return [w.slice(0, 10), w.slice(11)] as const }

/** The workspace day an instant belongs to: 1 am still counts as last night. */
export const logicalDay = (utc: string, s: State) => wall(Date.parse(utc) - s.settings.day_start_hour * 36e5, s.tz).slice(0, 10)
/** What a block held, with the fraction of it each thing took. */
export function blockParts(e: TimeEntry) {
  const n = e.parts.reduce((a, p) => a + p.share, 0)
  return e.parts.length ? e.parts.map((p) => ({ ...p, part: p.share / n })) : [{ object_id: e.object_id, category_id: e.category_id, title: e.title, share: 1, part: 1 }]
}
/** Minutes of a block that went on one thing. */
export const minutesOn = (e: TimeEntry, id: string) => entryMinutes(e) * blockParts(e).reduce((n, p) => n + (p.object_id === id ? p.part : 0), 0)
export const entryMinutes = (e: TimeEntry, now = Date.now()) => Math.max(0, ((e.ended_at ? Date.parse(e.ended_at) : now) - Date.parse(e.started_at)) / 6e4)

// --- colour ------------------------------------------------------------------
// Stored colours are the light-mode hex. Known ones render through a variable,
// so dark mode gets the step chosen for a dark surface.
export const SWATCHES: [string, string][] = [
  ['Blue', '#257de0'], ['Orange', '#f47230'], ['Teal', '#00b894'], ['Yellow', '#f2a600'],
  ['Pink', '#ee7fac'], ['Green', '#008a17'], ['Violet', '#6a4ce2'], ['Red', '#ec4647'], ['Grey', '#8a94a6'],
]
export const paint = (hex: string | null | undefined): string => {
  const i = SWATCHES.findIndex(([, h]) => h === hex?.toLowerCase())
  return i < 0 ? hex || 'var(--c8)' : `var(--c${i})`
}

// --- tree --------------------------------------------------------------------
export type Index = { by: Map<string, Obj>; kids: Map<string | null, Obj[]> }
const cache = new WeakMap<Obj[], Index>()
export function index(objs: Obj[]): Index {
  let ix = cache.get(objs)
  if (!ix) {
    ix = { by: new Map(), kids: new Map() }
    for (const o of objs) {
      ix.by.set(o.id, o)
      const k = ix.kids.get(o.parent_id)
      if (k) k.push(o)
      else ix.kids.set(o.parent_id, [o])
    }
    cache.set(objs, ix)
  }
  return ix
}
export function pathOf(ix: Index, id: string | null): Obj[] {
  const out: Obj[] = []
  for (let o = id ? ix.by.get(id) : undefined; o && out.length < 40; o = o.parent_id ? ix.by.get(o.parent_id) : undefined) out.unshift(o)
  return out
}
/** Ids inside a container, or null for everything when there is no scope. */
export function within(ix: Index, scope: string | null | undefined): Set<string> | null {
  if (!scope) return null
  const out = new Set([scope])
  const walk = (id: string) => ix.kids.get(id)?.forEach((k) => { if (!out.has(k.id)) { out.add(k.id); walk(k.id) } })
  walk(scope)
  return out
}
export const isContainer = (t: string) => t === 'area' || t === 'project'
export const containers = (ix: Index): { o: Obj; label: string }[] =>
  [...ix.by.values()].filter((o) => isContainer(o.type)).map((o) => ({ o, label: pathOf(ix, o.id).map((p) => p.title).join(' / ') })).sort((a, b) => a.label.localeCompare(b.label))
/** The nearest colour up the tree, so a habit looks like the area it is in. */
export function colorOf(ix: Index, id: string | null | undefined): string {
  for (let o = id ? ix.by.get(id) : undefined, n = 0; o && n < 40; o = o.parent_id ? ix.by.get(o.parent_id) : undefined, n++) if (o.color) return paint(o.color)
  return 'var(--c8)'
}
export const catOf = (cats: Category[], id: string | null) => cats.find((c) => c.id === id)

// --- weights -----------------------------------------------------------------
export const toUnit = (kg: number | null | undefined, u: 'kg' | 'lb') => (kg == null ? null : Math.round((u === 'lb' ? kg * 2.2046226 : kg) * 10) / 10)
export const fromUnit = (v: number | null, u: 'kg' | 'lb') => (v == null ? null : u === 'lb' ? v / 2.2046226 : v)
