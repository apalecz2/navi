import { Check, ChevronLeft, ChevronRight, PanelRight, Plus, Trash2 } from 'lucide-react'
import { Fragment, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { addDays, clock, clockShort, daysBetween, dur, hhmm, index, longDay, mins, monthDay, monthYear, paint, range, relDay, toUTC, wall, weekday, weekOf, within } from '../lib'
import { paintOf } from '../Spent'
import { sayWhen } from '../EventPanel'
import { entryName, isOpen, TypeIcon } from '../parts'
import { open, openEvent, setQ, useLoc } from '../router'
import { act, toast, useQuery, useRange, useS } from '../store'
import type { Instance, State, Task } from '../types'
import { Button, Dialog, Field, Icon, Segments, Toggle, useNow, usePhone } from '../ui'
import { Group, Moment, Reminders, RepeatPick } from '../when'

const HOUR = 72
const SNAP = 15
const visible = (s: State, e: Instance) => s.calendars.find((c) => c.id === e.calendar_id)?.visible !== false
const color = (s: State, e: Instance) => paint(s.calendars.find((c) => c.id === e.calendar_id)?.color)

type Box = { key: string; day: string; a: number; b: number; ev: Instance; lane: number; lanes: number; span: number; x: number; w: number }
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
      boxes.push({ key: ev.event_id + ev.original_start + day, day, a: from, b: Math.max(to, from + 15), ev, lane: 0, lanes: 1, span: 1, x: 0, w: 1 })
    }
    boxes.sort((x, y) => x.a - y.a || y.b - x.b)
    let group: Box[] = [], end = -1
    const close = () => {
      const n = Math.max(...group.map((g) => g.lane)) + 1
      // A long block with short ones inside it, like a job with meetings, needs
      // only room for its name; the short ones need the width.
      const over = Math.max(0, ...group.filter((g) => g.lane).map((g) => g.b - g.a))
      const first = n > 1 && group.every((g) => g.lane || g.b - g.a >= Math.max(120, 2 * over)) ? (n === 2 ? 0.3 : 0.24) : 1 / n
      const edge = (l: number) => (l === 0 ? 0 : l === n ? 1 : first + ((l - 1) * (1 - first)) / (n - 1))
      for (const g of group) {
        g.lanes = n
        // Wide enough to read: take the lanes beside it that nothing is using.
        while (g.lane + g.span < n && !group.some((o) => o.lane === g.lane + g.span && o.a < g.b && o.b > g.a)) g.span++
        g.x = edge(g.lane)
        g.w = edge(g.lane + g.span) - g.x
      }
      group = []
    }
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

/** Sideways only when it is meant: a trackpad drifts while scrolling the hours,
 *  so a swipe has to go clearly across before the days move, and then it comes to
 *  rest on a whole one. A wheel with notches is left to the browser. */
function useSwipe(box: React.RefObject<HTMLDivElement | null>, col: number) {
  useEffect(() => {
    const b = box.current
    if (!b || !col) return
    let mode: '' | 'own' | 'up' | 'across' | 'rest' = '', x = 0, y = 0, way = 0, prev = 0, peak = 0, turn = 0
    let idle: ReturnType<typeof setTimeout>, back: ReturnType<typeof setTimeout>
    const settle = () => {
      const at = b.scrollLeft / col, i = Math.floor(at + 0.01), part = at - i
      // A little way in the direction of travel is enough to go on to the next.
      const to = part < 0.02 ? i : way > 0 ? (part > 0.12 ? i + 1 : i) : part < 0.88 ? i : i + 1
      b.scrollTo({ left: to * col, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })
      clearTimeout(back)
      back = setTimeout(() => { b.style.scrollSnapType = '' }, 500)
    }
    const wheel = (e: WheelEvent) => {
      if (e.ctrlKey) return
      clearTimeout(idle)
      if (!mode && (e.deltaMode || (!e.deltaX && Math.abs(e.deltaY) >= 50))) mode = 'own'
      idle = setTimeout(() => { if (mode === 'across') settle(); mode = ''; x = y = peak = turn = 0 }, 140)
      if (mode === 'own') return
      e.preventDefault()
      const dx = e.deltaX, dy = e.deltaY, wide = Math.abs(dx), tall = Math.abs(dy)
      let go = dx
      x += dx; y += dy
      if (!mode && Math.abs(x) > 16 && Math.abs(x) > 1.4 * Math.abs(y)) { mode = 'across'; go = x }
      else if (!mode && Math.abs(y) > 12 && Math.abs(y) > Math.abs(x)) mode = 'up'
      // Turning a corner part way is meant too, once it has clearly turned.
      const against = mode === 'up' ? wide > 2 * tall : mode === 'across' || mode === 'rest' ? tall > 2 * wide && tall > 3 : false
      turn = against ? turn + Math.max(wide, tall) : 0
      if (turn > 24) { if (mode === 'across') settle(); mode = mode === 'up' ? 'across' : 'up'; turn = peak = 0 }
      // While it comes to rest, any fresh push takes over again.
      if (mode === 'rest' && (wide > prev + 2 || dx * way < 0)) { mode = 'across'; peak = 0 }
      if (mode === 'across') {
        clearTimeout(back)
        b.style.scrollSnapType = 'none'
        way = go || way
        b.scrollLeft += go
        peak = Math.max(peak, wide)
        // The end of a fast swipe's glide is not waited for. A slow one stays with the hand.
        if (peak >= 20 && wide < 4 && wide <= prev) { mode = 'rest'; settle() }
      } else if (mode === 'up') b.scrollTop += dy
      prev = wide
    }
    b.addEventListener('wheel', wheel, { passive: false })
    return () => { b.removeEventListener('wheel', wheel); clearTimeout(idle); clearTimeout(back); b.style.scrollSnapType = '' }
  }, [col])
}

