import { startOf } from '../phases'
import { ArrowRight, ChevronLeft, ChevronRight, MapPin, Plus, Shuffle } from 'lucide-react'
import { Fragment, useState } from 'react'
import { sayNow } from '../EventPanel'
import { Planned } from '../Spent'
import { addDays, clock, colorOf, dur, index, longDay, mins, paint, relDay, toUTC, wall, within } from '../lib'
import { dayOf, HabitRow, isFlexible, isOpen, paused, startTimer, TaskAdd, TaskRow } from '../parts'
import { go, open, openEvent, setQ, useLoc } from '../router'
import { act, setDay, setTask, useQuery, useRange, useS } from '../store'
import type { Habit, Instance, Note, Task, TimeEntry, Tracker } from '../types'
import { Button, Edit, Empty, Icon, useNow } from '../ui'
import { DayStrip } from './Time'

export function useDay(date: string, scope?: string | null) {
  const s = useS()
  const r = useRange(date, date)
  const inside = within(index(s.objects), scope)
  const days = r?.habit_days ?? []
  const has = (id: string) => !inside || inside.has(id)
  const habits = s.habits.filter((h) => has(h.id))
  const fixed = habits.filter((h) => !isFlexible(h) && days.some((d) => d.item_id === h.id))
    .sort((a, b) => (days.find((d) => d.item_id === a.id)!.starts_at < days.find((d) => d.item_id === b.id)!.starts_at ? -1 : 1))
  // A flexible habit stays on the list all week until its count is met, not
  // only on the days that were drawn for it.
  const flexible = habits.filter((h) => isFlexible(h) && !paused(h, s) && (days.some((d) => d.item_id === h.id && d.status !== 'open') || (date === s.today && h.stats.week_done < h.stats.week_target)))
  const tasks = s.tasks.filter((t) => has(t.id) && (isOpen(t)
    ? date === s.today ? (t.focus_on && t.focus_on <= date) || (t.due_on && t.due_on <= date) || t.status === 'doing' : t.focus_on === date || t.due_on === date
    : t.status === 'done' && !!t.completed_at && wall(Date.parse(t.completed_at) - s.settings.day_start_hour * 36e5, s.tz).slice(0, 10) === date))
    .sort((a, b) => +!isOpen(a) - +!isOpen(b) || b.priority - a.priority || (a.due_on ?? '9').localeCompare(b.due_on ?? '9'))
  const events = (r?.events ?? []).filter((e) => s.calendars.find((c) => c.id === e.calendar_id)?.visible !== false)
  return { r, days, habits, fixed, flexible, tasks, events }
}

