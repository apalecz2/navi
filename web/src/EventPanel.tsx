import { Bell, CalendarDays, Check, Clock, MapPin, Pencil, Plus, Repeat, Video, X } from 'lucide-react'
import { Fact, Facts, Prose } from './Doing'
import { clock, daysBetween, dur, entryMinutes, index, longDay, relDay, shortDay, wall } from './lib'
import { Finder, isOpen, openObject, TypeIcon, useTaskStatus } from './parts'
import { eventLogged, wentAsPlanned } from './Spent'
import { sayReminder, sayRepeat } from './repeat'
import { open, setQ, useLoc } from './router'
import { act, setTask, useQuery, useRange, useS } from './store'
import type { Instance, State, Task } from './types'
import { Button, Icon, Tick, useNow } from './ui'

/** When an event is, in words. */
export function sayWhen(s: State, e: Instance): string {
  if (e.all_day) return e.date === e.end_date ? 'All day' : `All day, until ${shortDay(e.end_date!)}`
  const a = wall(e.starts_at, s.tz), b = wall(e.ends_at, s.tz)
  return `${clock(a)} to ${daysBetween(a.slice(0, 10), b.slice(0, 10)) > 0 && b.slice(11) !== '00:00' ? shortDay(b.slice(0, 10)) + ' ' : ''}${clock(b)}, ${dur((Date.parse(e.ends_at) - Date.parse(e.starts_at)) / 6e4)}`
}
/** Where now falls against an event: how long until it, or how much is left. */
export function sayNow(e: Instance, now: number): { on: boolean; text: string } {
  if (e.all_day) return { on: false, text: '' }
  const a = Date.parse(e.starts_at), b = Date.parse(e.ends_at)
  if (now >= a && now < b) return { on: true, text: `Now, ${dur(Math.ceil((b - now) / 6e4))} left` }
  return { on: false, text: a > now && a - now < 12 * 36e5 ? `In ${dur(Math.ceil((a - now) / 6e4))}` : '' }
}
/** Tasks ticked off while an event was on, or just after. */
export const tickedDuring = (s: State, e: Instance) => e.all_day ? [] : s.tasks.filter((t) => t.status === 'done' && t.completed_at && t.completed_at >= e.starts_at && Date.parse(t.completed_at) <= Date.parse(e.ends_at) + 15 * 6e4)

const link = (e: Instance, object_id: string, on: boolean) => act('POST', `/events/${e.event_id}/done`, { original_start: e.repeats ? e.original_start : '', object_id, on })

export function EventPanel() {
  const { q } = useLoc()
  const orig = q.get('orig')
  const { data: e, error } = useQuery<Instance>(`/events/${q.get('ev')}/on${orig ? `?original=${encodeURIComponent(orig)}` : ''}`)
  const close = () => setQ({ ev: null, orig: null })
  return (
    <aside className="panel" aria-label={e?.title ?? 'Event'} onKeyDown={(k) => { if (k.key === 'Escape' && !(k.target as Element).closest('input,textarea,select')) close() }}>
      <header><span className="kind"><CalendarDays size={15} aria-hidden />Event</span><span className="grow" />
        {e && !e.read_only && <Button small tip="Change its name, time, repeats, reminders and notes, or delete it" onClick={() => setQ({ edit: '1' })}><Pencil size={13} />Edit</Button>}
        <Icon label="Close" onClick={close}><X size={18} /></Icon></header>
      {e ? <div className="panelbody"><EventView e={e} /></div> : <p className="dim">{error ? 'This event was moved or removed.' : 'Loading'}</p>}
    </aside>
  )
}

