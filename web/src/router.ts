import { useSyncExternalStore } from 'react'

// The address holds where you are and what is open, so back works, and a link
// in a message lands on the right thing.
const subs = new Set<() => void>()
const fire = () => { snap = read(); subs.forEach((f) => f()) }
export type Loc = { path: string; q: URLSearchParams }
const read = (): Loc => ({ path: location.pathname, q: new URLSearchParams(location.search) })
let snap = read()
addEventListener('popstate', fire)

export function go(to: string, replace = false) {
  if (to === location.pathname + location.search) return
  history[replace ? 'replaceState' : 'pushState'](null, '', to)
  fire()
}
/** Changes part of the address and keeps the rest. */
export function setQ(p: Record<string, string | null>, replace = false) {
  const q = new URLSearchParams(location.search)
  for (const [k, v] of Object.entries(p)) v == null || v === '' ? q.delete(k) : q.set(k, v)
  const s = q.toString()
  go(location.pathname + (s ? '?' + s : ''), replace)
}
export const useLoc = () => useSyncExternalStore((f) => (subs.add(f), () => void subs.delete(f)), () => snap)
/** Opens something's details. day is for a habit looked at on another day. */
export const open = (id: string | null, day: string | null = null) => setQ({ o: id, ev: null, orig: null, edit: null, day })
/** Opens one appearance of an event. */
export const openEvent = (e: { event_id: string; original_start: string }) => setQ({ ev: e.event_id, orig: e.original_start, o: null, day: null, edit: null })
