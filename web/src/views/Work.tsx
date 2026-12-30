import { ChevronLeft, ChevronRight, Plus } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { addDays, colorOf, daysBetween, dur, index, logicalDay, monthDay, plural, pathOf, relDay, relDayIn, weekOf, within } from '../lib'
import { isOpen, openObject, TaskAdd, TaskRow, TypeIcon, typeName } from '../parts'
import { open, setQ, useLoc } from '../router'
import { act, useQuery, useS } from '../store'
import type { Goal, Note, Review, State, Task, TaskStatus } from '../types'
import { Button, Icon, Segments } from '../ui'
import { Moment } from '../when'
import { TimeBars } from './Time'

const columns: [TaskStatus, string][] = [['backlog', 'Someday'], ['todo', 'To do'], ['doing', 'Doing'], ['waiting', 'Waiting'], ['done', 'Done']]
const tasksIn = (s: State, scope: string | null) => { const ids = within(index(s.objects), scope); return ids ? s.tasks.filter((t) => ids.has(t.id)) : s.tasks }
const order = (a: Task, b: Task) => b.priority - a.priority || (a.due_on ?? '9999').localeCompare(b.due_on ?? '9999') || a.created_at.localeCompare(b.created_at)

/** Which tasks belong to a stretch: today and this week keep what is overdue in sight. */
export function inWhen(t: Task, on: string | null, s: State): boolean {
  if (!on) return true
  if (on === s.today) on = 'today'
  const end = on === 'week' ? addDays(weekOf(s.today, s.settings.week_start), 6) : on === 'today' ? s.today : on
  const from = on === 'week' ? weekOf(s.today, s.settings.week_start) : end
  if (on === 'none') return !t.due_on && !t.focus_on
  if (!isOpen(t)) { const d = t.completed_at ? logicalDay(t.completed_at, s) : ''; return d >= from && d <= end }
  const days = [t.due_on, t.focus_on].filter((d): d is string => !!d)
  return on === 'today' || on === 'week' ? t.status === 'doing' || days.some((d) => d <= end) : days.includes(on)
}

export function Board({ scope, on = null, compact }: { scope: string | null; on?: string | null; compact?: boolean }) {
  const s = useS()
  const [over, setOver] = useState<string | null>(null)
  const tasks = tasksIn(s, scope).filter((t) => inWhen(t, on, s))
  // Something added here should stay here, so it gets the day that is on show.
  const due = on === 'week' ? addDays(weekOf(s.today, s.settings.week_start), 6) : on && on > '0' && on < 'a' ? on : undefined
  const cut = addDays(s.today, -14)
  const box = useRef<HTMLDivElement>(null)
  // Narrow screens show one column at a time: start on what is to do, not on someday.
  useEffect(() => { const b = box.current!; const c = b.children[1] as HTMLElement; if (!compact && b.scrollWidth > b.clientWidth) b.scrollLeft = c.offsetLeft - b.offsetLeft }, [])
  return (
    <div ref={box} className={'board nodrag' + (compact ? ' compact' : '')}>
      {columns.filter(([k]) => !compact || k !== 'backlog').map(([k, name]) => {
        const list = tasks.filter((t) => t.status === k && (k !== 'done' || (t.completed_at ?? '') >= cut)).sort(k === 'done' ? (a, b) => (b.completed_at ?? '').localeCompare(a.completed_at ?? '') : order)
        return (
          <section key={k} className={over === k ? 'over' : ''} aria-label={name}
            onDragOver={(e) => { if (e.dataTransfer.types.includes('navi/task')) { e.preventDefault(); setOver(k) } }} onDragLeave={() => setOver(null)}
            onDrop={(e) => { setOver(null); const id = e.dataTransfer.getData('navi/task'); if (id) void act('PATCH', `/tasks/${id}`, { status: k }) }}>
            <h3>{name} <small>{list.length}</small></h3>
            <div>{list.slice(0, 60).map((t) => <div key={t.id} className="bcard" draggable onDragStart={(e) => { e.stopPropagation(); e.dataTransfer.setData('navi/task', t.id) }}><TaskRow t={t} where={!compact && !scope} /></div>)}</div>
            {k !== 'done' && <TaskAdd parent={scope} status={k} today={on === 'today'} due={due} placeholder={on === 'today' ? 'Add for today' : due ? `Add, due ${relDayIn(due, s.today)}` : 'Add'} />}
          </section>
        )
      })}
    </div>
  )
}

