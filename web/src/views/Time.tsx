import { ChevronLeft, ChevronRight, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { about, addDays, blockParts, clock, clockShort, dur, entryMinutes, index, logicalDay, monthDay, paint, pathOf, plural, range, shortDay, toUTC, wall, weekday, weekOf, within } from '../lib'
import { entryName, isOpen, stopTimer, TypeIcon } from '../parts'
import { setQ, useLoc } from '../router'
import { act, useQuery, useRange, useS } from '../store'
import type { Category, Instance, Review, State, TimeEntry } from '../types'
import { Button, Dialog, Empty, Field, Icon, Segments, useNow } from '../ui'
import { Mix, likely, paintOf, type Part } from '../Spent'
import { Moment } from '../when'

const bounds = (date: string, s: State) => {
  const h = String(s.settings.day_start_hour).padStart(2, '0')
  return [toUTC(`${date}T${h}:00`, s.tz), toUTC(`${addDays(date, 1)}T${h}:00`, s.tz)]
}
/** A block in words. A mixed one gives each thing its share, as the estimate it is. */
const say = (s: State, e: TimeEntry, m: number) => (e.parts.length ? blockParts(e).map((p) => `${p.title ?? s.categories.find((c) => c.id === p.category_id)?.name}: ${about(m * p.part)}`).join('\n') : dur(m))

/** One day as a bar from day start to day start. Press an empty stretch to fill it in. */
export function DayStrip({ date, entries, label }: { date: string; entries: TimeEntry[]; label?: string }) {
  const s = useS()
  const now = useNow()
  const [a, b] = bounds(date, s)
  const items = entries.map((e) => ({ e, x: Math.max(a, Date.parse(e.started_at)), y: Math.min(b, e.ended_at ? Date.parse(e.ended_at) : now) })).filter((i) => i.y > i.x).sort((p, q) => p.x - q.x)
  const pct = (t: number) => ((t - a) / (b - a)) * 100
  const gaps: [number, number][] = []
  let at = a
  for (const i of items) { if (i.x - at >= 15 * 6e4) gaps.push([at, i.x]); at = Math.max(at, i.y) }
  const end = Math.min(b, now)
  if (end - at >= 15 * 6e4) gaps.push([at, end])
  const first = items[0]?.x
  const logged = items.reduce((n, i) => n + (i.y - i.x), 0) / 6e4
  return (
    <div className="strip">
      {label !== undefined && <span className="strip-label">{label}</span>}
      <div className="strip-bar">
        {[6, 12, 18, 24].map((h) => <i key={h} className="tickline" style={{ left: ((h - s.settings.day_start_hour) / 24) * 100 + '%' }} />)}
        {gaps.map(([x, y]) => (
          <button key={x} type="button" className="gap" style={{ left: pct(x) + '%', width: pct(y) - pct(x) + '%' }} data-tip={`Add what you did, ${clock(wall(x, s.tz))} to ${clock(wall(y, s.tz))}`}
            aria-label={`Fill ${clock(wall(x, s.tz))} to ${clock(wall(y, s.tz))}`} onClick={() => setQ({ time: 'new', mix: '1', a: wall(first && x < first ? Math.max(x, y - 36e5) : x, s.tz), b: wall(y, s.tz) })} />
        ))}
        {items.map(({ e, x, y }) => (
          <button key={e.id} type="button" className={'block' + (e.ended_at ? '' : ' live')} style={{ left: pct(x) + '%', width: `max(3px, calc(${pct(y) - pct(x)}% - 1px))`, background: paintOf(s, e) }}
            data-tip={`${entryName(s, e)}, ${clock(wall(x, s.tz))} to ${e.ended_at ? clock(wall(y, s.tz)) : 'now'}\n${say(s, e, (y - x) / 6e4)}`} aria-label={`${entryName(s, e)}, ${dur((y - x) / 6e4)}`} onClick={() => setQ({ time: e.id, on: date })} />
        ))}
        {now > a && now < b && <i className="nowline" style={{ left: pct(now) + '%' }} />}
      </div>
      {label === undefined ? <div className="strip-axis">{[6, 12, 18].map((h) => <span key={h} style={{ left: ((h - s.settings.day_start_hour) / 24) * 100 + '%' }}>{clockShort(`${String(h).padStart(2, '0')}:00`)}</span>)}</div>
        : <span className="strip-sum">{logged ? dur(logged) : '–'}</span>}
      {label === undefined && <p className="dim">{logged ? `${dur(logged)} logged` : 'Nothing logged yet'}</p>}
    </div>
  )
}

export function TimeBars({ from, to, wide }: { from: string; to: string; wide?: boolean }) {
  const { data } = useQuery<Review>(`/review?from=${from}&to=${to}`)
  if (!data) return <div className="skeleton" />
  const rows = data.time.filter((t) => t.minutes || (wide && t.previous)).sort((a, b) => b.minutes - a.minutes)
  if (!rows.length) return <Empty>No time logged in this stretch. Start a timer, or press an empty part of a day to fill it in.</Empty>
  const top = Math.max(...rows.map((r) => Math.max(r.minutes, wide ? r.previous : 0)))
  return (
    <table className="bars"><tbody>
      {rows.map((r) => {
        const d = r.minutes - r.previous
        return (
          <tr key={r.category_id || r.name} data-tip={`${r.name}: ${dur(r.minutes)}, ${dur(r.previous)} the time before`}>
            <th scope="row">{r.name}</th>
            <td className="bar"><i style={{ width: (r.minutes / top) * 100 + '%', background: paint(r.color) }} />{wide && r.previous > 0 && <u style={{ left: `calc(${(r.previous / top) * 100}% - 1px)` }} />}</td>
            <td className="v">{dur(r.minutes)}</td>
            {wide && <td className="v dim">{r.previous ? `${d >= 0 ? '+' : '−'}${dur(Math.abs(d))}` : ''}</td>}
          </tr>
        )
      })}
    </tbody></table>
  )
}

export function TimePage() {
  const s = useS()
  const { q } = useLoc()
  const from = weekOf(q.get('week') ?? s.today, s.settings.week_start)
  const to = addDays(from, 6)
  const r = useRange(from, to)
  const days = range(from, 7)
  const go = (n: number) => { const w = addDays(from, n * 7); setQ({ week: w === weekOf(s.today, s.settings.week_start) ? null : w }) }
  const logged = (r?.time ?? []).reduce((n, e) => n + entryMinutes(e), 0)
  const some = new Set((r?.time ?? []).map((e) => logicalDay(e.started_at, s))).size
  const list = [...(r?.time ?? [])].sort((a, b) => b.started_at.localeCompare(a.started_at))
  return (
    <div className="page">
      <header className="pagehead"><div><h1>Time</h1><p>{monthDay(from)} to {monthDay(to)}</p></div>
        <div className="daynav"><Button tip="Add time you already spent" kind="main" onClick={() => setQ({ time: 'new' })}><Plus size={16} />Log time</Button><Icon label="Week before" onClick={() => go(-1)}><ChevronLeft size={18} /></Icon><Icon label="Week after" onClick={() => go(1)}><ChevronRight size={18} /></Icon></div></header>
      <div className="stats">
        <div><small>Logged</small><b>{dur(logged)}</b></div>
        <div><small>Days with something logged</small><b>{some}</b></div>
      </div>
      <section><h2>Days</h2>{r ? days.map((d) => <DayStrip key={d} date={d} label={`${weekday(d)} ${+d.slice(8)}`} entries={r.time.filter((e) => logicalDay(e.started_at, s) === d || (e.ended_at && logicalDay(e.ended_at, s) === d))} />) : <div className="skeleton" />}
        <div className="strip axis-only"><span className="strip-label" /><div className="strip-axis">{[6, 12, 18].map((h) => <span key={h} style={{ left: ((h - s.settings.day_start_hour) / 24) * 100 + '%' }}>{clockShort(`${String(h).padStart(2, '0')}:00`)}</span>)}</div><span className="strip-sum" /></div>
      </section>
      <div className="cols">
        <section className="col"><h2>By category</h2><p className="dim">The line marks the week before, up to the same day.</p><TimeBars from={from} to={to} wide /></section>
        <section className="col"><h2>Entries</h2>
          {list.length === 0 && <p className="dim">{plural(0, 'entry', 'entries')} this week.</p>}
          <ul className="entries">{list.map((e) => (
            <li key={e.id}><i className="dot" style={{ background: paintOf(s, e) }} /><button type="button" className="plain" onClick={() => setQ({ time: e.id, on: logicalDay(e.started_at, s) })}><b>{entryName(s, e)}</b>
              <small>{shortDay(wall(e.started_at, s.tz).slice(0, 10))}, {clock(wall(e.started_at, s.tz))} to {e.ended_at ? clock(wall(e.ended_at, s.tz)) : 'now'}{e.parts.length > 0 && <><br />{say(s, e, entryMinutes(e)).split('\n').join(', ')}</>}</small></button><span>{dur(entryMinutes(e))}</span></li>
          ))}</ul></section>
      </div>
    </div>
  )
}

export const TimeCard = ({ scope }: { scope: string | null }) => {
  const s = useS()
  const from = weekOf(s.today, s.settings.week_start)
  const r = useRange(from, s.today)
  if (!scope) return <TimeBars from={from} to={addDays(from, 6)} />
  // Inside a container: time against the things it holds.
  const ix = index(s.objects)
  const ids = within(ix, scope)!
  const sum = new Map<string, number>()
  for (const e of r?.time ?? []) for (const p of blockParts(e)) if (p.object_id && ids.has(p.object_id)) sum.set(p.object_id, (sum.get(p.object_id) ?? 0) + entryMinutes(e) * p.part)
  const rows = [...sum].sort((a, b) => b[1] - a[1])
  if (!rows.length) return <p className="dim">No time logged against anything in here this week.</p>
  return <table className="bars"><tbody>{rows.map(([id, m]) => <tr key={id} data-tip={`${ix.by.get(id)?.title}: ${dur(m)}`}><th scope="row">{ix.by.get(id)?.title}</th><td className="bar"><i style={{ width: (m / rows[0][1]) * 100 + '%', background: 'var(--c0)' }} /></td><td className="v">{dur(m)}</td></tr>)}</tbody></table>
}

// --- editing -----------------------------------------------------------------

/** What a block was spent on: a thing on the map, a category, or both. */
export function WhatPicker({ object, category, set }: { object: string | null; category: string | null; set: (o: string | null, c: string | null) => void }) {
  const s = useS()
  const [q, setQ_] = useState('')
  const ix = index(s.objects)
  const words = q.toLowerCase().split(/\s+/).filter(Boolean)
  const hits = q ? s.objects.filter((o) => o.title && !['view', 'text', 'shape', 'shortcut'].includes(o.type) && words.every((w) => o.title.toLowerCase().includes(w)) && (o.type !== 'task' || s.tasks.some((t) => t.id === o.id && isOpen(t)))).slice(0, 6) : []
  const o = object ? ix.by.get(object) : null
  return (
    <div className="what">
      <div className="chips" role="radiogroup" aria-label="Category">{s.categories.filter((c) => !c.archived || c.id === category).map((c: Category) => (
        <button key={c.id} type="button" role="radio" aria-checked={c.id === category} className="chip" onClick={() => set(object, c.id === category ? null : c.id)}><i className="dot" style={{ background: paint(c.color) }} />{c.name}</button>
      ))}</div>
      {o ? <p className="picked"><TypeIcon type={o.type} />{o.title} <button className="link" type="button" onClick={() => set(null, category)}>Remove</button></p>
        : <input value={q} onChange={(e) => setQ_(e.target.value)} placeholder="On something from the map (optional)" aria-label="On something from the map" />}
      {hits.map((h) => <button key={h.id} type="button" className="hit" onClick={() => { set(h.id, category); setQ_('') }}><TypeIcon type={h.type} />{h.title}<small>{pathOf(ix, h.parent_id).map((p) => p.title).join(' / ')}</small></button>)}
    </div>
  )
}

export function TimeDialog() {
  const s = useS()
  const { q } = useLoc()
  const id = q.get('time')!
  const on = q.get('on') ?? s.today
  const r = useRange(on, on)
  const cur = id === 'new' ? null : id === s.timer?.id ? s.timer : r?.time.find((e) => e.id === id)
  const close = () => setQ({ time: null, a: null, b: null, on: null, mix: null, from: null })
  // Opened from an event: what was linked to it is what went into the time.
  const { data: ev } = useQuery<Instance>(q.get('from') ? `/events/${q.get('ev')}/on?original=${encodeURIComponent(q.get('orig') ?? '')}` : null)
  if ((id !== 'new' && !cur) || (q.get('from') && !ev)) return null
  return <TimeForm key={id + q.get('a')} cur={cur ?? null} a={q.get('a')} b={q.get('b')} mixed={!!q.get('mix')} ev={ev ?? null} close={close} />
}
function TimeForm({ cur, a, b, mixed, ev, close }: { cur: TimeEntry | null; a: string | null; b: string | null; mixed: boolean; ev: Instance | null; close: () => void }) {
  const s = useS()
  const now = wall(Date.now(), s.tz)
  const [f, setF] = useState({
    object: cur?.object_id ?? null, category: cur?.category_id ?? null, note: cur?.note ?? ev?.title ?? '',
    start: cur ? wall(cur.started_at, s.tz) : a ?? wall(Date.now() - 36e5, s.tz), end: cur ? (cur.ended_at ? wall(cur.ended_at, s.tz) : '') : b ?? now,
  })
  const [mode, setMode] = useState<'one' | 'mix'>(cur ? (cur.parts.length ? 'mix' : 'one') : mixed ? 'mix' : 'one')
  const [parts, setParts] = useState<Part[]>(cur?.parts.length ? cur.parts.map((p) => ({ object: p.object_id, category: p.category_id, share: p.share })) : (ev?.done ?? []).map((d) => ({ object: d.id, category: null, share: 2 })))
  const day = f.start.slice(0, 10)
  const r = useRange(day, day)
  // What was picked as one thing starts the mix, and the other way round.
  const swap = (m: 'one' | 'mix') => {
    if (m === 'mix' && !parts.length && (f.object || f.category)) setParts([{ object: f.object, category: f.category, share: 2 }])
    if (m === 'one' && parts.length) { const p = [...parts].sort((x, y) => y.share - x.share)[0]; setF({ ...f, object: p.object, category: p.category }) }
    setMode(m)
  }
  const save = async () => {
    const what = mode === 'mix' ? { parts: parts.map((p) => ({ object_id: p.object, category_id: p.category, share: p.share })), ...(parts.length ? {} : { object_id: '', category_id: '' }) } : { object_id: f.object ?? '', category_id: f.category ?? '', parts: [] }
    const body = { ...what, ...(ev ? { event_id: ev.event_id, event_start: ev.repeats ? ev.original_start : '' } : {}), note: f.note, started_at: f.start, ...(f.end ? { ended_at: f.end } : {}) }
    if (await act(cur ? 'PATCH' : 'POST', cur ? `/time/${cur.id}` : '/time', body)) {
      if (ev && mode === 'mix') for (const p of parts) if (p.object && !ev.done.some((d) => d.id === p.object)) await act('POST', `/events/${ev.event_id}/done`, { original_start: ev.repeats ? ev.original_start : '', object_id: p.object, on: true })
      close()
    }
  }
  const m = f.end ? (toUTC(f.end, s.tz) - toUTC(f.start, s.tz)) / 6e4 : 0
  return (
    <Dialog title={cur ? 'Edit time' : 'Log time'} close={close}>
      <form onSubmit={(e) => { e.preventDefault(); void save() }}>
        <Segments label="What it was" value={mode} set={swap} options={[['one', 'One thing', 'The whole stretch went on one thing'], ['mix', 'A mix', 'You moved between several things']]} />
        {mode === 'mix' ? <Mix parts={parts} set={setParts} minutes={m} near={likely(s, r, day)} /> : <WhatPicker object={f.object} category={f.category} set={(object, category) => setF({ ...f, object, category })} />}
        <Field label="Note"><input value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} /></Field>
        <div className="two"><Field label="From"><Moment kind="both" timed required label="From" max={now.slice(0, 10)} value={f.start} set={(start) => setF({ ...f, start })} /></Field>
          <Field label="To"><Moment kind="both" timed required={!cur || !!cur.ended_at} label="To" max={now.slice(0, 10)} placeholder="Still going" value={f.end} set={(end) => setF({ ...f, end })} /></Field></div>
        <footer>{cur && <Button tip="Delete this block of time" kind="danger" onClick={async () => { if (await act('DELETE', `/time/${cur.id}`, undefined, { done: 'Deleted' })) close() }}><Trash2 size={15} />Delete</Button>}<span className="grow">{m > 0 ? dur(m) : ''}</span><Button tip="Save this block (Enter)" kind="main" type="submit">Save</Button></footer>
      </form>
    </Dialog>
  )
}

