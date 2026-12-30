import { ArrowDownRight, CalendarDays, CircleDot, Flag, FileText, Folder, Hash, Layers, LayoutGrid, MoreHorizontal, Play, Repeat, Shapes, Square, SquareCheck, Target, Timer, Type, Plus } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { startOf } from './phases'
import { capture } from './capture'
import { sayRepeat } from './repeat'
import { wall, clock, colorOf, containers, dur, entryMinutes, index, isContainer, nowIn, pathOf, plural, relDay, relDayIn } from './lib'
import { go, open, setQ } from './router'
import { act, setDay, setTask, taskStatus, useRange, useS, useStore } from './store'
import type { Habit, HabitDay, Obj, ObjType, State, Step, StepLog, Task, TimeEntry } from './types'
import { Icon, Menu, Tick, useNow } from './ui'

export const typeName: Record<ObjType, string> = { area: 'Area', project: 'Project', habit: 'Habit', task: 'Task', goal: 'Goal', note: 'Note', tracker: 'Tracker', text: 'Text', shape: 'Shape', view: 'View', shortcut: 'Shortcut' }
const icons: Record<ObjType, any> = { area: Layers, project: Folder, habit: Repeat, task: SquareCheck, goal: Target, note: FileText, tracker: Hash, text: Type, shape: Shapes, view: LayoutGrid, shortcut: ArrowDownRight }
export const TypeIcon = ({ type, size = 15 }: { type: ObjType; size?: number }) => { const I = icons[type] ?? CircleDot; return <I size={size} aria-hidden /> }

export const isOpen = (t: Task) => t.status !== 'done' && t.status !== 'dropped'
/** Is this habit paused on a day? */
export const paused = (h: Habit, s: State) => [h.paused_until, s.paused_until].some((u) => u && Date.parse(u) > Date.now())
export const isFlexible = (h: Habit) => h.schedule.kind === 'fuzzy'

/** Rows for one habit on one day, folded to a single status. */
export function dayOf(days: HabitDay[], id: string, date: string) {
  const rows = days.filter((d) => d.item_id === id && d.date === date)
  const done = rows.filter((d) => d.status === 'completed').length
  const status = !rows.length ? null : done === rows.length || (done && !rows.some((d) => d.status === 'open')) ? 'completed' : rows.find((d) => d.status === 'open') ? 'open' : rows.some((d) => d.status === 'missed') ? 'missed' : 'skipped'
  return { rows, done, status } as const
}

export function openObject(o: Obj) {
  if (isContainer(o.type)) go('/map/' + o.id)
  else open(o.id)
}

/** Finds a thing by name as you type; make offers to add what was typed instead. */
export function Finder({ label, types, not = [], pick, make }: { label: string; types: ObjType[]; not?: string[]; pick: (o: Obj) => void; make?: { text: string; run: (title: string) => void } }) {
  const s = useS()
  const ix = index(s.objects)
  const [v, setV] = useState('')
  const q = v.trim().toLowerCase()
  const doneAt = (id: string) => s.tasks.find((t) => t.id === id)?.completed_at ?? ''
  const hits = q ? s.objects.filter((o) => types.includes(o.type) && !not.includes(o.id) && o.title.toLowerCase().includes(q))
    .sort((a, b) => +b.title.toLowerCase().startsWith(q) - +a.title.toLowerCase().startsWith(q) || doneAt(b.id).localeCompare(doneAt(a.id))).slice(0, 6) : []
  const take = (o?: Obj) => { if (o) pick(o); else if (make && q) make.run(v.trim()); else return; setV('') }
  return (
    <div className="linkadd"><input value={v} aria-label={label} placeholder={label} onChange={(e) => setV(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); take(hits[0]) } if (e.key === 'Escape' && v) { e.stopPropagation(); setV('') } }} />
      {hits.map((o) => <button key={o.id} type="button" className="hit" onClick={() => take(o)}><TypeIcon type={o.type} />{o.title}<small>{pathOf(ix, o.parent_id).map((p) => p.title).join(' / ')}</small></button>)}
      {q && make && <button type="button" className="hit" onClick={() => take()}><Plus size={15} />Add “{v.trim()}” {make.text}</button>}</div>
  )
}