export function Today() {
  const s = useS()
  const { q } = useLoc()
  const date = q.get('date') ?? s.today
  const isToday = date === s.today
  const d = useDay(date)
  const to = (n: number) => { const x = addDays(date, n); setQ({ date: x === s.today ? null : x }) }
  const all = [...d.fixed, ...d.flexible]
  const done = all.filter((h) => dayOf(d.days, h.id, date).status === 'completed').length + d.tasks.filter((t) => !isOpen(t)).length
  const total = all.length + d.tasks.length
  const groups: [string, Habit[]][] = [['Morning', []], ['Afternoon', []], ['Evening', []]]
  for (const h of d.fixed) {
    const m = mins(wall(d.days.find((x) => x.item_id === h.id)!.starts_at, s.tz).slice(11))
    groups[m < 12 * 60 && m >= 240 ? 0 : m >= 240 && m < 17 * 60 ? 1 : 2][1].push(h)
  }
  groups.push(['Any time', d.flexible])
  return (
    <div className="page today">
      <header className="pagehead">
        <div><h1>{isToday ? longDay(date) : `${longDay(date)}`}</h1>
          {total > 0 && <p className="progress"><meter min={0} max={total} value={done} aria-label="Done today" /> {done} of {total} done</p>}</div>
        <div className="daynav">
          <Icon label="Day before" onClick={() => to(-1)}><ChevronLeft size={18} /></Icon>
          {!isToday && <Button tip="Go back to today" small onClick={() => setQ({ date: null })}>Today</Button>}
          <Icon label="Day after" onClick={() => to(1)}><ChevronRight size={18} /></Icon>
        </div>
      </header>
      {isToday && <Next day={d} />}
      <div className="cols">
        <div className="col">
          <section aria-labelledby="h-habits">
            <h2 id="h-habits">Habits</h2>
            {s.paused_until && Date.parse(s.paused_until) > Date.now() && <p className="note">Everything is paused until {relDay(wall(s.paused_until, s.tz).slice(0, 10), s.today)}. <button className="link" onClick={() => act('POST', '/pause', {})}>Resume</button></p>}
            {!d.r ? <div className="skeleton" /> : all.length === 0 ? <Empty action={<Button tip="Add something that repeats" small onClick={() => setQ({ add: 'habit' })}><Plus size={14} />Add a habit</Button>}>Nothing repeats on this day.</Empty>
              : groups.filter(([, hs]) => hs.length).map(([name, hs]) => (
                <div key={name}><h3>{name}</h3>{hs.map((h) => <HabitRow key={h.id} h={h} date={date} days={d.days} logs={d.r?.step_logs} />)}</div>
              ))}
          </section>
          <section aria-labelledby="h-tasks">
            <h2 id="h-tasks">Tasks</h2>
            {d.tasks.map((t) => <TaskRow key={t.id} t={t} where />)}
            {isToday && <TaskAdd today placeholder="Add a task, like: call the bank 2pm !2" autoFocus={q.get('add') === '1'} />}
            {isToday && <Suggest have={d.tasks} />}
          </section>
        </div>
        <div className="col">
          <Schedule events={d.events} date={date} />
          <section aria-labelledby="h-time">
            <h2 id="h-time">Time</h2>
            {d.r && <DayStrip date={date} entries={d.r.time} />}
            {d.r && <Planned r={d.r} />}
            {isToday && d.r && <CatchUp time={d.r.time} />}
            {isToday && !s.timer && <QuickTimers />}
          </section>
          <Numbers date={date} />
          <JournalBox date={date} />
        </div>
      </div>
    </div>
  )
}

/** The one thing to do now. A list is easy to ignore; a single button is less so. */
function Next({ day }: { day: ReturnType<typeof useDay> }) {
  const s = useS()
  const now = wall(useNow(), s.tz).slice(11)
  const [skip, setSkip] = useState<string[]>([])
  if (!day.r) return null
  const open_ = (h: Habit) => (dayOf(day.days, h.id, s.today).status ?? 'open') === 'open' && !skip.includes(h.id)
  const at = (h: Habit) => wall(day.days.find((x) => x.item_id === h.id)!.starts_at, s.tz).slice(11)
  const ev = day.events.find((e) => !e.all_day && wall(e.starts_at, s.tz).slice(0, 10) === s.today && mins(wall(e.starts_at, s.tz).slice(11)) - mins(now) <= 30 && mins(wall(e.starts_at, s.tz).slice(11)) >= mins(now))
  const habit = day.fixed.find((h) => open_(h) && at(h) <= now) ?? null
  const task = day.tasks.find((t) => isOpen(t) && t.status !== 'waiting' && !skip.includes(t.id)) ?? null
  const later = day.flexible.find(open_) ?? day.fixed.find(open_) ?? null
  const pick: { h?: Habit; t?: Task } | null = habit ? { h: habit } : task ? { t: task } : later ? { h: later } : null
  if (!pick && !ev) {
    return day.fixed.length + day.flexible.length + day.tasks.length > 0 && !skip.length
      ? <div className="next clear"><p><b>That is everything for today.</b> Anything else is extra.</p></div> : null
  }
  const id = (pick?.h ?? pick?.t)?.id
  const h = pick?.h
  const title = h?.title ?? pick?.t?.title
  const why = h ? h.stats.miss_run >= 2 && h.attrs.tiny ? `Just ${h.attrs.tiny} is enough` : h.attrs.why || (h.stats.streak > 1 ? `Keeps ${h.stats.streak} ${h.stats.streak_unit}s going` : h.attrs.tiny ? `Or just ${h.attrs.tiny}` : '') : pick?.t?.estimate_minutes ? `About ${dur(pick.t.estimate_minutes)}` : ''
  const steps = h?.steps.some((x) => x.kind !== 'check' || x.seconds)
  return (
    <section className="next" aria-label="Next up" style={{ '--tint': colorOf(index(s.objects), id) } as any}>
      {ev && <p className="soon">{ev.title} at {clock(wall(ev.starts_at, s.tz))}{ev.location && `, ${ev.location}`}</p>}
      {pick && <>
        <div><small>Next up</small><strong><button className="plain" data-tip="Open details" onClick={() => open(id!)}>{title}</button></strong>{why && <p>{why}</p>}</div>
        <div className="acts">
          {steps ? <Button tip="Open its steps with timers" kind="main" onClick={() => go(startOf(h!))}>Start<ArrowRight size={16} /></Button>
            : <Button tip="Mark it done" kind="main" onClick={() => (h ? setDay(h.id, s.today, 'completed') : setTask(pick.t!.id, 'done'))}>Done</Button>}
          {s.timer?.object_id !== id && !steps && <Button tip="Time how long you spend on it" onClick={() => startTimer({ object_id: id })}>Start timer</Button>}
          <Button tip="Show me something else for now" kind="quiet" onClick={() => setSkip([...skip, id!])}>Later</Button>
        </div>
      </>}
    </section>
  )
}