export function TimerDialog() {
  const s = useS()
  const t = s.timer
  const [f, setF] = useState({ object: t?.object_id ?? null, category: t?.category_id ?? null, note: t?.note ?? '' })
  const [mode, setMode] = useState<'now' | '15' | '30' | '60'>('now')
  const close = () => setQ({ timer: null })
  const body = { object_id: f.object ?? '', category_id: f.category ?? '', note: f.note }
  return (
    <Dialog title={t ? 'Running timer' : 'Start a timer'} close={close}>
      <form onSubmit={async (e) => { e.preventDefault(); const back = mode === 'now' ? {} : { started_at: wall(Date.now() - +mode * 6e4, s.tz) }; if (await (t ? act('PATCH', `/time/${t.id}`, body) : act('POST', '/timer', { ...body, ...back }))) close() }}>
        <WhatPicker object={f.object} category={f.category} set={(object, category) => setF({ ...f, object, category })} />
        <Field label="Note"><input value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} /></Field>
        {t ? <Field label="Started"><Moment kind="both" timed label="Started" max={s.today} value={wall(t.started_at, s.tz)} set={(v) => act('PATCH', `/time/${t.id}`, { started_at: v })} /></Field>
          : <Segments label="Started" value={mode} set={setMode} options={[['now', 'Now'], ['15', '15 min ago'], ['30', '30 min ago'], ['60', '1 hour ago']]} />}
        <footer>{t && <Button tip="Stop the timer and log the time" onClick={async () => { await stopTimer(); close() }}>Stop</Button>}<span className="grow" /><Button tip={t ? 'Save these changes' : 'Start timing now'} kind="main" type="submit">{t ? 'Save' : 'Start'}</Button></footer>
      </form>
    </Dialog>
  )
}