// --- habits ------------------------------------------------------------------

export function habitNote(h: Habit): string {
  const st = h.stats
  if (isFlexible(h) && st.week_target) return `${st.week_done} of ${st.week_target} this week`
  if (st.streak > 1) return `${plural(st.streak, st.streak_unit || 'day')} in a row`
  if (st.miss_run >= 2 && h.attrs.tiny) return `Small version counts: ${h.attrs.tiny}`
  return ''
}

export function HabitRow({ h, date, days, logs, compact, dense }: { h: Habit; date: string; days: HabitDay[]; logs?: StepLog[]; compact?: boolean; dense?: boolean }) {
  const s = useS()
  const ix = index(s.objects)
  const [show, setShow] = useState(false)
  const d = dayOf(days, h.id, date)
  const status = d.status ?? 'open'
  const at = d.rows[0] && !isFlexible(h) && !dense ? clock(wallOf(d.rows[0].starts_at, s)) : ''
  const strength = h.steps.some((x) => x.kind !== 'check' || x.seconds)
  const doneSteps = h.steps.filter((x) => stepDone(x, d.rows, logs)).length
  const note = habitNote(h)
  const mark = (st: 'completed' | 'skipped' | 'missed' | 'open') => setDay(h.id, date, st)
  return (
    <div className={`row habit ${status}`} data-habit={h.title}>
      <Tick status={status} color={colorOf(ix, h.id)} label={h.title} partial={d.rows.length > 1 ? `${d.done}/${d.rows.length}` : undefined}
        onClick={() => { mark(status === 'open' ? 'completed' : 'open') }} />
      <button type="button" className="grow plain" data-tip="Open details" onClick={() => open(h.id, date === s.today ? null : date)}>
        <b>{h.title}</b>
        {!compact && (at || note) && <small>{[at, note].filter(Boolean).join(' · ')}</small>}
      </button>
      {h.steps.length > 0 && !compact && (strength
        ? <button type="button" className="chip" data-tip={doneSteps ? 'Carry on with its steps' : 'Open its steps with timers'} onClick={() => go(startOf(h, date))}><Play size={12} />{doneSteps ? `${doneSteps}/${h.steps.length}` : 'Start'}</button>
        : <button type="button" className="chip" data-tip={show ? 'Hide the steps' : 'Show the steps to tick off'} aria-expanded={show} onClick={() => setShow(!show)}>{doneSteps}/{h.steps.length} steps</button>)}
      {!compact && <Menu label={`${h.title} options`} items={[
        { text: 'Skip, that was the plan', run: () => mark('skipped'), on: status === 'skipped' },
        { text: 'Did not do it', run: () => mark('missed'), on: status === 'missed' },
        status !== 'open' && { text: 'Clear', run: () => mark('open') },
        { text: 'Start a timer on it', run: () => startTimer({ object_id: h.id }), icon: <Timer size={15} /> },
        { text: 'Make it a repeating task', run: () => toTask(h), icon: <SquareCheck size={15} /> },
      ]}><MoreHorizontal size={16} /></Menu>}
      {show && !strength && (
        <div className="steps">
          {h.steps.map((x) => {
            const on = stepDone(x, d.rows, logs)
            return <label key={x.id}><input type="checkbox" checked={on} onChange={() => act('POST', `/habits/${h.id}/step`, { date, step_id: x.id, set_no: 1, done: !on })} /> <span>{x.title}{x.note && <small className="cue">{x.note}</small>}</span>{x.seconds ? <small>{x.seconds}s</small> : null}</label>
          })}
        </div>
      )}
    </div>
  )
}
const wallOf = (utc: string, s: State) => wall(utc, s.tz)
export function stepDone(x: Step, rows: HabitDay[], logs?: StepLog[]) {
  const n = logs?.filter((l) => l.step_id === x.id && rows.some((r) => r.occurrence_id === l.occurrence_id)).length ?? 0
  return n >= Math.max(1, x.kind === 'check' ? 1 : x.sets)
}

