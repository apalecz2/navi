import { ChevronLeft, ChevronRight } from 'lucide-react'
import { addDays, colorOf, index, monthDay, monthShort, range, weekday, weekdayLetter, weekOf, within } from '../lib'
import { dayOf, isFlexible } from '../parts'
import { open, setQ, useLoc } from '../router'
import { setDay, useRange, useS } from '../store'
import type { Habit, HabitDay, State } from '../types'
import { Empty, Icon, statusWord, Tick } from '../ui'

export function habitsIn(s: State, scope: string | null | undefined): Habit[] {
  const ids = within(index(s.objects), scope)
  return ids ? s.habits.filter((h) => ids.has(h.id)) : s.habits
}
const mark = (h: Habit, date: string, d: ReturnType<typeof dayOf>) => setDay(h.id, date, (d.status ?? 'open') === 'open' || d.status === 'missed' ? 'completed' : d.status === 'completed' ? (d.rows.length ? 'skipped' : 'open') : 'open')

/** Habits down, days across, and the week's count at the end of each row. */
export function WeekGrid({ scope, from, compact }: { scope: string | null; from: string; compact?: boolean }) {
  const s = useS()
  const r = useRange(from, addDays(from, 6))
  const ix = index(s.objects)
  const habits = habitsIn(s, scope)
  const days = range(from, 7)
  if (!habits.length) return <p className="dim">No habits in here yet.</p>
  if (!r) return <div className="skeleton" />
  // Grouped by where they live, in the order of the map.
  const groups = new Map<string, Habit[]>()
  for (const h of habits) { const p = ix.by.get(h.id)?.parent_id ?? ''; groups.set(p, [...(groups.get(p) ?? []), h]) }
  return (
    <div className={'weekgrid nodrag' + (compact ? ' compact' : '')}>
      <table>
        <thead><tr><th scope="col">Habit</th>{days.map((d) => <th key={d} scope="col" className={d === s.today ? 'now' : ''}><span aria-hidden>{compact ? weekdayLetter(d) : weekday(d)}</span><small>{+d.slice(8)}</small></th>)}<th scope="col">Week</th></tr></thead>
        {[...groups].map(([p, hs]) => (
          <tbody key={p}>
            {groups.size > 1 && !compact && p && <tr className="group"><th colSpan={9} scope="rowgroup"><i className="dot" style={{ background: colorOf(ix, p) }} />{ix.by.get(p)?.title}</th></tr>}
            {hs.map((h) => {
              const cells = days.map((d) => dayOf(r.habit_days, h.id, d))
              const done = cells.reduce((n, c) => n + c.done, 0)
              const of = isFlexible(h) && h.stats.week_target ? h.stats.week_target : cells.reduce((n, c) => n + c.rows.filter((x) => x.status !== 'skipped').length, 0)
              return (
                <tr key={h.id} data-row={h.title}>
                  <th scope="row"><button type="button" className="plain" data-tip="Open details" onClick={() => open(h.id)}>{h.title}</button></th>
                  {cells.map((c, i) => {
                    const d = days[i]
                    const idle = isFlexible(h) && c.status === 'open'
                    return <td key={d} className={d === s.today ? 'now' : ''}>{d > s.today
                      ? <span className={'ahead' + (c.rows.length && !isFlexible(h) ? ' due' : '')} />
                      : <span className={c.status === null || idle ? 'offday' : ''}><Tick status={c.status ?? 'open'} size={compact ? 20 : 26} color={colorOf(ix, h.id)} label={`${h.title} ${weekday(d)}`} partial={c.rows.length > 1 && c.done ? String(c.done) : undefined} onClick={() => mark(h, d, c)} /></span>}</td>
                  })}
                  <td className={'sum' + (of && done >= of ? ' met' : '')}>{done}<small>/{of || '–'}</small></td>
                </tr>
              )
            })}
          </tbody>
        ))}
      </table>
    </div>
  )
}

export function WeekCard({ scope }: { scope: string | null }) {
  const s = useS()
  return <WeekGrid compact scope={scope} from={weekOf(s.today, s.settings.week_start)} />
}

/** Twelve weeks of one habit as columns against its target. */
export function WeekColumns({ h, days, weeks }: { h: Habit; days: HabitDay[]; weeks: string[] }) {
  const s = useS()
  const mine = days.filter((d) => d.item_id === h.id)
  const data = weeks.map((w) => {
    const end = addDays(w, 6)
    const rows = mine.filter((d) => d.date >= w && d.date <= end)
    return { w, done: rows.filter((d) => d.status === 'completed').length, of: isFlexible(h) && h.stats.week_target ? h.stats.week_target : rows.filter((d) => d.status !== 'skipped').length, any: rows.length > 0 }
  })
  const top = Math.max(1, ...data.map((d) => Math.max(d.done, d.of)))
  const target = isFlexible(h) ? h.stats.week_target : Math.max(...data.map((d) => d.of))
  return (
    <div className="trend">
      <button type="button" className="plain" data-tip="Open details" onClick={() => open(h.id)}><b>{h.title}</b><small>{h.schedule_text}</small></button>
      <div className="columns" role="img" aria-label={`${h.title} by week: ${data.map((d) => `${d.done} of ${d.of}`).join(', ')}`}>
        {target > 0 && <u style={{ bottom: (target / top) * 100 + '%' }} />}
        {data.map((d) => <span key={d.w} data-tip={`Week of ${monthDay(d.w)}: ${d.done} of ${d.of}`}><i style={{ height: (d.done / top) * 100 + '%', background: colorOf(index(s.objects), h.id) }} /></span>)}
      </div>
      <span className="now">{data.at(-1)!.done}{data.at(-1)!.of > 0 && <small>/{data.at(-1)!.of}</small>}</span>
    </div>
  )
}

