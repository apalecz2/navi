import { useEffect, useSyncExternalStore } from 'react'
import type { DayStatus, Range, State } from './types'

// One store holds what the server last said, plus ticks made since that it has
// not confirmed. Ticks are kept through a reload and sent when there is signal.

export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) { super(message) }
}
export class Offline extends Error {
  constructor() { super('No connection. Try again when you are back online.') }
}

async function raw(method: string, path: string, body?: unknown): Promise<{ data: any; offline: boolean }> {
  let res: Response
  try {
    res = await fetch('/api/ws' + path, {
      method, redirect: 'manual', headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new Offline()
  }
  // Cloudflare Access answers an expired session with a redirect to its sign-in.
  if (res.type === 'opaqueredirect') { location.reload(); throw new Offline() }
  if (res.status === 204) return { data: null, offline: false }
  const data = await res.json().catch(() => null)
  if (!res.ok) throw new ApiError(res.status, data?.error ?? 'error', data?.message ?? `The server answered ${res.status}.`)
  return { data, offline: res.headers.has('X-Navi-Offline') }
}

type Tick = { key: string; path: string; body: any; item?: string; date?: string; status?: DayStatus; task?: string; at: number }
export type Toast = { id: number; text: string; undo?: boolean | (() => unknown); bad?: boolean }

type Store = { offer: { items: { id: string; title: string }[]; at: number } | null; state: State | null; error: string; offline: boolean; queue: Tick[]; toasts: Toast[]; version: number; stale: boolean }
const QUEUE = 'navi.queue'
let store: Store = { offer: null, state: null, error: '', offline: false, queue: JSON.parse(localStorage.getItem(QUEUE) ?? '[]'), toasts: [], version: 0, stale: false }
const subs = new Set<() => void>()
function set(p: Partial<Store>) {
  store = { ...store, ...p, version: store.version + 1 }
  if (p.queue) localStorage.setItem(QUEUE, JSON.stringify(p.queue))
  subs.forEach((f) => f())
}
const subscribe = (f: () => void) => (subs.add(f), () => void subs.delete(f))
export const useStore = () => useSyncExternalStore(subscribe, () => store)
/** The state, for anything rendered after it has loaded. */
export const useS = () => useSyncExternalStore(subscribe, () => store.state!)
export const peek = () => store.state!

let toastId = 0
export function toast(text: string, o: { undo?: Toast['undo']; bad?: boolean } = {}) {
  const t = { id: ++toastId, text, ...o }
  set({ toasts: [...store.toasts.slice(-2), t] })
  setTimeout(() => dismiss(t.id), o.bad ? 8000 : 5000)
}
export const dismiss = (id: number) => set({ toasts: store.toasts.filter((t) => t.id !== id) })

// --- reading -----------------------------------------------------------------

let loading: Promise<void> | null = null
let again = false
export function refresh(): Promise<void> {
  if (loading) { again = true; return loading }
  loading = (async () => {
    do {
      again = false
      try {
        const { data, offline } = await raw('GET', '/state')
        // A slower answer must not replace a newer one.
        if (!store.state || data.rev !== store.state.rev || data.today !== store.state.today || offline !== store.offline) set({ state: data, error: '', offline })
        else if (store.error) set({ error: '' })
      } catch (e: any) {
        set({ offline: e instanceof Offline || store.offline, error: e.message })
      }
    } while (again)
    loading = null
  })()
  return loading
}

type Query = { rev: number; data: any; error: string; busy: boolean; subs: Set<() => void> }
const queries = new Map<string, Query>()
/** Reads a path and reads it again whenever anything changes on the server. */
export function useQuery<T>(path: string | null): { data: T | undefined; error: string } {
  const rev = useStore().state?.rev ?? 0
  let q = path ? queries.get(path) : undefined
  if (path && !q) queries.set(path, (q = { rev: -1, data: undefined, error: '', busy: false, subs: new Set() }))
  useSyncExternalStore((f) => { q?.subs.add(f); return () => void q?.subs.delete(f) }, () => q?.data ?? q?.error)
  useEffect(() => {
    if (!q || !path || q.rev === rev || q.busy) return
    const it = q
    it.busy = true
    raw('GET', path).then(({ data }) => { it.data = data; it.error = '' }, (e) => { it.error = e.message }).finally(() => {
      it.busy = false
      it.rev = rev
      it.subs.forEach((f) => f())
      if (store.state && store.state.rev !== rev) set({}) // changed while reading
    })
  })
  return { data: q?.data, error: q?.error ?? '' }
}

/** What happened on a run of days, with unsent ticks applied. */
export function useRange(from: string, to: string): Range | undefined {
  const { data } = useQuery<Range>(`/range?from=${from}&to=${to}`)
  const { queue } = useStore()
  const mine = queue.filter((t) => t.item && t.date && t.date >= from && t.date <= to)
  if (!data || !mine.length) return data
  const days = [...data.habit_days]
  for (const t of mine) {
    const occ = t.body.occurrence_id
    const i = days.findIndex((d) => (occ ? d.occurrence_id === occ : d.item_id === t.item && d.date === t.date))
    if (i >= 0) days[i] = { ...days[i], status: t.status! }
    else days.push({ occurrence_id: '', item_id: t.item!, starts_at: t.date + 'T12:00:00Z', status: t.status!, date: t.date! })
  }
  return { ...data, habit_days: days }
}

// --- writing -----------------------------------------------------------------

/** Sends a change and refreshes. It says what went wrong itself, and returns undefined then. */
export async function act<T = any>(method: string, path: string, body?: unknown, o: { done?: string; quiet?: boolean; undo?: boolean } = {}): Promise<T | undefined> {
  try {
    const { data } = await raw(method, path, body)
    await refresh()
    if (o.done) toast(o.done, { undo: o.undo })
    return data ?? ({} as T)
  } catch (e: any) {
    if (!o.quiet) toast(e.message, { bad: true })
    return undefined
  }
}
export const call = async <T,>(method: string, path: string, body?: unknown): Promise<T> => (await raw(method, path, body)).data

let sending = false
async function flush() {
  if (sending) return
  sending = true
  try {
    while (store.queue.length) {
      const t = store.queue[0]
      try {
        await raw(t.task ? 'PATCH' : 'POST', t.path, t.body)
      } catch (e: any) {
        if (e instanceof Offline || (e instanceof ApiError && e.status >= 502)) { set({ offline: true }); return }
        toast(e.message, { bad: true })
      }
      await refresh()
      // Refetch first, then drop the overlay, or the tick flickers off and on.
      await settle()
      set({ queue: store.queue.filter((x) => x !== t) })
    }
  } finally { sending = false }
}
const settle = () => new Promise<void>((done) => {
  const until = Date.now() + 1500
  const look = () => ([...queries.values()].some((q) => q.busy || (q.subs.size > 0 && q.rev !== store.state?.rev)) && Date.now() < until ? setTimeout(look, 20) : done())
  setTimeout(look, 20)
})

function enqueue(t: Tick) {
  set({ queue: [...store.queue.filter((x, i) => x.key !== t.key || (sending && i === 0)), t] })
  navigator.vibrate?.(10)
  void flush()
}
/** Records how a habit went. Works with no signal. */
/** Things ticked close together are offered as one stretch of time. */
function ticked(id: string, done: boolean) {
  const title = store.state?.objects.find((o) => o.id === id)?.title
  const before = store.offer && Date.now() - store.offer.at < 20_000 ? store.offer.items.filter((i) => i.id !== id) : []
  if (done && title) set({ offer: { items: [...before, { id, title }], at: Date.now() } })
  else if (store.offer) set({ offer: before.length ? { ...store.offer, items: before } : null })
}
export const clearOffer = () => set({ offer: null })
export function setDay(item: string, date: string, status: DayStatus, occurrence_id = '') {
  enqueue({ key: `h:${item}:${date}:${occurrence_id}`, path: `/habits/${item}/day`, body: { date, status, occurrence_id }, item, date, status, at: Date.now() })
  if (date === store.state?.today) ticked(item, status === 'completed')
}
export function setTask(task: string, status: string) {
  enqueue({ key: 't:' + task, path: `/tasks/${task}`, body: { status }, task, at: Date.now() })
  ticked(task, status === 'done')
}
export const taskStatus = (queue: Tick[], id: string) => queue.findLast((t) => t.task === id)?.body.status as string | undefined

export async function undo(redo = false) {
  try {
    await raw('POST', redo ? '/redo' : '/undo')
    await refresh()
    toast(redo ? 'Redone' : 'Undone')
  } catch (e: any) { toast(e.message, { bad: !(e instanceof ApiError) }) }
}

let build: string | undefined // of the app this page came from
export function start() {
  void refresh().then(flush)
  raw('GET', '/rev').then(({ data }) => { build ??= data.build }, () => {})
  const poll = async () => {
    if (document.hidden) return
    try {
      const { data } = await raw('GET', '/rev')
      build ??= data.build
      if (data.build && data.build !== build && !store.stale) set({ stale: true })
      if (store.offline || data.rev !== store.state?.rev || data.today !== store.state?.today) await refresh()
      void flush()
    } catch (e) {
      if (e instanceof Offline && !store.offline) set({ offline: true })
    }
  }
  setInterval(poll, 10_000)
  document.addEventListener('visibilitychange', poll)
  addEventListener('online', poll)
  addEventListener('offline', () => set({ offline: true }))
}
