import { Bell, Check, Clock, Flag, Folder, Hourglass, Play, Repeat, SkipForward, Square, Undo2 } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { addDays, clock, colorOf, dur, entryMinutes, index, pathOf, plural, relDay, shortDay, toUnit } from './lib'
import { dayOf, openObject, startTimer, stepDone, stopTimer, TypeIcon, useTaskStatus } from './parts'
import { sayReminder, sayRepeat } from './repeat'
import { go, useLoc } from './router'
import { act, setDay, setTask, useRange, useS } from './store'
import type { Habit, Obj, Step, Task } from './types'
import { Button, Tick } from './ui'
import { Heatmap } from './views/Habits'
import { Progress } from './views/Workout'

// What the panel shows until Edit is pressed: only what is needed to do the
// thing. How it is set up lives behind the button.

const cap = (t: string) => t[0].toUpperCase() + t.slice(1)
export const Facts = ({ children }: { children: ReactNode }) => <ul className="facts">{children}</ul>
export const Fact = ({ icon, children, late }: { icon: ReactNode; children: ReactNode; late?: boolean }) => <li className={late ? 'late' : ''}>{icon}<span>{children}</span></li>

const url = /(https?:\/\/[^\s<>()]+[^\s<>().,;:!?])/g
const linked = (text: string) => text.split(url).map((x, i) => (i % 2 ? <a key={i} href={x} target="_blank" rel="noreferrer noopener">{x.replace(/^https?:\/\/(www\.)?/, '').replace(/\/$/, '')}</a> : x))
/** Notes as they read best: links open, and "- [ ]" lines tick. */
export function Prose({ text: given, save }: { text: string; save?: (text: string) => Promise<unknown> }) {
  // A tick shows at once, and falls back to what the server has if it did not take.
  const [mine, setMine] = useState<string | null>(null)
  const text = mine ?? given
  const put = (t: string) => { setMine(t); void save!(t).finally(() => setMine((m) => (m === t ? null : m))) }
  if (!text.trim()) return null
  const lines = text.split('\n')
  return (
    <div className="reading">{lines.map((l, i) => {
      const box = l.match(/^(\s*[-*] )\[([ xX])\] (.*)$/)
      if (box) return <label key={i} className={box[2] === ' ' ? '' : 'did'}><input type="checkbox" checked={box[2] !== ' '} disabled={!save} onChange={() => put(lines.map((x, k) => (k === i ? `${box[1]}[${box[2] === ' ' ? 'x' : ' '}] ${box[3]}` : x)).join('\n'))} /><span>{linked(box[3])}</span></label>
      const dot = l.match(/^\s*[-*] (.*)$/)
      return dot ? <p key={i} className="dotted">{linked(dot[1])}</p> : l.trim() ? <p key={i}>{linked(l)}</p> : <br key={i} />
    })}</div>
  )
}

function Place({ o }: { o: { parent_id: string | null } }) {
  const path = pathOf(index(useS().objects), o.parent_id)
  return path.length ? <Fact icon={<Folder size={15} />}>{path.map((p) => p.title).join(' / ')}</Fact> : null
}

function Related({ id }: { id: string }) {
  const s = useS()
  const ix = index(s.objects)
  const near = s.links.filter((l) => l.from_id === id || l.to_id === id).map((l) => ix.by.get(l.from_id === id ? l.to_id : l.from_id)).filter((o): o is Obj => !!o && ['note', 'task', 'tracker', 'project', 'area'].includes(o.type))
  if (!near.length) return null
  return <section><h3>Goes with</h3>{near.map((o) => <button key={o.id} type="button" className="plain hit" data-tip="Open details" onClick={() => openObject(o)}><TypeIcon type={o.type} />{o.title}</button>)}</section>
}