function Suggest({ have }: { have: Task[] }) {
  const s = useS()
  const blocked = new Set(s.links.filter((l) => l.relation === 'blocks' && s.tasks.some((t) => t.id === l.from_id && isOpen(t))).map((l) => l.to_id))
  const pool = s.tasks.filter((t) => (t.status === 'todo' || t.status === 'doing') && !have.some((x) => x.id === t.id) && !blocked.has(t.id))
    .sort((a, b) => (a.due_on ?? '9999').localeCompare(b.due_on ?? '9999') || b.priority - a.priority || a.created_at.localeCompare(b.created_at)).slice(0, 3)
  if (!pool.length || have.filter(isOpen).length >= 5) return null
  return (
    <div className="suggest"><h3>Could pull into today</h3>
      {pool.map((t) => <button key={t.id} type="button" className="chip" data-tip="Put it on today's list" onClick={() => act('PATCH', `/tasks/${t.id}`, { focus_on: s.today })}><Plus size={12} />{t.title}</button>)}
    </div>
  )
}

function Schedule({ events, date }: { events: Instance[]; date: string }) {
  const s = useS()
  const now = useNow()
  const busy = events.some((e) => sayNow(e, now).on)
  const next = events.findIndex((e) => !e.all_day && Date.parse(e.starts_at) > now)
  // Between events, a line says where the day has got to.
  const line = date !== s.today || busy || !events.some((e) => !e.all_day) ? -1 : next < 0 ? events.length : next
  return (
    <section aria-labelledby="h-sched">
      <h2 id="h-sched">Calendar <Icon label="Add an event" onClick={() => setQ({ ev: 'new', at: date })}><Plus size={16} /></Icon></h2>
      {events.length === 0 ? <p className="dim">Nothing booked.</p> : (
        <ul className="agenda">
          {events.map((e, i) => {
            const at = sayNow(e, now), past = !e.all_day && Date.parse(e.ends_at) <= now
            return <Fragment key={e.event_id + e.original_start}>
              {i === line && <NowLine now={now} next={e} />}
              <li className={past ? 'past' : at.on ? 'current' : ''} aria-current={at.on ? 'time' : undefined}>
                <time>{e.all_day ? 'All day' : clock(wall(e.starts_at, s.tz))}</time>
                <i style={{ background: paint(s.calendars.find((c) => c.id === e.calendar_id)?.color) }} />
                <button type="button" className="plain" data-tip="Open details" onClick={() => openEvent(e)}><b>{e.title}</b>
                  {at.on && <strong>{at.text}</strong>}
                  <small>{[!e.all_day && (at.on ? `until ${clock(wall(e.ends_at, s.tz))}` : dur((Date.parse(e.ends_at) - Date.parse(e.starts_at)) / 6e4)), i === next && busy && at.text.toLowerCase(), !e.location.startsWith('http') && e.location].filter(Boolean).join(' · ')}</small>
                  {at.on && <meter min={0} max={1} value={(now - Date.parse(e.starts_at)) / (Date.parse(e.ends_at) - Date.parse(e.starts_at))} aria-label="How far through" />}</button>
                {e.location.startsWith('http') ? <a href={e.location} target="_blank" rel="noreferrer noopener">Join</a> : e.location && <MapPin size={14} aria-hidden />}
              </li>
            </Fragment>
          })}
          {line === events.length && <NowLine now={now} />}
        </ul>
      )}
    </section>
  )
}