export function BoardPage() {
  const s = useS()
  const { q } = useLoc()
  const scope = q.get('scope'), on = q.get('on')
  // The board opens the way it was left.
  useEffect(() => {
    if (scope || on) return
    const [a, b] = (localStorage.getItem('navi.board') ?? '|').split('|')
    if (a && index(s.objects).by.has(a) || b) setQ({ scope: a && index(s.objects).by.has(a) ? a : null, on: b || null }, true)
  }, [])
  const first = useRef(true)
  useEffect(() => { if (first.current) { first.current = false; return } localStorage.setItem('navi.board', `${scope ?? ''}|${on ?? ''}`) }, [scope, on])
  const day = on && on < 'a' ? on : ''
  const left = tasksIn(s, scope).filter((t) => isOpen(t) && inWhen(t, on, s)).length
  return (
    <div className="page wide"><header className="pagehead"><div><h1>{scope ? index(s.objects).by.get(scope)?.title : 'Tasks'}</h1></div>
      <div className="daynav"><Segments label="Which days" value={day ? 'day' : on ?? 'all'} set={(v) => setQ({ on: v === 'all' ? null : v })} options={[['all', 'All'], ['today', 'Today', 'Due or picked for today, and anything overdue'], ['week', 'This week', 'Due by the end of this week, and anything overdue'], ['none', 'No date', 'Tasks with no day at all']]} />
        <span className={'daypick' + (day ? ' set' : '')}><Moment kind="date" clear label="A day" placeholder="Pick a day" value={day} set={(d) => setQ({ on: d || null })} /></span><ScopePicker /></div></header>
      {left === 0 && on && <p className="dim">Nothing left for {day ? relDayIn(day, s.today) : { today: 'today', week: 'this week' }[on] ?? 'that filter'}. <button type="button" className="link" onClick={() => setQ({ on: null })}>Show every day</button></p>}
      <Board scope={scope} on={on} />
      <section><h2>Burndown</h2><Burndown scope={scope} wide /></section>
    </div>
  )
}
export function ScopePicker() {
  const s = useS()
  const { q } = useLoc()
  const ix = index(s.objects)
  const all = s.objects.filter((o) => o.type === 'area' || o.type === 'project')
  return <select className="scope" aria-label="Show only" value={q.get('scope') ?? ''} onChange={(e) => setQ({ scope: e.target.value || null })}><option value="">Everything</option>{all.map((o) => <option key={o.id} value={o.id}>{pathOf(ix, o.id).map((p) => p.title).join(' / ')}</option>)}</select>
}