/** For something that is really a chore: no streak, and it waits until it is done. */
export async function toTask(h: Habit) {
  const t = await act<Task>('POST', `/habits/${h.id}/task`, {}, { done: `${h.title} is now a repeating task`, undo: true })
  if (t) open(t.id)
}

// --- tasks -------------------------------------------------------------------

const cap = (t: string) => t[0].toUpperCase() + t.slice(1)
/** A task's status, with a tick that has not reached the server yet. */
export function useTaskStatus(t: Task) { return (taskStatus(useStore().queue, t.id) ?? t.status) as Task['status'] }
export function TaskRow({ t, where, extra }: { t: Task; where?: boolean; extra?: ReactNode }) {
  const s = useS()
  const { queue } = useStore()
  const ix = index(s.objects)
  const status = (taskStatus(queue, t.id) ?? t.status) as Task['status']
  const done = status === 'done'
  const late = !done && t.due_on && t.due_on < s.today
  const parent = where && t.parent_id ? ix.by.get(t.parent_id) : null
  const bits = [parent?.title, t.due_on && `${late ? 'Was due' : 'Due'} ${relDayIn(t.due_on, s.today)}${t.due_time ? ' ' + clock(t.due_time) : ''}`, t.repeat && cap(sayRepeat(t.repeat, t.due_on)), t.estimate_minutes && dur(t.estimate_minutes), status === 'waiting' && 'Waiting'].filter(Boolean)
  return (
    <div className={`row task ${status}`} data-task={t.title}>
      <Tick status={done ? 'completed' : 'open'} size={22} color={colorOf(ix, t.id)} label={t.title} onClick={() => setTask(t.id, done ? 'todo' : 'done')} />
      <button type="button" className="grow plain" data-tip="Open details" onClick={() => open(t.id)}>
        <b>{t.priority > 0 && <Flag size={13} className={'p' + t.priority} aria-label={`Priority ${t.priority}`} />}{t.title}</b>
        {bits.length > 0 && <small className={late ? 'late' : ''}>{bits.join(' · ')}</small>}
      </button>
      {extra}
      <Menu label={`${t.title} options`} items={[
        t.focus_on === s.today ? { text: 'Not today', run: () => act('PATCH', `/tasks/${t.id}`, { focus_on: '' }) } : { text: 'Do today', run: () => act('PATCH', `/tasks/${t.id}`, { focus_on: s.today }) },
        { text: 'Start a timer on it', run: () => startTimer({ object_id: t.id }), icon: <Timer size={15} /> },
        { text: 'Put it in the calendar', run: () => setQ({ ev: 'new', task: t.id }), icon: <CalendarDays size={15} /> },
        status !== 'waiting' && { text: 'Waiting on someone', run: () => act('PATCH', `/tasks/${t.id}`, { status: 'waiting' }) },
        t.repeat ? { text: 'Skip this one', run: () => act('PATCH', `/tasks/${t.id}`, { status: 'dropped' }, { done: 'Skipped. It will be back.', undo: true }) }
          : { text: 'Drop it', run: () => act('PATCH', `/tasks/${t.id}`, { status: 'dropped' }, { done: 'Dropped', undo: true }) },
      ]}><MoreHorizontal size={16} /></Menu>
    </div>
  )
}