const GUTTER = 58
const SPAN = 35 // days drawn at once; scrolling near either end moves the run along
type Say = (day: string) => void

function Grid({ per, day, jump, actual, see }: { per: 1 | 7; day: string; jump: number; actual: boolean; see: Say }) {
  const s = useS()
  const { q } = useLoc()
  const phone = usePhone()
  const ms = useNow()
  const now = wall(ms, s.tz)
  const today = now.slice(0, 10)
  const box = useRef<HTMLDivElement>(null)
  const [wide, setWide] = useState(0)
  const cols = per === 1 ? 1 : Math.max(1, Math.min(7, Math.floor((wide - GUTTER) / (phone ? 128 : 148))))
  const col = Math.max(0, (wide - GUTTER) / cols)
  const want = per === 7 && cols === 7 ? weekOf(day, s.settings.week_start) : day
  const around = (d: string) => addDays(weekOf(d, s.settings.week_start), -14)
  const [base, setBase] = useState(() => around(day))
  const days = range(base, SPAN)
  const left = useRef({ day: want, part: 0 }) // the day at the left edge, and how much of it is past
  const r_ = useRange(base, days[SPAN - 1])
  const held = useRef(r_) // while another run loads, show what is known
  if (r_) held.current = r_
  const r = held.current
  const events = (r?.events ?? []).filter((e) => visible(s, e))
  const place = () => { if (box.current && col) box.current.scrollLeft = (daysBetween(base, left.current.day) + left.current.part) * col }
  useLayoutEffect(() => {
    const b = box.current!
    const head = b.querySelector<HTMLElement>('.calhead')!
    const fit = () => { setWide(b.clientWidth); b.style.setProperty('--head', head.offsetHeight + 'px') }
    const w = new ResizeObserver(fit)
    fit(); w.observe(b); w.observe(head)
    return () => w.disconnect()
  }, [])
  useLayoutEffect(() => {
    left.current = { day: want, part: 0 }
    const i = daysBetween(base, want)
    if (i < 7 || i > SPAN - 14) setBase(around(want))
    else place()
    see(want)
  }, [want, jump])
  useLayoutEffect(place, [base, col])
  useSwipe(box, col)
  const ready = col > 0
  useLayoutEffect(() => { if (ready) box.current!.scrollTop = (want <= today && today < addDays(want, cols) ? Math.max(0, mins(now.slice(11)) / 60 - 2) : 7) * HOUR }, [ready])
  const scrolled = () => {
    if (!col) return
    const x = box.current!.scrollLeft / col, i = Math.floor(x + 0.01)
    left.current = { day: addDays(base, i), part: Math.max(0, x - i) }
    const first = addDays(base, Math.round(x))
    see(first)
    if (x < 4 || x + cols > SPAN - 4) setBase(around(first))
  }
  const active = q.get('ev') ? q.get('ev')! + (q.get('orig') ?? '') : ''
  useEffect(() => { if (active) box.current?.querySelector('.event.on')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }) }, [active, col])
  const [drag, setDrag] = useState<Drag | null>(null)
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
    if (!d.moved) { setDrag(null); openEvent(d.ev!); return }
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
    <div className={'calgrid' + (per === 1 ? ' one' : '')} ref={box} onScroll={scrolled} style={{ '--days': SPAN, '--col': col + 'px', '--hour': HOUR + 'px' } as any}>
      <div className="calhead">
        <span />
        {days.map((d) => {
          const all: { key: string; el: ReactNode }[] = [
            ...events.filter((e) => e.all_day && e.date! <= d && e.end_date! >= d).map((e) => ({ key: e.event_id + e.original_start, el: <button type="button" className="allday" style={{ '--c': color(s, e) } as any} data-tip={e.title} onClick={() => openEvent(e)}>{e.title}</button> })),
            ...s.tasks.filter((t) => t.due_on === d && isOpen(t)).map((t) => ({ key: t.id, el: <button type="button" className="allday due" data-tip={`${t.title}\nDue ${t.due_time ? 'at ' + clock(t.due_time) : 'this day'}`} onClick={() => open(t.id)}><TypeIcon type="task" size={12} />{t.title}</button> }))]
          return <div key={d} className={d === today ? 'now' : ''}>
            <button type="button" className="plain" data-tip={per === 1 ? longDay(d) : 'Show just this day'} onClick={() => setQ({ at: d, cal: 'day' })}><small>{weekday(d)}</small> <b>{+d.slice(8)}</b></button>
            {(per === 1 || all.length <= 3 ? all : all.slice(0, 2)).map((x) => <Fragment key={x.key}>{x.el}</Fragment>)}
            {per === 7 && all.length > 3 && <button type="button" className="allday due" data-tip="Show just this day" onClick={() => setQ({ at: d, cal: 'day' })}>{all.length - 2} more</button>}
          </div>
        })}
      </div>
      <div className="calbody" style={{ height: 24 * HOUR }}>
        <div className="hours" aria-hidden><b style={{ top: (mins(now.slice(11)) / 60) * HOUR }}>{clock(now.slice(11))}</b>{Array.from({ length: 23 }, (_, i) => <span key={i} style={{ top: (i + 1) * HOUR, visibility: Math.abs((i + 1) * 60 - mins(now.slice(11))) < 12 ? 'hidden' : undefined }}>{clockShort(hhmm((i + 1) * 60))}</span>)}</div>
        <div className="daycols" onPointerMove={move} onPointerUp={drop} onPointerCancel={() => setDrag(null)}
          onPointerDown={(e) => { if (e.button || e.pointerType === 'touch' || drag) return; const p = at(e); const m = Math.floor(p.m / 30) * 30; e.currentTarget.setPointerCapture(e.pointerId); setDrag({ kind: 'new', day: p.day, a: m, b: m + 30, grab: m, moved: false }) }}
          onClick={(e) => { if ((e.nativeEvent as PointerEvent).pointerType === 'touch' && e.target instanceof Element && !e.target.closest('button')) { const p = at(e); const m = Math.floor(p.m / 30) * 30; setQ({ ev: 'new', at: `${p.day}T${hhmm(m)}`, to: stamp(p.day, m + 60) }) } }}
          onDragOver={(e) => { if (e.dataTransfer.types.includes('navi/task')) e.preventDefault() }}
          onDrop={(e) => { const id = e.dataTransfer.getData('navi/task'); if (!id) return; e.preventDefault(); const p = at(e); void block(s, id, p.day, snap(p.m)) }}>
          <i className="nowacross" style={{ top: (mins(now.slice(11)) / 60) * HOUR }} />
          {days.map((d) => (
            <div key={d} className={'daycol' + (d === today ? ' now' : '')}>
              {actual && r?.time.map((t) => {
                const a = wall(t.started_at, s.tz), b = wall(t.ended_at ?? Date.now(), s.tz)
                if (a.slice(0, 10) > d || b.slice(0, 10) < d) return null
                const x = a.slice(0, 10) < d ? 0 : mins(a.slice(11)), y = b.slice(0, 10) > d ? 1440 : mins(b.slice(11))
                return <i key={t.id} className="did" data-tip={`Did: ${entryName(s, t)}, ${dur(y - x)}`} style={{ top: (x / 60) * HOUR, height: Math.max(2, ((y - x) / 60) * HOUR), background: paintOf(s, t, 'bottom') }} />
              })}
              {boxes.filter((x) => x.day === d && !(drag?.ev && drag.moved && x.ev === drag.ev)).map((x) => (
                <button key={x.key} type="button" className={['event', x.ev.read_only && 'ro', x.b - x.a < 35 && 'short', active === x.ev.event_id + x.ev.original_start && 'on', Date.parse(x.ev.ends_at) <= ms ? 'past' : Date.parse(x.ev.starts_at) <= ms && 'current'].filter(Boolean).join(' ')} data-tip={[x.ev.title, sayWhen(s, x.ev), x.ev.location.startsWith('http') ? '' : x.ev.location, x.ev.done.length ? 'Did: ' + x.ev.done.map((o) => o.title).join(', ') : ''].filter(Boolean).join('\n')}
                  style={{ '--c': color(s, x.ev), '--lines': Math.max(1, Math.floor((((x.b - x.a) / 60) * HOUR - 24) / 17)), top: (x.a / 60) * HOUR, height: ((x.b - x.a) / 60) * HOUR - 2, '--h': ((x.b - x.a) / 60) * HOUR - 2 + 'px', left: `calc(${x.x * 100}% + ${actual && !x.lane ? 8 : 1}px)`, width: `calc(${100 * x.w}% - ${actual && !x.lane ? 11 : 4}px)` } as any}
                  onPointerDown={(e) => { if (x.ev.read_only) e.stopPropagation(); else grab(e, 'move', x) }} onClick={(e) => { if ((e.nativeEvent as PointerEvent).pointerType !== 'mouse' || x.ev.read_only || e.detail === 0) openEvent(x.ev) }}>
                  <span className="lbl"><b>{x.ev.title}</b><small>{clock(hhmm(x.a))}{x.ev.location && !x.ev.location.startsWith('http') ? `, ${x.ev.location}` : ''}</small></span>
                  {x.b - x.a >= 75 && x.ev.done.slice(0, Math.floor((((x.b - x.a) / 60) * HOUR - 56) / 17)).map((o) => <small key={o.id} className="diddo"><Check size={11} aria-hidden />{o.title}</small>)}
                  {!x.ev.read_only && <i className="grip" onPointerDown={(e) => grab(e, 'end', x)} />}
                </button>
              ))}
              {drag && drag.day === d && (drag.moved || drag.kind === 'new') && <div className="event ghost" style={{ '--c': drag.ev ? color(s, drag.ev) : 'var(--c0)', top: (drag.a / 60) * HOUR, height: ((drag.b - drag.a) / 60) * HOUR - 2, left: 1, right: 3 } as any}><b>{drag.ev?.title ?? 'New event'}</b><small>{clock(hhmm(drag.a))} to {clock(hhmm(drag.b % 1440))}</small></div>}
              {today === d && <i className="nowbar" style={{ top: (mins(now.slice(11)) / 60) * HOUR }} />}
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
  const [tray, setTray] = useState(() => localStorage.getItem('navi.tray') === '1')
  const [seen, setSeen] = useState(at) // the first day on show, which scrolling moves
  const [jump, setJump] = useState(0)
  const month = mode === 'month'
  const start = weekOf(at.slice(0, 8) + '01', s.settings.week_start)
  const r = useRange(month ? start : s.today, addDays(month ? start : s.today, 41))
  const events = (r?.events ?? []).filter((e) => visible(s, e))
  const to = (d: string) => { setQ({ at: d === s.today ? null : d }); setJump(jump + 1) }
  const shift = (k: number) => to(month ? addDays(at.slice(0, 8) + '01', k > 0 ? 32 : -1).slice(0, 8) + '01' : addDays(seen, k * (mode === 'day' ? 1 : 7)))
  const loose = s.tasks.filter((t) => (t.status === 'todo' || t.status === 'doing') && !events.some((e) => e.task_id === t.id && Date.parse(e.ends_at) > Date.now())).sort((a, b) => b.priority - a.priority || (a.due_on ?? '9').localeCompare(b.due_on ?? '9'))
  return (
    <div className="page calendar">
      <header className="pagehead"><div><h1>{mode === 'day' ? longDay(seen) : monthYear(month ? at : seen)}</h1></div>
        <div className="daynav">
          <Segments label="Show" value={mode} set={(v) => setQ({ cal: v, at: month ? q.get('at') : seen === s.today || (v === 'day' && seen <= s.today && s.today < addDays(seen, 7)) ? null : seen })} options={[['day', 'Day'], ['week', 'Week'], ['month', 'Month']]} />
          <Icon label="Earlier" onClick={() => shift(-1)}><ChevronLeft size={18} /></Icon><Button tip="Go back to today" small onClick={() => to(s.today)}>Today</Button><Icon label="Later" onClick={() => shift(1)}><ChevronRight size={18} /></Icon>
          {!phone && !month && <Button tip={tray ? 'Hide the side list' : 'Tasks to drag onto a day, logged time and which calendars show'} aria-expanded={tray} onClick={() => { setTray(!tray); localStorage.setItem('navi.tray', tray ? '0' : '1') }}><PanelRight size={16} />Side list</Button>}
          <Button tip="Add an event" kind="main" onClick={() => setQ({ ev: 'new', ...(mode === 'day' ? { at: seen } : {}) })}><Plus size={16} />Event</Button>
        </div></header>
      <Conflicts />
      <div className="calwrap">
        {month ? <Month start={start} month={at.slice(0, 7)} events={events} /> : <Grid key={mode} per={mode === 'day' ? 1 : 7} day={at} jump={jump} actual={actual} see={setSeen} />}
        {!phone && !month && tray && (
          <aside className="tray" aria-label="Side list"><Toggle label="Show what I did" hint="Logged time beside the plan" on={actual} set={(v) => { setActual(v); localStorage.setItem('navi.actual', v ? '1' : '0') }} />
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
          {es.slice(0, es.length > 4 ? 3 : 4).map((e) => <button key={e.event_id + e.original_start} type="button" className={'mev' + (e.all_day ? ' all' : '')} style={{ '--c': color(s, e) } as any} onClick={() => openEvent(e)}>{!e.all_day && <small>{clockShort(wall(e.starts_at, s.tz))}</small>}{e.title}</button>)}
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
  for (const e of r?.events ?? []) if (visible(s, e) && (!ids || (e.task_id && ids.has(e.task_id)))) items.push({ d: e.all_day ? (e.date! < s.today ? s.today : e.date!) : wall(e.starts_at, s.tz).slice(0, 10), t: e.all_day ? '' : wall(e.starts_at, s.tz).slice(11), text: e.title, run: () => openEvent(e), c: color(s, e) })
  for (const t of s.tasks) if (isOpen(t) && t.due_on && t.due_on <= addDays(s.today, 9) && (!ids || ids.has(t.id))) items.push({ d: t.due_on < s.today ? s.today : t.due_on, t: t.due_time ?? '', text: `${t.title} due`, run: () => open(t.id), c: 'var(--line2)' })
  items.sort((a, b) => a.d.localeCompare(b.d) || a.t.localeCompare(b.t))
  if (!items.length) return <p className="dim">Nothing coming up.</p>
  return <ul className="agenda small nodrag">{items.slice(0, 14).map((i, k) => <li key={k}><time>{k === 0 || items[k - 1].d !== i.d ? relDay(i.d, s.today) : ''}</time><i style={{ background: i.c }} /><button type="button" className="plain" onClick={i.run}><b>{i.text}</b> {i.t && <small>{clock(i.t)}</small>}</button></li>)}</ul>
}

// --- one event ---------------------------------------------------------------


export function EventDialog() {
  const s = useS()
  const { q } = useLoc()
  const id = q.get('ev')!
  const orig = q.get('orig')
  const { data } = useQuery<any>(id === 'new' ? null : `/events/${id}`)
  // moved: the appearance that was open may not be where it was.
  const close = (moved?: boolean) => id !== 'new' && !moved ? setQ({ edit: null }) : setQ({ ev: null, orig: null, to: null, task: null, edit: null, ...(q.get('at')?.includes('T') ? { at: q.get('at')!.slice(0, 10) === s.today ? null : q.get('at')!.slice(0, 10) } : {}) })
  if (id !== 'new' && !data) return null
  return <EventForm key={id + orig} id={id} orig={orig} data={data} close={close} at={q.get('at')} to={q.get('to')} task={q.get('task')} />
}

function EventForm({ id, orig, data, close, at, to, task }: { id: string; orig: string | null; data: any; close: (moved?: boolean) => void; at: string | null; to: string | null; task: string | null }) {
  const s = useS()
  const ov = data?.overrides?.find((o: any) => o.original_start === orig)
  const linked = s.tasks.find((t) => t.id === (task ?? data?.task_id))
  const [f, setF] = useState(() => {
    if (data) {
      // Opened from one repeat: show that repeat's time.
      const shift = orig && !ov && data.rrule ? Date.parse(orig) - Date.parse(data.starts_at) : 0
      const src = ov ?? data
      const a = wall(Date.parse(src.starts_at) + shift, s.tz), b = wall(Date.parse(src.ends_at) + shift, s.tz)
      return { title: src.title, all: data.all_day, a: data.all_day ? a.slice(0, 10) : a, b: data.all_day ? addDays(b.slice(0, 10), -1) : b, rrule: data.rrule as string, location: src.location, notes: src.notes, reminders: (data.reminders ?? []) as string[] }
    }
    const civil = wall(Date.now(), s.tz).slice(0, 10)
    const day = at?.slice(0, 10) ?? linked?.due_on ?? civil
    const next = hhmm(Math.min(23, Math.floor(mins(wall(Date.now(), s.tz).slice(11)) / 60) + 1) * 60)
    const a = at?.includes('T') ? at : `${day}T${day === civil ? next : '09:00'}`
    return { title: linked?.title ?? '', all: false, a, b: to ?? stamp(a.slice(0, 10), mins(a.slice(11)) + (linked?.estimate_minutes || 60)), rrule: '', location: '', notes: '', reminders: ['m:10'] }
  })
  const [scope, setScope] = useState<'one' | 'all'>('one')
  const ro = data?.read_only
  const start = (a: string) => {
    const keep = f.all ? daysBetween(f.a, f.b) : toUTC(f.b, s.tz) - toUTC(f.a, s.tz)
    setF({ ...f, a, b: f.all ? addDays(a, keep) : wall(toUTC(a, s.tz) + Math.max(0, keep), s.tz) })
  }
  const save = async () => {
    const one = data?.rrule && orig && scope === 'one'
    const body: any = { title: f.title, location: f.location, notes: f.notes }
    if (!one) Object.assign(body, { all_day: f.all, rrule: f.rrule, reminders: f.reminders.filter((r) => !f.all || !r.startsWith('m:')) })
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
    if (await act(data ? 'PATCH' : 'POST', data ? `/events/${id}${one ? '?original=' + encodeURIComponent(orig!) : ''}` : '/events', body)) close(!data || (!one && !!data.rrule))
  }
  const remove = async () => {
    const one = data.rrule && orig && scope === 'one'
    if (await act('DELETE', `/events/${id}${one ? '?original=' + encodeURIComponent(orig!) : ''}`)) { close(true); toast(one ? 'Removed this one' : 'Event deleted') }
  }
  return (
    <Dialog title={data ? (ro ? 'Event' : 'Edit event') : 'New event'} close={() => close()}>
      <form onSubmit={(e) => { e.preventDefault(); void save() }}>
        {ro && <p className="note">This is on a calendar Navi only reads. Change it where it was made.</p>}
        <fieldset disabled={ro}>
          <Field label="Title"><input value={f.title} required autoFocus={!data} onChange={(e) => setF({ ...f, title: e.target.value })} /></Field>
          <div className="two"><Field label="Starts"><Moment kind={f.all ? 'date' : 'both'} timed required label="Starts" value={f.a} set={start} /></Field>
            <Field label="Ends"><Moment kind={f.all ? 'date' : 'both'} timed required label="Ends" min={f.a} value={f.b} set={(b) => setF({ ...f, b })} /></Field></div>
          {!(data?.rrule && scope === 'one') && <>
            <Toggle label="All day" on={f.all} set={(all) => setF({ ...f, all, a: all ? f.a.slice(0, 10) : f.a.slice(0, 10) + 'T09:00', b: all ? f.b.slice(0, 10) : f.b.slice(0, 10) + 'T10:00' })} />
            <Field label="Repeats"><RepeatPick rule={f.rrule} due={f.a.slice(0, 10)} set={(rrule) => setF({ ...f, rrule })} /></Field>
            <Group label="Reminders"><Reminders rules={f.reminders.filter((r) => !f.all || !r.startsWith('m:'))} date={f.a.slice(0, 10)} time={f.all ? null : f.a.slice(11)} set={(reminders) => setF({ ...f, reminders })} /></Group></>}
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