const TimerButton = ({ id }: { id: string }) => {
  const s = useS()
  return s.timer?.object_id === id ? <Button tip="Stop the timer and log the time" onClick={stopTimer}><Square size={13} fill="currentColor" />Stop timer</Button>
    : <Button tip="Time how long you spend on it" onClick={() => startTimer({ object_id: id })}><Play size={14} />Start</Button>
}

export function TaskView({ t }: { t: Task }) {
  const s = useS()
  const r = useRange(addDays(s.today, -60), s.today)
  const spent = (r?.time ?? []).filter((e) => e.object_id === t.id).reduce((n, e) => n + entryMinutes(e), 0)
  const status = useTaskStatus(t)
  const done = status === 'done' || status === 'dropped'
  const late = !done && !!t.due_on && t.due_on < s.today
  return <>
    <Facts>
      {t.due_on && <Fact late={late} icon={<Clock size={15} />}>{late ? 'Was due ' : 'Due '}{relDay(t.due_on, s.today) === 'Today' || Math.abs(Date.parse(t.due_on) - Date.parse(s.today)) <= 864e5 ? relDay(t.due_on, s.today).toLowerCase() : shortDay(t.due_on)}{t.due_time ? ` at ${clock(t.due_time)}` : ''}</Fact>}
      {t.repeat && <Fact icon={<Repeat size={15} />}>{cap(sayRepeat(t.repeat, t.due_on))}</Fact>}
      {!done && t.reminders.length > 0 && <Fact icon={<Bell size={15} />}>Reminds you {t.reminders.map((x) => sayReminder(x).replace(/^(At|That|The) /, (w) => w.toLowerCase())).join(', ')}</Fact>}
      {t.priority > 0 && <Fact icon={<Flag size={15} className={'p' + t.priority} />}>{['', 'Low', 'Medium', 'High'][t.priority]} priority</Fact>}
      {(t.estimate_minutes || spent > 0) && <Fact icon={<Hourglass size={15} />}>{[t.estimate_minutes && `About ${dur(t.estimate_minutes)}`, spent >= 1 && `${dur(spent)} spent`].filter(Boolean).join(', ')}</Fact>}
      <Place o={t} />
    </Facts>
    <div className="acts big">
      {done ? <Button tip="Put it back on the list" onClick={() => setTask(t.id, 'todo')}><Undo2 size={15} />{status === 'done' ? 'Not done after all' : 'Bring it back'}</Button>
        : <><Button tip={t.repeat ? 'Mark this one done. The next comes when it is time.' : 'Mark it done'} kind="main" onClick={() => setTask(t.id, 'done')}><Check size={16} />Done</Button><TimerButton id={t.id} />
          {t.due_on && t.due_on <= s.today ? null : t.focus_on === s.today ? <Button tip="Take it off today's list" kind="quiet" onClick={() => act('PATCH', `/tasks/${t.id}`, { focus_on: '' })}>Not today</Button> : <Button tip="Put it on today's list" kind="quiet" onClick={() => act('PATCH', `/tasks/${t.id}`, { focus_on: s.today })}>Do today</Button>}</>}
    </div>
    <Prose text={t.notes} save={(notes) => act('PATCH', `/tasks/${t.id}`, { notes })} />
    <Related id={t.id} />
  </>
}

const plan = (x: Step, units: 'kg' | 'lb') => x.kind === 'check' ? (x.seconds ? `${x.seconds}s` : '')
  : [`${x.sets} ×`, x.kind === 'timed' ? `${x.seconds ?? 30}s` : x.reps ? `${x.reps}` : 'as many as you can', x.weight_kg ? `at ${toUnit(x.weight_kg, units)} ${units}` : ''].filter(Boolean).join(' ')