function NowLine({ now, next }: { now: number; next?: Instance }) {
  const s = useS()
  return <li className="nowrow"><time>{clock(wall(now, s.tz))}</time><i /><span>{next ? `Free for ${dur(Math.ceil((Date.parse(next.starts_at) - now) / 6e4))}` : 'Nothing more today'}</span></li>
}

/** A stretch with no record is an offer, not a hole: tap what went into it. */
function CatchUp({ time }: { time: TimeEntry[] }) {
  const s = useS()
  const now = useNow()
  if (s.timer) return null
  const last = Math.max(0, ...time.map((t) => (t.ended_at ? Date.parse(t.ended_at) : now)))
  const from = last || toUTC(`${s.today}T${s.settings.morning_at}`, s.tz)
  if (now - from < 20 * 6e4) return null
  return <Button small tip="Tap what you did, roughly. It is split up for you." onClick={() => setQ({ time: 'new', mix: '1', a: wall(from, s.tz), b: wall(now, s.tz) })}><Shuffle size={14} />Fill in since {clock(wall(from, s.tz))}</Button>
}

function QuickTimers() {
  const s = useS()
  return <div className="chips">{s.categories.filter((c) => !c.archived && c.name !== 'Sleep').slice(0, 6).map((c) => (
    <button key={c.id} type="button" className="chip" data-tip={`Start timing ${c.name}`} onClick={() => startTimer({ category_id: c.id })}><i className="dot" style={{ background: paint(c.color) }} />{c.name}</button>
  ))}</div>
}

function Numbers({ date }: { date: string }) {
  const s = useS()
  if (!s.trackers.length) return null
  return (
    <section aria-labelledby="h-num"><h2 id="h-num">Numbers</h2>
      {s.trackers.map((t) => <TrackerInput key={t.id} t={t} date={date} />)}
    </section>
  )
}
export function TrackerInput({ t, date }: { t: Tracker; date: string }) {
  const v = t.logs?.find((l) => l.on_date === date)
  const last = t.logs?.filter((l) => l.on_date < date).at(-1)
  const save = (x: string) => {
    const n = x.trim() === '' ? null : Number(x.replace(',', '.'))
    if (n !== null && Number.isNaN(n)) return
    void act('POST', `/trackers/${t.id}/log`, { date, value: n, note: '' })
  }
  return (
    <div className="row"><button type="button" className="plain grow" onClick={() => open(t.id)}><b>{t.title}</b>{last && <small>Last {last.value} {t.unit}</small>}</button>
      <Edit className="num nodrag" inputMode="decimal" value={v ? String(v.value) : ''} save={save} aria-label={`${t.title} for this day`} placeholder="–" />{t.unit && <small className="unit">{t.unit}</small>}</div>
  )
}

function JournalBox({ date }: { date: string }) {
  const { data } = useQuery<Note | null>(`/journal/${date}`)
  const [v, setV] = useState('')
  const add = async () => {
    const text = v.trim()
    if (!text) return
    setV('')
    const n = await act<Note>('POST', `/journal/${date}`)
    if (!n || !(await act('PUT', `/notes/${n.id}`, { body: n.body ? `${n.body}\n\n${text}` : text, base: n.body }))) setV(text)
  }
  const openIt = async () => { const n = data ?? (await act<Note>('POST', `/journal/${date}`)); if (n) open(n.id) }
  return (
    <section aria-labelledby="h-journal"><h2 id="h-journal">Journal <button className="link" onClick={openIt}>{data ? 'Open' : 'Write more'}</button></h2>
      {data?.body && <p className="excerpt">{data.body.slice(0, 400)}</p>}
      <form className="add" onSubmit={(e) => { e.preventDefault(); void add() }}><input value={v} onChange={(e) => setV(e.target.value)} placeholder="One line about today" aria-label="One line about today" /></form>
    </section>
  )
}

/** Today at the size of a card on the map. */
export function TodayCard({ scope }: { scope: string | null }) {
  const s = useS()
  const d = useDay(s.today, scope)
  const none = d.r && !d.fixed.length && !d.flexible.length && !d.tasks.length
  return (
    <div className="card-list">
      {none && <p className="dim">Nothing here for today.</p>}
      {[...d.fixed, ...d.flexible].map((h) => <HabitRow key={h.id} h={h} date={s.today} days={d.days} logs={d.r?.step_logs} compact />)}
      {d.tasks.map((t) => <TaskRow key={t.id} t={t} />)}
      <TaskAdd today parent={scope} />
    </div>
  )
}