type Burn = { date: string; total: number; done: number; remaining: number }
export function Burndown({ scope, wide }: { scope: string | null; wide?: boolean }) {
  const s = useS()
  const [unit, setUnit] = useState<'tasks' | 'minutes'>('tasks')
  const [weeks, setWeeks] = useState<'2' | '4' | '12'>('4')
  const from = addDays(s.today, -7 * +weeks)
  const { data: raw } = useQuery<Burn[]>(`/burndown?scope=${scope ?? ''}&from=${from}&to=${s.today}&unit=${unit}`)
  if (!raw) return <div className="skeleton" />
  // Start where the work did, not on weeks of nothing before it.
  const began = raw.findIndex((d) => d.total > 0)
  const data = began > 0 ? raw.slice(began) : raw
  const say = (n: number) => (unit === 'minutes' ? dur(n) : String(n))
  const top = Math.max(1, ...data.map((d) => d.total))
  const W = 640, H = wide ? 220 : 170, L = 8, R = 46, T = 10, B = 22
  const x = (i: number) => L + (i / Math.max(1, data.length - 1)) * (W - L - R)
  const y = (v: number) => T + (1 - v / top) * (H - T - B)
  const line = (k: 'remaining' | 'total') => data.map((d, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)} ${y(d[k]).toFixed(1)}`).join('')
  const last = data.at(-1)
  const gone = data.length ? data[0].remaining + (last!.total - data[0].total) - last!.remaining : 0
  const pace = gone / Math.max(1, data.length - 1)
  // A day or two is not a pace.
  const eta = data.length > 3 && pace > 0 && last!.remaining > 0 ? addDays(s.today, Math.ceil(last!.remaining / pace)) : null
  return (
    <div className="burn nodrag">
      {wide && <div className="filters"><Segments label="Count" value={unit} set={setUnit} options={[['tasks', 'Tasks'], ['minutes', 'Estimates']]} /><Segments label="Weeks" value={weeks} set={setWeeks} options={[['2', '2 weeks'], ['4', '4 weeks'], ['12', '12 weeks']]} /></div>}
      {!last || !last.total ? <p className="dim">No tasks to count yet.</p> : <>
        <p>{last.remaining ? <><b>{say(last.remaining)}</b> left of {say(last.total)}{eta && `. At this pace, done around ${monthDay(eta)}`}</> : 'All done.'}</p>
        {data.length < 2 ? <p className="dim">The chart starts tomorrow, when there are two days to draw.</p> : <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`${say(last.remaining)} left of ${say(last.total)}`}>
          {[0, 0.5, 1].map((f) => <line key={f} x1={L} x2={W - R} y1={y(top * f)} y2={y(top * f)} className="grid" />)}
          <path d={`${line('remaining')}L${x(data.length - 1)} ${y(0)}L${x(0)} ${y(0)}Z`} className="area" />
          <path d={line('total')} className="total" /><path d={line('remaining')} className="left" />
          <circle cx={x(data.length - 1)} cy={y(last.remaining)} r="5" className="end" />
          <text x={W - R + 9} y={y(last.remaining) + 4}>Left</text>
          {Math.abs(y(last.total) - y(last.remaining)) > 14 && <text x={W - R + 9} y={y(last.total) + 4} className="dim">All</text>}
          <text x={L} y={H - 5} className="dim">{monthDay(data[0].date)}</text><text x={W - R} y={H - 5} textAnchor="end" className="dim">Today</text>
          {data.map((d, i) => <rect key={d.date} x={x(i) - (W / data.length) / 2} y={0} width={W / data.length} height={H - B} fill="transparent" data-tip={`${monthDay(d.date)}: ${say(d.remaining)} left of ${say(d.total)}`} />)}
        </svg>}
        {wide && <details><summary>Show as a table</summary><table className="plain"><thead><tr><th>Day</th><th>Left</th><th>All</th></tr></thead><tbody>{data.map((d) => <tr key={d.date}><td>{monthDay(d.date)}</td><td>{say(d.remaining)}</td><td>{say(d.total)}</td></tr>)}</tbody></table></details>}
      </>}
    </div>
  )
}

// --- goals -------------------------------------------------------------------

export const amount = (g: Goal, n: number) => (g.metric === 'minutes' ? dur(n) : g.metric === 'percent' ? `${n}%` : String(n))
const paces = { met: 'Met', ahead: 'Ahead', on: 'On track', behind: 'Behind' }
export function GoalBar({ g, s }: { g: Goal; s: State }) {
  const left = daysBetween(s.today, g.period_end)
  const span = Math.max(1, daysBetween(g.period_start, g.period_end) + 1)
  const gone = Math.min(1, Math.max(0, (daysBetween(g.period_start, s.today) + 1) / span))
  return (
    <div className={'goal ' + g.pace}>
      <div className="goalbar" role="meter" aria-label={g.title} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.min(100, g.percent)}><i style={{ width: Math.min(100, g.percent) + '%', background: colorOf(index(s.objects), g.id) }} />{g.pace !== 'met' && gone < 1 && <u style={{ left: gone * 100 + '%' }} data-tip="Where today falls in the period" />}</div>
      <p><b>{g.metric === 'percent' ? `${g.percent}%` : `${amount(g, g.done)} of ${amount(g, g.target)}`}</b><span className={'pace ' + g.pace}>{paces[g.pace]}</span><small>{left < 0 ? `Ended ${monthDay(g.period_end)}` : left === 0 ? 'Last day' : `${plural(left, 'day')} left`}</small></p>
    </div>
  )
}
export function GoalList({ scope }: { scope: string | null }) {
  const s = useS()
  const ids = within(index(s.objects), scope)
  const gs = s.goals.filter((g) => !ids || ids.has(g.id))
  if (!gs.length) return <p className="dim">No goals in here yet.</p>
  return <div className="goals nodrag">{gs.map((g) => <article key={g.id}><button type="button" className="plain" data-tip="Open details" onClick={() => open(g.id)}><b>{g.title}</b></button><GoalBar g={g} s={s} /></article>)}</div>
}
export function GoalsPage() {
  const { q } = useLoc()
  return <div className="page"><header className="pagehead"><div><h1>Goals</h1></div><div className="daynav"><ScopePicker /><Button tip="Add a goal" kind="main" onClick={() => setQ({ add: 'goal' })}><Plus size={16} />Goal</Button></div></header><GoalList scope={q.get('scope')} /></div>
}
export function GoalHistory({ g }: { g: Goal }) {
  const { data } = useQuery<Goal[]>(`/goals/${g.id}/history`)
  if (!data) return null
  if (data.length < 2) return <p className="dim">This is the first one.</p>
  const rows = [...data].sort((a, b) => a.period_start.localeCompare(b.period_start))
  const top = Math.max(1, ...rows.map((r) => Math.max(r.done, r.target)))
  return <div className="columns tall" role="img" aria-label={rows.map((r) => `${monthDay(r.period_start)}: ${amount(r, r.done)} of ${amount(r, r.target)}`).join(', ')}><u style={{ bottom: (g.target / top) * 100 + '%' }} />
    {rows.map((r) => <span key={r.period_start} data-tip={`${monthDay(r.period_start)}: ${amount(r, r.done)} of ${amount(r, r.target)}`}><i style={{ height: (r.done / top) * 100 + '%', background: 'var(--c0)', opacity: r.done >= r.target ? 1 : 0.45 }} /></span>)}</div>
}

// --- review ------------------------------------------------------------------

export function ReviewPage() {
  const s = useS()
  const { q } = useLoc()
  const span = q.get('span') === 'month' ? 'month' : 'week'
  const now = span === 'week' ? weekOf(s.today, s.settings.week_start) : s.today.slice(0, 8) + '01'
  const from = q.get('from') ?? now
  const to = span === 'week' ? addDays(from, 6) : addDays(addDays(from, 32).slice(0, 8) + '01', -1)
  const { data: r } = useQuery<Review>(`/review?from=${from}&to=${to}`)
  const move = (k: number) => { const n = span === 'week' ? addDays(from, 7 * k) : addDays(from, k > 0 ? 32 : -1).slice(0, 8) + '01'; if (n <= now) setQ({ from: n === now ? null : n }) }
  const pct = (a: number, b: number) => (b ? Math.round((a / b) * 100) + '%' : '–')
  const day = to < s.today ? to : s.today
  return (
    <div className="page">
      <header className="pagehead"><div><h1>Review</h1><p>{monthDay(from)} to {monthDay(to)}</p></div>
        <div className="daynav"><Segments label="Length" value={span} set={(v) => setQ({ span: v === 'week' ? null : v, from: null })} options={[['week', 'Week'], ['month', 'Month']]} /><Icon label="Before" onClick={() => move(-1)}><ChevronLeft size={18} /></Icon><Icon label="After" disabled={from >= now} onClick={() => move(1)}><ChevronRight size={18} /></Icon></div></header>
      {!r ? <div className="skeleton" /> : <>
        {r.insights.length > 0 && <ul className="insights">{r.insights.map((i) => <li key={i}>{i}</li>)}</ul>}
        <div className="cols">
          <div className="col">
            <section><h2>Habits</h2>{r.habits.length === 0 ? <p className="dim">Nothing tracked in this stretch.</p> :
              <table className="bars review"><tbody>{[...r.habits].sort((a, b) => b.done / (b.of || 1) - a.done / (a.of || 1)).map((h) => (
                <tr key={h.id} data-tip={`${h.title}: ${h.done} of ${h.of}, ${h.prev_done} of ${h.prev_of} the time before`}><th scope="row"><button className="plain" onClick={() => open(h.id)}>{h.title}</button></th><td className="bar"><i style={{ width: h.of ? (h.done / h.of) * 100 + '%' : 0, background: colorOf(index(s.objects), h.id) }} /></td><td className="v">{h.of ? `${h.done}/${h.of}` : '–'}</td><td className="v dim">{h.prev_of ? `was ${pct(h.prev_done, h.prev_of)}` : ''}</td></tr>
              ))}</tbody></table>}</section>
            <section><h2>Goals</h2>{r.goals.length ? <div className="goals">{r.goals.map((g) => <article key={g.id + g.period_start}><b>{g.title}</b><GoalBar g={g} s={s} /></article>)}</div> : <p className="dim">No goals in this stretch.</p>}</section>
          </div>
          <div className="col">
            <section><h2>Time</h2><TimeBars from={from} to={to} wide /></section>
            <section><h2>Finished</h2>{r.tasks_done.length ? <ul className="done">{r.tasks_done.map((t) => <li key={t.id}><button className="plain" onClick={() => open(t.id)}>{t.title}</button></li>)}</ul> : <p className="dim">No tasks finished in this stretch.</p>}</section>
            <Reflect date={day} />
          </div>
        </div></>}
    </div>
  )
}
function Reflect({ date }: { date: string }) {
  const [v, setV] = useState('')
  const save = async () => {
    const n = await act<Note>('POST', `/journal/${date}`)
    if (n && (await act('PUT', `/notes/${n.id}`, { body: [n.body, `**Next week:** ${v.trim()}`].filter(Boolean).join('\n\n'), base: n.body }, { done: 'Saved to the journal' }))) setV('')
  }
  return <section><h2>One thing to change</h2><textarea rows={2} aria-label="One thing to change" placeholder="Smaller, earlier, or not at all?" value={v} onChange={(e) => setV(e.target.value)} /><Button tip="Keep this in today's journal" small disabled={!v.trim()} onClick={save}>Save to journal</Button></section>
}

// --- list --------------------------------------------------------------------

/** Everything in a container as an outline, for when the map is too much. */
export function ListView({ scope }: { scope: string | null }) {
  const s = useS()
  const ix = index(s.objects)
  const [shut, setShut] = useState<Set<string>>(new Set())
  const rows: { id: string; depth: number }[] = []
  const walk = (id: string | null, depth: number) => ix.kids.get(id)?.filter((o) => o.title && !['text', 'shape', 'view', 'shortcut'].includes(o.type)).filter((o) => o.type !== 'task' || isOpen(s.tasks.find((t) => t.id === o.id) ?? ({ status: 'done' } as Task)))
    .sort((a, b) => a.type.localeCompare(b.type) || a.title.localeCompare(b.title)).forEach((o) => { rows.push({ id: o.id, depth }); if (!shut.has(o.id) && depth < 6) walk(o.id, depth + 1) })
  walk(scope, 0)
  if (!rows.length) return <p className="dim">Nothing in here yet.</p>
  return <ul className="outline nodrag">{rows.slice(0, 500).map(({ id, depth }) => { const o = ix.by.get(id)!; const has = ix.kids.has(id); const t = s.tasks.find((x) => x.id === id); return (
    <li key={id} style={{ paddingLeft: depth * 18 }}>
      {has ? <Icon label={shut.has(id) ? 'Expand' : 'Collapse'} onClick={() => { const n = new Set(shut); n.has(id) ? n.delete(id) : n.add(id); setShut(n) }}><ChevronRight size={14} className={shut.has(id) ? '' : 'down'} /></Icon> : <span className="nub" />}
      <button type="button" className="plain" data-tip="Open details" onClick={() => openObject(o)}><i style={{ color: colorOf(ix, id) }}><TypeIcon type={o.type} /></i>{o.title} <small>{t?.due_on ? relDay(t.due_on, s.today) : has ? '' : typeName[o.type]}</small></button>
    </li>) })}</ul>
}