export function HabitView({ h }: { h: Habit }) {
  const s = useS()
  const { q } = useLoc()
  const date = q.get('day') ?? s.today
  const r = useRange(date, date)
  const d = dayOf(r?.habit_days ?? [], h.id, date)
  const status = d.status ?? 'open'
  const guided = h.steps.some((x) => x.kind !== 'check' || x.seconds)
  const did = h.steps.filter((x) => stepDone(x, d.rows, r?.step_logs)).length
  const color = colorOf(index(s.objects), h.id)
  const tick = async (x: Step, on: boolean) => {
    for (let set_no = 1; set_no <= (x.kind === 'check' ? 1 : x.sets); set_no++) await act('POST', `/habits/${h.id}/step`, { date, step_id: x.id, set_no, reps: x.reps, weight_kg: x.weight_kg, seconds: x.seconds, done: on })
  }
  const streak = h.stats.streak > 1 ? `${plural(h.stats.streak, h.stats.streak_unit || 'day')} in a row` : h.stats.total ? `Done ${plural(h.stats.total, 'time')}` : ''
  return <>
    <Facts>
      <Fact icon={<Repeat size={15} />}>{h.schedule_text}</Fact>
      {date !== s.today && <Fact icon={<Clock size={15} />}>Showing {shortDay(date)}</Fact>}
      {h.notify && <Fact icon={<Bell size={15} />}>Reminds you at the time</Fact>}
      <Place o={index(s.objects).by.get(h.id) ?? { parent_id: null }} />
    </Facts>
    {h.attrs.why && <p className="why">{h.attrs.why}</p>}
    <div className="acts big">
      {status === 'open' ? <>
        {guided && <Button tip="Go through its steps one at a time, with timers" kind="main" onClick={() => go(`/workout/${h.id}${date === s.today ? '' : `?date=${date}`}`)}><Play size={14} />{did ? 'Carry on' : 'Start'}</Button>}
        <Button tip="Mark it done" kind={guided ? 'plain' : 'main'} onClick={() => setDay(h.id, date, 'completed')}><Check size={16} />Done</Button>
        {!guided && <TimerButton id={h.id} />}
        <Button tip="Not today, on purpose. The run is not broken." kind="quiet" onClick={() => setDay(h.id, date, 'skipped')}><SkipForward size={14} />Skip</Button>
      </> : <><p className={'state ' + status}>{status === 'completed' ? <><Check size={16} />Done {date === s.today ? 'today' : 'that day'}</> : status === 'skipped' ? 'Skipped' : 'Missed'}</p><Button tip="Clear what is marked" kind="quiet" onClick={() => setDay(h.id, date, 'open')}><Undo2 size={14} />Undo</Button></>}
    </div>
    {status === 'open' && h.attrs.tiny && <p className="dim">Short on time? {cap(h.attrs.tiny)} still counts.</p>}
    {h.steps.length > 0 && <section><h3>Steps <small>{did} of {h.steps.length}</small></h3>
      <ol className="doing">{h.steps.map((x) => { const on = stepDone(x, d.rows, r?.step_logs); return (
        <li key={x.id} className={on ? 'did' : ''}><Tick size={24} color={color} status={on ? 'completed' : 'open'} label={x.title} onClick={() => tick(x, !on)} /><div><b>{x.title}</b>{x.note && <p>{x.note}</p>}</div>{plan(x, s.settings.units) && <small>{plan(x, s.settings.units)}</small>}</li>) })}</ol></section>}
    <Prose text={h.notes} />
    <Related id={h.id} />
    <details><summary>How it is going{streak && `: ${streak.toLowerCase()}`}</summary>
      <div className="stats"><div><small>In a row</small><b>{plural(h.stats.streak, h.stats.streak_unit || 'day')}</b></div><div><small>Best</small><b>{h.stats.best}</b></div><div><small>Last 30 days</small><b>{Math.round(h.stats.rate30 * 100)}%</b></div><div><small>All time</small><b>{h.stats.total}</b></div></div>
      <Heatmap scope={null} habit={h.id} weeks={26} />
      {h.steps.filter((x) => x.kind !== 'check').map((x) => <Progress key={x.id} title={x.title} />)}</details>
  </>
}
