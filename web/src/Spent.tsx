import { Check, Link2, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { sayNow } from './EventPanel'
import { blockParts, catOf, clock, dur, index, paint, wall } from './lib'
import { Finder, isOpen, stopTimer, TypeIcon } from './parts'
import { act, clearOffer, toast, useRange, useS, useStore } from './store'
import type { Instance, Range, State, TimeEntry } from './types'
import { Button, Icon, Segments, useNow } from './ui'

// Saying where time went without having watched the clock.

const iso = (ms: number) => new Date(ms).toISOString()
const drop = (es: TimeEntry[]) => async () => { for (const e of es) await act('DELETE', `/time/${e.id}`) }
const sum = (es: TimeEntry[]) => es.reduce((n, e) => n + (Date.parse(e.ended_at!) - Date.parse(e.started_at)) / 6e4, 0)

/** Whether time was logged from this appearance, or nothing in it is left to log. */
export function eventLogged(e: Instance, time: TimeEntry[]): boolean {
  const key = e.repeats ? e.original_start : ''
  if (time.some((t) => t.event_id === e.event_id && t.event_start === key)) return true
  const a = Date.parse(e.starts_at), b = Date.parse(e.ends_at)
  const had = time.reduce((n, t) => n + Math.max(0, Math.min(b, t.ended_at ? Date.parse(t.ended_at) : Date.now()) - Math.max(a, Date.parse(t.started_at))), 0)
  return b - a - had < 5 * 6e4
}
export async function wentAsPlanned(e: Instance) {
  const got = await act<TimeEntry[]>('POST', `/events/${e.event_id}/log`, { original_start: e.repeats ? e.original_start : '' })
  if (got) toast(`Logged ${dur(sum(got))} as ${e.title}`, { undo: drop(got) })
}

/** What the calendar held today that is over and not logged yet: a tap each, or one for all. */
export function Planned({ r }: { r: Range }) {
  const s = useS()
  const now = useNow()
  const over = r.events.filter((e) => !e.all_day && Date.parse(e.ends_at) <= now && Date.parse(e.ends_at) > Date.parse(e.starts_at) && s.calendars.find((c) => c.id === e.calendar_id)?.visible !== false && !eventLogged(e, r.time))
  if (!over.length) return null
  return (
    <div className="suggest planned"><h3>Went as planned?</h3>
      {over.map((e) => <button key={e.event_id + e.original_start} type="button" className="chip" data-tip={`Log ${clock(wall(e.starts_at, s.tz))} to ${clock(wall(e.ends_at, s.tz))} as ${e.title}`} onClick={() => wentAsPlanned(e)}><Check size={12} />{e.title}</button>)}
      {over.length > 1 && <button type="button" className="chip all" data-tip="Log every one of these at its planned time" onClick={async () => { const got = await act<TimeEntry[]>('POST', `/planned/${r.from}`); if (got) toast(`Logged ${dur(sum(got))} from your calendar`, { undo: drop(got) }) }}>All of it</button>}
    </div>
  )
}

// --- several things in one block ----------------------------------------------

export type Part = { object: string | null; category: string | null; share: number }
const same = (a: Part, b: Part) => a.object === b.object && (!!a.object || a.category === b.category)

/** Tap what you did, in any order, and say roughly how much of the time each took. */
export function Mix({ parts, set, minutes, near }: { parts: Part[]; set: (p: Part[]) => void; minutes: number; near: string[] }) {
  const s = useS()
  const ix = index(s.objects)
  const total = parts.reduce((n, p) => n + p.share, 0)
  const has = (p: Part) => parts.some((x) => same(x, p))
  const add = (object: string | null, category: string | null) => { const p = { object, category, share: 2 }; if (!has(p)) set([...parts, p]) }
  const name = (p: Part) => (p.object ? ix.by.get(p.object)?.title : catOf(s.categories, p.category)?.name) ?? 'Something archived'
  return (
    <div className="mix">
      {parts.length > 0 && <ul>{parts.map((p, i) => (
        <li key={p.object ?? p.category}>
          <span className="mixname">{p.object ? <TypeIcon type={ix.by.get(p.object)?.type ?? 'task'} /> : <i className="dot" style={{ background: paint(catOf(s.categories, p.category)?.color) }} />}{name(p)}</span>
          <Segments label={`How much of it was ${name(p)}`} value={String(p.share)} set={(v) => set(parts.map((x, k) => (k === i ? { ...x, share: +v } : x)))} options={[['1', 'A little'], ['2', 'Some'], ['4', 'Most']]} />
          <small>{parts.length > 1 && minutes > 0 ? `about ${dur(Math.max(5, Math.round((minutes * p.share) / total / 5) * 5))}` : ''}</small>
          <Icon label={`Take out ${name(p)}`} onClick={() => set(parts.filter((_, k) => k !== i))}><X size={14} /></Icon>
        </li>))}</ul>}
      <p className="dim">{parts.length ? 'Tap anything else you did.' : 'Tap everything you did, in any order. You do not need to know when.'}</p>
      <div className="chips">
        {near.filter((id) => ix.by.has(id) && !has({ object: id, category: null, share: 0 })).slice(0, 8).map((id) => <button key={id} type="button" className="chip" data-tip="Add it to this block" onClick={() => add(id, null)}><TypeIcon type={ix.by.get(id)!.type} size={12} />{ix.by.get(id)!.title}</button>)}
        {s.categories.filter((c) => !c.archived && !has({ object: null, category: c.id, share: 0 })).map((c) => <button key={c.id} type="button" className="chip" data-tip="Add this kind of time to the block" onClick={() => add(null, c.id)}><i className="dot" style={{ background: paint(c.color) }} />{c.name}</button>)}
      </div>
      <Finder label="Find something else" types={['task', 'habit', 'project', 'area', 'goal', 'note']} not={parts.map((p) => p.object ?? '')} pick={(o) => add(o.id, null)} />
    </div>
  )
}
/** What was probably done on a day: ticked off, linked to its events, or being worked on. */
export function likely(s: State, r: Range | undefined, date: string): string[] {
  const ids = [
    ...(r?.events ?? []).flatMap((e) => e.done.map((d) => d.id)),
    ...s.tasks.filter((t) => t.completed_at && wall(t.completed_at, s.tz).slice(0, 10) === date).map((t) => t.id),
    ...(r?.habit_days ?? []).filter((d) => d.status === 'completed' && d.date === date).map((d) => d.item_id),
    ...s.tasks.filter((t) => isOpen(t) && (t.status === 'doing' || t.focus_on === date)).map((t) => t.id),
  ]
  return [...new Set(ids)]
}
/** Colours of a block, side by side when it held several things. */
export function paintOf(s: State, e: TimeEntry, to = 'right'): string {
  const parts = blockParts(e)
  const c = (id: string | null) => paint(catOf(s.categories, id)?.color)
  if (parts.length === 1) return c(parts[0].category_id)
  let at = 0
  return `linear-gradient(to ${to}, ${parts.map((p) => { const a = at; at += p.part * 100; return `${c(p.category_id)} ${a}% ${at}%` }).join(', ')})`
}

// --- after a tick ---------------------------------------------------------------

/** After ticking something off, a small bar offers to log the time just before. It goes away by itself. */
export function Offer() {
  const { offer, state } = useStore()
  if (!offer?.items.length || !state) return null
  return <OfferBar key={offer.at} />
}
function OfferBar() {
  const s = useS()
  const offer = useStore().offer!
  const day = wall(offer.at, s.tz).slice(0, 10)
  const r = useRange(day, day)
  const [hold, setHold] = useState(false)
  const [own, setOwn] = useState<string | null>(null)
  useEffect(() => { if (hold || own !== null) return; const t = setTimeout(clearOffer, 20_000); return () => clearTimeout(t) }, [hold, own])
  if (!r) return null
  const ids = offer.items.map((i) => i.id)
  const names = offer.items.length > 2 ? `these ${offer.items.length}` : offer.items.map((i) => i.title).join(' and ')
  const running = s.timer && (s.timer.object_id && ids.includes(s.timer.object_id) ? 'this' : 'other')
  const ends = r.time.map((t) => (t.ended_at ? Date.parse(t.ended_at) : offer.at)).filter((t) => t <= offer.at)
  const covered = r.time.some((t) => Date.parse(t.started_at) < offer.at && (!t.ended_at || Date.parse(t.ended_at) >= offer.at))
  const last = ends.length ? Math.max(...ends) : null
  const free = running || covered ? 0 : last === null ? 24 * 60 : Math.floor((offer.at - last) / 6e4)
  const on = r.events.find((e) => sayNow(e, offer.at).on && !ids.every((id) => e.done.some((d) => d.id === id)))
  const wants = s.settings.offer_time && free >= 5
  if (!wants && !on && running !== 'this') return null
  const est = offer.items.length === 1 ? s.tasks.find((t) => t.id === ids[0])?.estimate_minutes : null
  const quick = [...new Set([5, 15, ...(est ? [est] : [])])].filter((m) => m <= free).sort((a, b) => a - b)
  const log = async (m: number) => {
    m = Math.min(m, free)
    if (!(m > 0)) return
    const e = await act<TimeEntry>('POST', '/time', { started_at: iso(m === free && last ? last : offer.at - m * 6e4), ended_at: iso(offer.at), parts: ids.map((object_id) => ({ object_id, share: 1 })) })
    if (e) { clearOffer(); toast(`Logged ${dur(m)} on ${names}`, { undo: drop([e]) }) }
  }
  return (
    <div className="offer" role="group" aria-label="Log the time" onPointerEnter={() => setHold(true)} onPointerLeave={() => setHold(false)} onFocus={() => setHold(true)} onBlur={() => setHold(false)}>
      <span>{running === 'this' ? <>The timer is still on <b>{names}</b></> : wants ? <>Time spent on <b>{names}</b>?</> : <>Part of <b>{on!.title}</b>?</>}</span>
      <div className="chips">
        {running === 'this' && <button type="button" className="chip" data-tip="Stop the timer and log the time" onClick={() => { clearOffer(); void stopTimer() }}>Stop it</button>}
        {wants && (own === null ? <>
          {quick.map((m) => <button key={m} type="button" className="chip" data-tip={`Log the last ${dur(m)} on it`} onClick={() => log(m)}>{dur(m)}</button>)}
          {last !== null && free <= 240 && !quick.includes(free) && <button type="button" className="chip" data-tip={`Nothing is logged since ${clock(wall(last, s.tz))}`} onClick={() => log(free)}>Since {clock(wall(last, s.tz))}</button>}
          <button type="button" className="chip" data-tip="Type how many minutes" onClick={() => setOwn('')}>Other</button></>
          : <form className="inline" onSubmit={(e) => { e.preventDefault(); void log(+own) }}><input autoFocus type="number" min={1} max={free} value={own} aria-label="Minutes" onChange={(e) => setOwn(e.target.value)} /> min<Button small tip="Log this many minutes" type="submit">Log</Button></form>)}
        {on && <button type="button" className="chip" data-tip={`Link it to ${on.title}, which is on now`} onClick={async () => { for (const object_id of ids) await act('POST', `/events/${on.event_id}/done`, { original_start: on.repeats ? on.original_start : '', object_id, on: true }); clearOffer(); toast(`Linked to ${on.title}`) }}><Link2 size={12} />During {on.title}</button>}
      </div>
      <Icon label="No thanks" onClick={clearOffer}><X size={14} /></Icon>
    </div>
  )
}
