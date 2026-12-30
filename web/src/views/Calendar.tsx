import { ChevronLeft, ChevronRight, Plus, Trash2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { addDays, clock, clockShort, daysBetween, dur, hhmm, index, mins, monthDay, monthYear, paint, range, relDay, toUTC, wall, weekday, weekOf, within } from '../lib'
import { entryName, isOpen, TypeIcon } from '../parts'
import { open, setQ, useLoc } from '../router'
import { act, toast, useQuery, useRange, useS } from '../store'
import type { Instance, State, Task } from '../types'
import { Button, Dialog, Field, Icon, Segments, Toggle, useNow, usePhone } from '../ui'

const HOUR = 48
const SNAP = 15
const visible = (s: State, e: Instance) => s.calendars.find((c) => c.id === e.calendar_id)?.visible !== false
const color = (s: State, e: Instance) => paint(s.calendars.find((c) => c.id === e.calendar_id)?.color)

type Box = { key: string; day: string; a: number; b: number; ev: Instance; lane: number; lanes: number }
/** Splits events by day and puts ones that overlap side by side. */
export function layout(events: Instance[], days: string[], tz: string): Box[] {
  const out: Box[] = []
  for (const day of days) {
    const boxes: Box[] = []
    for (const ev of events) {
      if (ev.all_day) continue
      const a = wall(ev.starts_at, tz), b = wall(ev.ends_at, tz)
      if (a.slice(0, 10) > day || b.slice(0, 10) < day || (b === day + 'T00:00' && a < b)) continue
      const from = a.slice(0, 10) < day ? 0 : mins(a.slice(11))
      const to = b.slice(0, 10) > day ? 1440 : mins(b.slice(11))
      boxes.push({ key: ev.event_id + ev.original_start + day, day, a: from, b: Math.max(to, from + 20), ev, lane: 0, lanes: 1 })
    }
    boxes.sort((x, y) => x.a - y.a || y.b - x.b)
    let group: Box[] = [], end = -1
    const close = () => { const n = Math.max(...group.map((g) => g.lane)) + 1; group.forEach((g) => (g.lanes = n)); group = [] }
    for (const x of boxes) {
      if (group.length && x.a >= end) { close(); end = -1 }
      const taken = new Set(group.filter((g) => g.b > x.a).map((g) => g.lane))
      while (taken.has(x.lane)) x.lane++
      group.push(x)
      end = Math.max(end, x.b)
    }
    if (group.length) close()
    out.push(...boxes)
  }
  return out
}

type Drag = { kind: 'new' | 'move' | 'end'; day: string; a: number; b: number; grab: number; ev?: Instance; moved: boolean }

function Grid({ days, events, actual }: { days: string[]; events: Instance[]; actual: boolean }) {
  const s = useS()
  const now = wall(useNow(), s.tz)
  const r = useRange(days[0], days.at(-1)!)
  const box = useRef<HTMLDivElement>(null)
  const [drag, setDrag] = useState<Drag | null>(null)
  useEffect(() => { box.current?.scrollTo({ top: 7 * HOUR }) }, [days[0]])
  const boxes = layout(events, days, s.tz)
  const at = (e: { clientX: number; clientY: number }) => {
    const g = box.current!.querySelector('.daycols')!.getBoundingClientRect()
    const i = Math.max(0, Math.min(days.length - 1, Math.floor(((e.clientX - g.left) / g.width) * days.length)))
    return { day: days[i], m: Math.max(0, Math.min(1440, ((e.clientY - g.top) / HOUR) * 60)) }
  }
  const snap = (m: number) => Math.round(m / SNAP) * SNAP
  const move = (e: React.PointerEvent) => {
    if (!drag) return
    const p = at(e)
    if (drag.kind === 'new') { const m = snap(p.m); setDrag({ ...drag, a: Math.min(drag.grab, m), b: Math.max(drag.grab + SNAP, m), moved: drag.moved || Math.abs(m - drag.grab) >= SNAP }) }
    if (drag.kind === 'end') setDrag({ ...drag, b: Math.max(drag.a + SNAP, snap(p.m)), moved: true })
    if (drag.kind === 'move') { const a = Math.max(0, Math.min(1440 - SNAP, snap(p.m - drag.grab))); if (a !== drag.a || p.day !== drag.day) setDrag({ ...drag, day: p.day, a, b: a + (drag.b - drag.a), moved: true }) }
  }
  const drop = async () => {
    const d = drag
    if (!d) return
    if (d.kind === 'new') {
      setDrag(null)
      setQ({ ev: 'new', at: `${d.day}T${hhmm(d.a)}`, to: d.moved ? stamp(d.day, d.b) : `${stamp(d.day, d.a + 60)}` })
      return
    }
    if (!d.moved) { setDrag(null); setQ({ ev: d.ev!.event_id, orig: d.ev!.original_start }); return }
    const one = d.ev!.repeats ? `?original=${encodeURIComponent(d.ev!.original_start)}` : ''
    await act('PATCH', `/events/${d.ev!.event_id}${one}`, d.kind === 'end' ? { end: stamp(d.day, d.b) } : { start: `${d.day}T${hhmm(d.a)}`, end: stamp(d.day, d.b) }, d.ev!.repeats ? { done: 'Changed this one only' } : {})
    setDrag(null)
  }
  const grab = (e: React.PointerEvent, kind: 'move' | 'end', x: Box) => {
    if (e.button || e.pointerType === 'touch') return
    e.stopPropagation()
    if (x.ev.read_only) return
    ;(e.currentTarget.closest('.daycols') as HTMLElement).setPointerCapture(e.pointerId)
    setDrag({ kind, day: x.day, a: x.a, b: x.b, grab: at(e).m - x.a, ev: x.ev, moved: false })
  }
  return (
    <div className="calgrid" ref={box} style={{ '--days': days.length } as any}>
      <div className="calhead">
        <span />
        {days.map((d) => (
          <div key={d} className={d === now.slice(0, 10) ? 'now' : ''}>
            <button type="button" className="plain" data-tip="Show just this day" onClick={() => setQ({ at: d, cal: 'day' })}><small>{weekday(d)}</small> <b>{+d.slice(8)}</b></button>
            {events.filter((e) => e.all_day && e.date! <= d && e.end_date! >= d).map((e) => <button key={e.event_id} type="button" className="allday" style={{ '--c': color(s, e) } as any} onClick={() => setQ({ ev: e.event_id, orig: e.original_start })}>{e.title}</button>)}
            {s.tasks.filter((t) => t.due_on === d && isOpen(t)).slice(0, 3).map((t) => <button key={t.id} type="button" className="allday due" onClick={() => open(t.id)}><TypeIcon type="task" size={12} />{t.title}</button>)}
          </div>
        ))}
      </div>
      <div className="calbody" style={{ height: 24 * HOUR }}>
        <div className="hours" aria-hidden>{Array.from({ length: 23 }, (_, i) => <span key={i} style={{ top: (i + 1) * HOUR }}>{clockShort(hhmm((i + 1) * 60))}</span>)}</div>
        <div className="daycols" onPointerMove={move} onPointerUp={drop} onPointerCancel={() => setDrag(null)}
          onPointerDown={(e) => { if (e.button || e.pointerType === 'touch' || drag) return; const p = at(e); const m = Math.floor(p.m / 30) * 30; e.currentTarget.setPointerCapture(e.pointerId); setDrag({ kind: 'new', day: p.day, a: m, b: m + 30, grab: m, moved: false }) }}
          onClick={(e) => { if ((e.nativeEvent as PointerEvent).pointerType === 'touch' && e.target instanceof Element && !e.target.closest('button')) { const p = at(e); const m = Math.floor(p.m / 30) * 30; setQ({ ev: 'new', at: `${p.day}T${hhmm(m)}`, to: stamp(p.day, m + 60) }) } }}
          onDragOver={(e) => { if (e.dataTransfer.types.includes('navi/task')) e.preventDefault() }}
          onDrop={(e) => { const id = e.dataTransfer.getData('navi/task'); if (!id) return; e.preventDefault(); const p = at(e); void block(s, id, p.day, snap(p.m)) }}>
          {days.map((d, i) => (
            <div key={d} className={'daycol' + (d === now.slice(0, 10) ? ' now' : '')}>
              {actual && r?.time.map((t) => {
                const a = wall(t.started_at, s.tz), b = wall(t.ended_at ?? Date.now(), s.tz)
                if (a.slice(0, 10) > d || b.slice(0, 10) < d) return null
                const x = a.slice(0, 10) < d ? 0 : mins(a.slice(11)), y = b.slice(0, 10) > d ? 1440 : mins(b.slice(11))
                return <i key={t.id} className="did" data-tip={`Did: ${entryName(s, t)}, ${dur(y - x)}`} style={{ top: (x / 60) * HOUR, height: Math.max(2, ((y - x) / 60) * HOUR), background: paint(s.categories.find((c) => c.id === t.category_id)?.color) }} />
              })}
              {boxes.filter((x) => x.day === d && !(drag?.ev && drag.moved && x.ev === drag.ev)).map((x) => (
                <button key={x.key} type="button" className={'event' + (x.ev.read_only ? ' ro' : '') + (x.b - x.a < 40 ? ' short' : '')} style={{ '--c': color(s, x.ev), top: (x.a / 60) * HOUR, height: ((x.b - x.a) / 60) * HOUR - 2, left: `calc(${(x.lane / x.lanes) * 100}% + ${actual && !x.lane ? 8 : 1}px)`, width: `calc(${100 / x.lanes}% - ${actual && !x.lane ? 11 : 4}px)` } as any}
                  onPointerDown={(e) => { if (x.ev.read_only) e.stopPropagation(); else grab(e, 'move', x) }} onClick={(e) => { if ((e.nativeEvent as PointerEvent).pointerType !== 'mouse' || x.ev.read_only || e.detail === 0) setQ({ ev: x.ev.event_id, orig: x.ev.original_start }) }}>
                  <b>{x.ev.title}</b><small>{clock(hhmm(x.a))}{x.ev.location && !x.ev.location.startsWith('http') ? `, ${x.ev.location}` : ''}</small>
                  {!x.ev.read_only && <i className="grip" onPointerDown={(e) => grab(e, 'end', x)} />}
                </button>
              ))}
              {drag && drag.day === d && (drag.moved || drag.kind === 'new') && <div className="event ghost" style={{ '--c': drag.ev ? color(s, drag.ev) : 'var(--c0)', top: (drag.a / 60) * HOUR, height: ((drag.b - drag.a) / 60) * HOUR - 2, left: 1, right: 3 } as any}><b>{drag.ev?.title ?? 'New event'}</b><small>{clock(hhmm(drag.a))} to {clock(hhmm(drag.b % 1440))}</small></div>}
              {now.slice(0, 10) === d && <i className="nowbar" style={{ top: (mins(now.slice(11)) / 60) * HOUR }} data-i={i} />}
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
const stamp = (day: string, m: number) => (m >= 1440 ? `${addDays(day, 1)}T${hhmm(m - 1440)}` : `${day}T${hhmm(m)}`)
async function block(s: State, id: string, day: string, m: number) {
  const t = s.tasks.find((x) => x.id === id)
  if (t) await act('POST', '/events', { title: t.title, start: `${day}T${hhmm(m)}`, end: stamp(day, m + (t.estimate_minutes || 60)), task_id: id })
}

export function CalendarPage() {
  const s = useS()
  const phone = usePhone()
  const { q } = useLoc()
  const mode = (q.get('cal') ?? (phone ? 'day' : 'week')) as 'day' | 'week' | 'month'
  const at = (q.get('at') ?? s.today).slice(0, 10)
  const [actual, setActual] = useState(() => localStorage.getItem('navi.actual') === '1')
  const start = mode === 'day' ? at : mode === 'week' ? weekOf(at, s.settings.week_start) : weekOf(at.slice(0, 8) + '01', s.settings.week_start)
  const n = mode === 'day' ? 1 : mode === 'week' ? 7 : 42
  const r = useRange(start, addDays(start, n - 1))
  const events = (r?.events ?? []).filter((e) => visible(s, e))
  const shift = (k: number) => {
    const to = mode === 'month' ? addDays(addDays(at.slice(0, 8) + '01', k > 0 ? 32 : -1).slice(0, 8) + '01', 0) : addDays(at, k * n)
    setQ({ at: to === s.today ? null : to })
  }
  const loose = s.tasks.filter((t) => (t.status === 'todo' || t.status === 'doing') && !events.some((e) => e.task_id === t.id && Date.parse(e.ends_at) > Date.now())).sort((a, b) => b.priority - a.priority || (a.due_on ?? '9').localeCompare(b.due_on ?? '9'))
  return (
    <div className="page calendar">
      <header className="pagehead"><div><h1>{mode === 'day' ? `${weekday(at)}, ${monthDay(at)}` : monthYear(mode === 'month' ? at : addDays(start, 3))}</h1></div>
        <div className="daynav">
          <Segments label="Show" value={mode} set={(v) => setQ({ cal: v })} options={[['day', 'Day'], ['week', 'Week'], ['month', 'Month']]} />
          <Icon label="Earlier" onClick={() => shift(-1)}><ChevronLeft size={18} /></Icon><Button tip="Go back to today" small onClick={() => setQ({ at: null })}>Today</Button><Icon label="Later" onClick={() => shift(1)}><ChevronRight size={18} /></Icon>
          <Button tip="Add an event" kind="main" onClick={() => setQ({ ev: 'new', ...(mode === 'day' ? { at } : {}) })}><Plus size={16} />Event</Button>
        </div></header>
      <Conflicts />
      <div className="calwrap">
        {mode === 'month' ? <Month start={start} month={at.slice(0, 7)} events={events} /> : <Grid days={range(start, n)} events={events} actual={actual} />}
        {!phone && mode !== 'month' && (
          <aside className="tray"><Toggle label="Show what I did" hint="Logged time beside the plan" on={actual} set={(v) => { setActual(v); localStorage.setItem('navi.actual', v ? '1' : '0') }} />
            <h3>Drag onto a day</h3>{loose.slice(0, 20).map((t) => <TrayTask key={t.id} t={t} />)}{!loose.length && <p className="dim">Every open task has a slot.</p>}
            {s.calendars.length > 1 && <><h3>Calendars</h3>{s.calendars.map((c) => <label key={c.id} className="check"><input type="checkbox" checked={c.visible} style={{ accentColor: paint(c.color) }} onChange={(e) => act('PATCH', `/calendars/${c.id}`, { visible: e.target.checked })} />{c.name}</label>)}</>}
          </aside>
        )}
      </div>
    </div>
  )
}
const TrayTask = ({ t }: { t: Task }) => (
  <div className="tray-task" draggable onDragStart={(e) => { e.dataTransfer.setData('navi/task', t.id); e.dataTransfer.effectAllowed = 'move' }}>
    <button type="button" className="plain" data-tip="Open details" onClick={() => open(t.id)}>{t.title}<small>{dur(t.estimate_minutes || 60)}</small></button></div>
)

function Month({ start, month, events }: { start: string; month: string; events: Instance[] }) {
  const s = useS()
  const days = range(start, 42).slice(0, range(start, 42)[35].slice(0, 7) === month ? 42 : 35)
  const on = (d: string) => events.filter((e) => (e.all_day ? e.date! <= d && e.end_date! >= d : wall(e.starts_at, s.tz).slice(0, 10) === d)).sort((a, b) => +b.all_day - +a.all_day || a.starts_at.localeCompare(b.starts_at))
  return (
    <div className="month">
      {range(start, 7).map((d) => <span key={d} className="mh">{weekday(d)}</span>)}
      {days.map((d) => { const es = on(d); return (
        <div key={d} className={(d.slice(0, 7) !== month ? 'out ' : '') + (d === s.today ? 'now' : '')}>
          <button type="button" className="plain dnum" data-tip="Show just this day" aria-label={monthDay(d)} onClick={() => setQ({ at: d, cal: 'day' })}>{+d.slice(8)}</button>
          {es.slice(0, es.length > 4 ? 3 : 4).map((e) => <button key={e.event_id + e.original_start} type="button" className={'mev' + (e.all_day ? ' all' : '')} style={{ '--c': color(s, e) } as any} onClick={() => setQ({ ev: e.event_id, orig: e.original_start })}>{!e.all_day && <small>{clockShort(wall(e.starts_at, s.tz))}</small>}{e.title}</button>)}
          {es.length > 4 && <button type="button" className="more" onClick={() => setQ({ at: d, cal: 'day' })}>{es.length - 3} more</button>}
        </div>) })}
    </div>
  )
}

function Conflicts() {
  const s = useS()
  if (!s.conflicts.length) return null
  const c = s.conflicts[0]
  return <p className="note"><b>{c.title || 'An event'}</b> was changed in two places. Kept its {c.field} as “{c.kept || 'empty'}” and dropped “{c.discarded || 'empty'}”.
    <button className="link" onClick={() => act('DELETE', `/conflicts/${c.id}`)}>That is right</button>
    {c.field !== 'time' && <button className="link" onClick={async () => { if (await act('PATCH', `/events/${c.event_id}`, { [c.field]: c.discarded })) await act('DELETE', `/conflicts/${c.id}`) }}>Use the other one</button>}</p>
}

/** The next week or so, as a card. */
export function CalendarCard({ scope }: { scope: string | null }) {
  const s = useS()
  const ids = within(index(s.objects), scope)
  const r = useRange(s.today, addDays(s.today, 9))
  const items: { d: string; t: string; text: string; run: () => void; c: string }[] = []
  for (const e of r?.events ?? []) if (visible(s, e) && (!ids || (e.task_id && ids.has(e.task_id)))) items.push({ d: e.all_day ? (e.date! < s.today ? s.today : e.date!) : wall(e.starts_at, s.tz).slice(0, 10), t: e.all_day ? '' : wall(e.starts_at, s.tz).slice(11), text: e.title, run: () => setQ({ ev: e.event_id, orig: e.original_start }), c: color(s, e) })
  for (const t of s.tasks) if (isOpen(t) && t.due_on && t.due_on <= addDays(s.today, 9) && (!ids || ids.has(t.id))) items.push({ d: t.due_on < s.today ? s.today : t.due_on, t: t.due_time ?? '', text: `${t.title} due`, run: () => open(t.id), c: 'var(--line2)' })
  items.sort((a, b) => a.d.localeCompare(b.d) || a.t.localeCompare(b.t))
  if (!items.length) return <p className="dim">Nothing coming up.</p>
  return <ul className="agenda small nodrag">{items.slice(0, 14).map((i, k) => <li key={k}><time>{k === 0 || items[k - 1].d !== i.d ? relDay(i.d, s.today) : ''}</time><i style={{ background: i.c }} /><button type="button" className="plain" onClick={i.run}><b>{i.text}</b> {i.t && <small>{clock(i.t)}</small>}</button></li>)}</ul>
}

// --- one event ---------------------------------------------------------------

const repeats: [string, string][] = [['', 'Does not repeat'], ['FREQ=DAILY', 'Every day'], ['FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR', 'Every weekday'], ['FREQ=WEEKLY', 'Every week'], ['FREQ=WEEKLY;INTERVAL=2', 'Every two weeks'], ['FREQ=MONTHLY', 'Every month'], ['FREQ=YEARLY', 'Every year']]

export function EventDialog() {
  const s = useS()
  const { q } = useLoc()
  const id = q.get('ev')!
  const orig = q.get('orig')
  const { data } = useQuery<any>(id === 'new' ? null : `/events/${id}`)
  const close = () => setQ({ ev: null, orig: null, to: null, task: null, ...(q.get('at')?.includes('T') ? { at: q.get('at')!.slice(0, 10) === s.today ? null : q.get('at')!.slice(0, 10) } : {}) })
  if (id !== 'new' && !data) return null
  return <EventForm key={id + orig} id={id} orig={orig} data={data} close={close} at={q.get('at')} to={q.get('to')} task={q.get('task')} />
}

function EventForm({ id, orig, data, close, at, to, task }: { id: string; orig: string | null; data: any; close: () => void; at: string | null; to: string | null; task: string | null }) {
  const s = useS()
  const ov = data?.overrides?.find((o: any) => o.original_start === orig)
  const linked = s.tasks.find((t) => t.id === (task ?? data?.task_id))
  const [f, setF] = useState(() => {
    if (data) {
      // Opened from one repeat: show that repeat's time.
      const shift = orig && !ov && data.rrule ? Date.parse(orig) - Date.parse(data.starts_at) : 0
      const src = ov ?? data
      const a = wall(Date.parse(src.starts_at) + shift, s.tz), b = wall(Date.parse(src.ends_at) + shift, s.tz)
      return { title: src.title, all: data.all_day, a: data.all_day ? a.slice(0, 10) : a, b: data.all_day ? addDays(b.slice(0, 10), -1) : b, rrule: data.rrule as string, location: src.location, notes: src.notes, remind: data.remind_minutes as number | null }
    }
    const civil = wall(Date.now(), s.tz).slice(0, 10)
    const day = at?.slice(0, 10) ?? linked?.due_on ?? civil
    const next = hhmm(Math.min(23, Math.floor(mins(wall(Date.now(), s.tz).slice(11)) / 60) + 1) * 60)
    const a = at?.includes('T') ? at : `${day}T${day === civil ? next : '09:00'}`
    return { title: linked?.title ?? '', all: false, a, b: to ?? stamp(a.slice(0, 10), mins(a.slice(11)) + (linked?.estimate_minutes || 60)), rrule: '', location: '', notes: '', remind: 10 as number | null }
  })
  const [scope, setScope] = useState<'one' | 'all'>('one')
  const ro = data?.read_only
  const known = repeats.some(([r]) => r === f.rrule)
  const start = (a: string) => {
    const keep = f.all ? daysBetween(f.a, f.b) : toUTC(f.b, s.tz) - toUTC(f.a, s.tz)
    setF({ ...f, a, b: f.all ? addDays(a, keep) : wall(toUTC(a, s.tz) + Math.max(0, keep), s.tz) })
  }
  const save = async () => {
    const one = data?.rrule && orig && scope === 'one'
    const body: any = { title: f.title, location: f.location, notes: f.notes }
    if (!one) Object.assign(body, { all_day: f.all, rrule: f.rrule, remind_minutes: f.remind ?? -1 })
    if (data?.rrule && !one) {
      // Editing the series from a later repeat moves every repeat by the same
      // amount, not the series onto this day.
      const src = wall(data.starts_at, s.tz)
      const from = orig ? wall(orig, s.tz).slice(0, 10) : src.slice(0, 10)
      const days = daysBetween(from, f.a.slice(0, 10))
      const a = addDays(src.slice(0, 10), days)
      const len = daysBetween(f.a.slice(0, 10), f.b.slice(0, 10))
      body.start = a + f.a.slice(10); body.end = addDays(a, len) + f.b.slice(10)
    } else { body.start = f.a; body.end = f.b }
    if (linked && !data) body.task_id = linked.id
    if (await act(data ? 'PATCH' : 'POST', data ? `/events/${id}${one ? '?original=' + encodeURIComponent(orig!) : ''}` : '/events', body)) close()
  }
  const remove = async () => {
    const one = data.rrule && orig && scope === 'one'
    if (await act('DELETE', `/events/${id}${one ? '?original=' + encodeURIComponent(orig!) : ''}`)) { close(); toast(one ? 'Removed this one' : 'Event deleted') }
  }
  return (
    <Dialog title={data ? (ro ? 'Event' : 'Edit event') : 'New event'} close={close}>
      <form onSubmit={(e) => { e.preventDefault(); void save() }}>
        {ro && <p className="note">This is on a calendar Navi only reads. Change it where it was made.</p>}
        <fieldset disabled={ro}>
          <Field label="Title"><input value={f.title} required autoFocus={!data} onChange={(e) => setF({ ...f, title: e.target.value })} /></Field>
          <div className="two"><Field label="Starts"><input type={f.all ? 'date' : 'datetime-local'} required value={f.a} onChange={(e) => e.target.value && start(e.target.value)} /></Field>
            <Field label="Ends"><input type={f.all ? 'date' : 'datetime-local'} required min={f.a} value={f.b} onChange={(e) => setF({ ...f, b: e.target.value })} /></Field></div>
          {!(data?.rrule && scope === 'one') && <>
            <Toggle label="All day" on={f.all} set={(all) => setF({ ...f, all, a: all ? f.a.slice(0, 10) : f.a.slice(0, 10) + 'T09:00', b: all ? f.b.slice(0, 10) : f.b.slice(0, 10) + 'T10:00' })} />
            <div className="two"><Field label="Repeats"><select value={f.rrule} onChange={(e) => setF({ ...f, rrule: e.target.value })}>{!known && <option value={f.rrule}>Custom</option>}{repeats.map(([v, l]) => <option key={v} value={v}>{l}{v === 'FREQ=WEEKLY' ? ` on ${weekday(f.a.slice(0, 10))}` : ''}</option>)}</select></Field>
              <Field label="Remind me"><select value={f.remind ?? ''} onChange={(e) => setF({ ...f, remind: e.target.value === '' ? null : +e.target.value })}><option value="">No</option>{[0, 5, 10, 30, 60, 1440].map((m) => <option key={m} value={m}>{m === 0 ? 'At the start' : `${m === 1440 ? '1 day' : dur(m)} before`}</option>)}</select></Field></div></>}
          <Field label="Where"><input value={f.location} onChange={(e) => setF({ ...f, location: e.target.value })} /></Field>
          <Field label="Notes"><textarea rows={3} value={f.notes} onChange={(e) => setF({ ...f, notes: e.target.value })} /></Field>
          {data?.rrule && orig && !ro && <Segments label="Apply to" value={scope} set={setScope} options={[['one', 'This one'], ['all', 'Every repeat']]} />}
        </fieldset>
        {linked && <p className="picked"><TypeIcon type="task" />Time set aside for {linked.title}</p>}
        {!ro && <footer>{data && <Button tip="Delete it here and in Apple Calendar" kind="danger" onClick={remove}><Trash2 size={15} />Delete{data.rrule ? (scope === 'one' ? ' this one' : ' all') : ''}</Button>}<span className="grow" /><Button tip="Save this event (Enter)" kind="main" type="submit">{data ? 'Save' : 'Add event'}</Button></footer>}
      </form>
    </Dialog>
  )
}