function EventView({ e }: { e: Instance }) {
  const s = useS()
  const now = useNow()
  const at = sayNow(e, now)
  const day = e.all_day ? e.date! : wall(e.starts_at, s.tz).slice(0, 10)
  const web = [e.location, e.notes].map((x) => x.match(/https?:\/\/[^\s<>"]+/)?.[0]).find(Boolean)
  const calls = web && /zoom\.|meet\.google|teams\.|webex|whereby|facetime/.test(web)
  const cal = s.calendars.find((c) => c.id === e.calendar_id)
  const booked = s.tasks.find((t) => t.id === e.task_id)
  const rows = [...(booked && !e.done.some((d) => d.id === booked.id) ? [{ id: booked.id, booked: true }] : []), ...e.done.map((d) => ({ id: d.id, booked: false }))]
  const maybe = tickedDuring(s, e).filter((t) => !rows.some((r) => r.id === t.id))
  return <>
    <h2 className="title">{e.title}</h2>
    {at.text && <p className={'when-now' + (at.on ? ' on' : '')}>{at.text}</p>}
    <Facts>
      <Fact icon={<Clock size={15} />}>{Math.abs(daysBetween(s.today, day)) <= 1 ? relDay(day, s.today) : longDay(day)}<br />{sayWhen(s, e)}</Fact>
      {e.repeats && <Fact icon={<Repeat size={15} />}>{sayRepeat(e.rrule, day).replace(/^./, (c) => c.toUpperCase())}</Fact>}
      {e.location && !e.location.startsWith('http') && <Fact icon={<MapPin size={15} />}>{e.location}</Fact>}
      {e.reminders.length > 0 && <Fact icon={<Bell size={15} />}>Reminds you {e.reminders.map((x) => sayReminder(x).replace(/^(At|That|The) /, (w) => w.toLowerCase())).join(', ')}</Fact>}
      {cal && s.calendars.length > 1 && <Fact icon={<CalendarDays size={15} />}>{cal.name}{e.read_only && ', which Navi only reads'}</Fact>}
    </Facts>
    {web && <div className="acts big"><a className="btn main" href={web} target="_blank" rel="noreferrer noopener" data-tip="Open the link in a new tab"><Video size={16} />{calls ? 'Join' : 'Open the link'}</a></div>}
    <Prose text={e.notes} />
    <section><h3>What you did{e.repeats ? ' this time' : ''}</h3>
      {rows.map((r) => <Did key={r.id} e={e} id={r.id} booked={r.booked} />)}
      {maybe.length > 0 && <div className="suggest"><p className="dim">Ticked off around then. Add?</p>{maybe.map((t) => <button key={t.id} type="button" className="chip" data-tip="Link it to this event" onClick={() => link(e, t.id, true)}><Plus size={12} />{t.title}</button>)}</div>}
      <Finder label="Link a task or habit" types={['task', 'habit', 'note']} not={rows.map((r) => r.id)} pick={(o) => link(e, o.id, true)}
        make={day === s.today ? { text: 'as a task you did', run: async (title) => { const o = await act('POST', '/objects', { type: 'task', title, place: {}, task: { status: 'done' } }); if (o) await link(e, o.id, true) } } : undefined} />
    </section>
    {!e.all_day && Date.parse(e.ends_at) <= now && <EventTime e={e} day={day} />}
  </>
}

function EventTime({ e, day }: { e: Instance; day: string }) {
  const s = useS()
  const r = useRange(day, wall(e.ends_at, s.tz).slice(0, 10))
  if (!r) return null
  const mine = r.time.filter((t) => t.event_id === e.event_id && t.event_start === (e.repeats ? e.original_start : ''))
  if (mine.length) return <section><h3>Time</h3>{mine.map((t) => <button key={t.id} type="button" className="plain hit" data-tip="Change this block of time" onClick={() => setQ({ time: t.id, on: day })}><Clock size={15} />{dur(entryMinutes(t))} logged<small>{clock(wall(t.started_at, s.tz))} to {clock(wall(t.ended_at!, s.tz))}</small></button>)}</section>
  if (eventLogged(e, r.time)) return null
  return <section><h3>Time</h3><div className="acts"><Button tip="Log it at the time it was booked for" kind="main" onClick={() => wentAsPlanned(e)}><Check size={15} />Went as planned</Button>
    <Button tip="Say what the time really went on, or when" onClick={() => setQ({ time: 'new', mix: '1', from: '1', a: wall(e.starts_at, s.tz), b: wall(e.ends_at, s.tz) })}>It went differently</Button></div></section>
}

function Did({ e, id, booked }: { e: Instance; id: string; booked: boolean }) {
  const s = useS()
  const o = index(s.objects).by.get(id)
  const t = s.tasks.find((x) => x.id === id)
  const title = o?.title ?? e.done.find((d) => d.id === id)?.title ?? ''
  return <div className="linkrow">{t ? <TaskTick t={t} /> : o && <TypeIcon type={o.type} />}
    <button type="button" className="plain" data-tip="Open details" onClick={() => (o ? openObject(o) : open(id))}>{title}{booked && <small>Time set aside for it</small>}</button>
    {!booked && <Icon label={`Unlink ${title}`} onClick={() => link(e, id, false)}><X size={13} /></Icon>}</div>
}
function TaskTick({ t }: { t: Task }) {
  const on = !isOpen({ ...t, status: useTaskStatus(t) })
  return <Tick size={22} status={on ? 'completed' : 'open'} label={t.title} onClick={() => setTask(t.id, on ? 'todo' : 'done')} />
}