/** Every day as a square, darker the more of that day's habits were done. */
export function Heatmap({ scope, weeks = 26, habit }: { scope: string | null; weeks?: number; habit?: string }) {
  const s = useS()
  const last = weekOf(s.today, s.settings.week_start)
  const from = addDays(last, -(weeks - 1) * 7)
  const r = useRange(from, s.today)
  const ids = new Set(habit ? [habit] : habitsIn(s, scope).map((h) => h.id))
  if (!r) return <div className="skeleton" />
  const by = new Map<string, { done: number; of: number; status: string }>()
  for (const d of r.habit_days) {
    if (!ids.has(d.item_id) || d.status === 'open') continue
    const c = by.get(d.date) ?? { done: 0, of: 0, status: d.status }
    if (d.status === 'completed') { c.done++; c.of++ } else if (d.status === 'missed') c.of++
    c.status = d.status
    by.set(d.date, c)
  }
  const cols = Array.from({ length: weeks }, (_, i) => addDays(from, i * 7))
  return (
    <div className="heat" style={{ '--n': weeks } as any}>
      <div className="months" aria-hidden>{cols.map((c, i) => <span key={c}>{(i === 0 ? cols[2] && c.slice(5, 7) === cols[2].slice(5, 7) : c.slice(5, 7) !== cols[i - 1].slice(5, 7)) ? monthShort(c) : ''}</span>)}</div>
      <div className="cells" role="img" aria-label={`Habits done on each of the last ${weeks} weeks`}>
        {cols.map((c) => <div key={c}>{range(c, 7).map((d) => {
          if (d > s.today) return <i key={d} className="none" />
          const v = by.get(d)
          const level = !v || !v.of ? 0 : v.done === 0 ? 0 : Math.max(1, Math.ceil((v.done / v.of) * 4))
          return <i key={d} className={`l${level}` + (v && v.of && !v.done ? ' zero' : '')} data-tip={`${monthDay(d)}: ${!v ? 'nothing recorded' : habit ? statusWord[v.status as 'missed'] : !v.of ? 'skipped' : `${v.done} of ${v.of}`}`} />
        })}</div>)}
      </div>
      <p className="legend" aria-hidden>None<i className="l0" /><i className="l1" /><i className="l2" /><i className="l3" /><i className="l4" />All</p>
    </div>
  )
}

export function HabitsPage() {
  const s = useS()
  const { q } = useLoc()
  const scope = q.get('scope')
  const thisWeek = weekOf(s.today, s.settings.week_start)
  const from = weekOf(q.get('week') ?? s.today, s.settings.week_start)
  const go = (n: number) => { const w = addDays(from, n * 7); if (w <= thisWeek) setQ({ week: w === thisWeek ? null : w }) }
  const start = addDays(thisWeek, -77)
  const r = useRange(start, s.today)
  const weeks = Array.from({ length: 12 }, (_, i) => addDays(start, i * 7))
  const habits = habitsIn(s, scope)
  return (
    <div className="page">
      <header className="pagehead"><div><h1>Habits</h1><p>{from === thisWeek ? 'This week' : `${monthDay(from)} to ${monthDay(addDays(from, 6))}`}</p></div>
        <div className="daynav"><Icon label="Week before" onClick={() => go(-1)}><ChevronLeft size={18} /></Icon><Icon label="Week after" disabled={from === thisWeek} onClick={() => go(1)}><ChevronRight size={18} /></Icon></div></header>
      <section><WeekGrid scope={scope} from={from} /><p className="dim">Press a day to mark it done, again for skipped, again to clear. Any past day can be changed.</p></section>
      {habits.length === 0 ? <Empty>Add a habit from the map or from Today and it shows up here.</Empty> : <>
        <section><h2>Last 12 weeks</h2><p className="dim">Times done each week. The dashed line is the target.</p>
          <div className="trends">{r && habits.map((h) => <WeekColumns key={h.id} h={h} days={r.habit_days} weeks={weeks} />)}</div></section>
        <section><h2>Every day</h2><Heatmap scope={scope} weeks={52} /></section>
      </>}
    </div>
  )
}