export function TaskAdd({ parent, status, today, due, autoFocus, placeholder = 'Add a task' }: { parent?: string | null; status?: string; today?: boolean; due?: string; autoFocus?: boolean; placeholder?: string }) {
  const s = useS()
  const [v, setV] = useState('')
  const c = capture(v, ...nowIn(s.tz))
  const spot = c.within ? containers(index(s.objects)).find(({ o }) => o.title.toLowerCase().startsWith(c.within!)) : undefined
  const hints = [c.due_on && relDay(c.due_on, s.today) + (c.due_time ? ' ' + clock(c.due_time) : ''), c.repeat && sayRepeat(c.repeat, c.due_on), c.priority && `priority ${c.priority}`, c.estimate_minutes && dur(c.estimate_minutes), c.within && (spot ? `in ${spot.o.title}` : `nothing called ${c.within}`)].filter(Boolean)
  const add = async () => {
    const { title, within: _w, ...task } = c
    if (!title) return
    const keep = v
    setV('')
    const ok = await act('POST', '/objects', { type: 'task', title, task: { ...task, ...(status ? { status } : {}), ...(today && !task.due_on ? { focus_on: s.today } : {}), ...(due && !task.due_on ? { due_on: due } : {}) }, place: { parent_id: spot?.o.id ?? parent ?? null } })
    if (!ok) setV(keep)
  }
  return (
    <form className="add nodrag" onSubmit={(e) => { e.preventDefault(); void add() }}>
      <input value={v} autoFocus={autoFocus} onChange={(e) => setV(e.target.value)} placeholder={placeholder} aria-label={placeholder} enterKeyHint="done" />
      {hints.length > 0 && <small>{hints.join(', ')}</small>}
    </form>
  )
}

// --- time --------------------------------------------------------------------

export const startTimer = (b: { object_id?: string; category_id?: string; note?: string }) => act('POST', '/timer', b, { done: 'Timer started' })
export const stopTimer = () => act('POST', '/timer/stop', {}, { done: 'Time logged' })

export function entryName(s: State, e: { object_id: string | null; category_id: string | null; note: string; title?: string | null; parts?: TimeEntry['parts'] }) {
  if (!e.note && e.parts?.length) {
    const names = e.parts.map((p) => p.title || s.categories.find((c) => c.id === p.category_id)?.name || 'Untitled')
    return names.length > 3 ? `${names.slice(0, 2).join(', ')} and ${names.length - 2} more` : names.join(', ').replace(/, ([^,]*)$/, ' and $1')
  }
  return e.note || e.title || (e.object_id && index(s.objects).by.get(e.object_id)?.title) || s.categories.find((c) => c.id === e.category_id)?.name || 'Untitled'
}

export function TimerPill() {
  const s = useS()
  const now = useNow(1000)
  if (!s.timer) return <button type="button" className="timer idle" data-tip="Time what you are doing (T)" onClick={() => setQ({ timer: '1' })}><Timer size={15} /><span>Start timer</span></button>
  const sec = Math.floor(entryMinutes(s.timer, now) * 60)
  const t = `${Math.floor(sec / 3600)}:${String(Math.floor(sec / 60) % 60).padStart(2, '0')}:${String(sec % 60).padStart(2, '0')}`
  return (
    <span className="timer on">
      <button type="button" className="plain" onClick={() => setQ({ timer: '1' })} data-tip={`${entryName(s, s.timer)}. Press to change it.`}><i />{entryName(s, s.timer)} <b>{t}</b></button>
      <Icon label="Stop timer" onClick={stopTimer}><Square size={13} fill="currentColor" /></Icon>
    </span>
  )
}

export const Crumbs = ({ id, last }: { id: string | null; last?: ReactNode }) => {
  const s = useS()
  const path = pathOf(index(s.objects), id)
  return (
    <nav className="crumbs" aria-label="Where you are">
      <button type="button" data-tip="Go to the top of the map" onClick={() => go('/map')} aria-current={!id && !last ? 'page' : undefined}>Map</button>
      {path.map((o) => <span key={o.id}><i>/</i><button type="button" data-tip={`Go to ${o.title}`} onClick={() => go('/map/' + o.id)} aria-current={o.id === id && !last ? 'page' : undefined}>{o.title}</button></span>)}
      {last && <span><i>/</i><b>{last}</b></span>}
    </nav>
  )
}
export { useRange }
