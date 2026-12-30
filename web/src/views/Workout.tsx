import { Check, ChevronLeft, Play } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { fromUnit, monthDay, relDay, relDayIn, toUnit, wall } from '../lib'
import { dayOf, stepDone } from '../parts'
import { Guide } from '../Guide'
import { canGuide } from '../phases'
import { go, open, setQ, useLoc } from '../router'
import { act, useQuery, useRange, useS } from '../store'
import type { Habit, Step, StepLog } from '../types'
import { Button, useNow } from '../ui'

export type Past = { starts_at: string; title: string; set_no: number; reps: number | null; weight_kg: number | null; seconds: number | null }

export function WorkoutPage({ id }: { id: string }) {
  const s = useS()
  const { q } = useLoc()
  const date = q.get('date') ?? s.today
  const h = s.habits.find((x) => x.id === id)
  const r = useRange(date, date)
  const [rest, setRest] = useState<number | null>(null)
  if (!h) return <div className="page"><p>That workout is no longer here.</p></div>
  const rows = dayOf(r?.habit_days ?? [], id, date).rows
  const logs = (r?.step_logs ?? []).filter((l) => rows.some((d) => d.occurrence_id === l.occurrence_id))
  const done = h.steps.filter((x) => stepDone(x, rows, logs)).length
  return (
    <div className="page workout">
      <header className="pagehead"><div><button className="link" onClick={() => go('/today')}><ChevronLeft size={15} />Today</button><h1>{h.title}</h1><p>{relDay(date, s.today)}, {done} of {h.steps.length} done</p></div>
        {canGuide(h.steps) && <Button tip="Be led through it, with a timer for each step" small kind="main" onClick={() => setQ({ guide: '1' })}><Play size={14} />Guide me</Button>}
        <Button tip="Change its steps" small onClick={() => open(id)}>Edit routine</Button></header>
      {h.steps.map((x) => <StepCard key={x.id} h={h} x={x} logs={logs} date={date} onSet={() => setRest(Date.now())} />)}
      {done === h.steps.length && h.steps.length > 0 && <section className="next clear"><p><b>Done.</b> It is ticked off for {relDayIn(date, s.today)}.</p><Button tip="Leave this and go to Today" kind="main" onClick={() => go('/today')}>Back to today</Button></section>}
      {q.has('guide') && r && canGuide(h.steps) && <Guide h={h} date={date} rows={rows} logs={logs} close={() => setQ({ guide: null }, true)} />}
      {rest && done < h.steps.length && <Rest from={rest} stop={() => setRest(null)} />}
    </div>
  )
}

function Rest({ from, stop }: { from: number; stop: () => void }) {
  const now = useNow(500)
  const sec = Math.max(0, Math.floor((now - from) / 1000))
  const hit = useRef(false)
  useEffect(() => { if (sec >= 90 && !hit.current) { hit.current = true; navigator.vibrate?.([80, 60, 80]) } }, [sec])
  return <div className={'rest' + (sec >= 90 ? ' over' : '')} role="timer">Rest {Math.floor(sec / 60)}:{String(sec % 60).padStart(2, '0')} <button className="link" onClick={stop}>Hide</button></div>
}

function StepCard({ h, x, logs, date, onSet }: { h: Habit; x: Step; logs: StepLog[]; date: string; onSet: () => void }) {
  const s = useS()
  const u = s.settings.units
  const { data: past } = useQuery<Past[]>(x.kind === 'check' ? null : `/exercise?title=${encodeURIComponent(x.title)}`)
  const before = (past ?? []).filter((p) => wall(p.starts_at, s.tz).slice(0, 10) < date)
  const lastDay = before.map((p) => p.starts_at).sort().at(-1)
  const last = before.filter((p) => p.starts_at === lastDay)
  const mine = logs.filter((l) => l.step_id === x.id)
  const sets = x.kind === 'check' ? 1 : Math.max(x.sets, ...mine.map((l) => l.set_no), 1)
  const [extra, setExtra] = useState(0)
  const send = (set_no: number, v: { reps: number | null; weight_kg: number | null; seconds: number | null }, done: boolean) => act('POST', `/habits/${h.id}/step`, { date, step_id: x.id, set_no, ...v, done })
  if (x.kind === 'check') {
    const on = mine.length > 0
    return <section className="step"><label className="check big"><input type="checkbox" checked={on} onChange={() => send(1, { reps: null, weight_kg: null, seconds: null }, !on)} /><b>{x.title}</b>{x.seconds && <small>{x.seconds}s</small>}</label>{x.note && <p className="dim">{x.note}</p>}</section>
  }
  const say = (p: { reps: number | null; weight_kg: number | null; seconds: number | null }) => [p.weight_kg != null && `${toUnit(p.weight_kg, u)} ${u}`, p.reps != null && `× ${p.reps}`, p.seconds != null && `${p.seconds}s`].filter(Boolean).join(' ')
  return (
    <section className="step">
      <h2>{x.title}</h2>
      {last.length > 0 && <p className="dim">Last time ({monthDay(wall(lastDay!, s.tz).slice(0, 10))}): {last.sort((a, b) => a.set_no - b.set_no).map(say).join(', ')}</p>}
      {x.note && <p className="dim">{x.note}</p>}
      {Array.from({ length: sets + extra }, (_, i) => {
        const n = i + 1
        const cur = mine.find((l) => l.set_no === n)
        // Filled in from what is most likely: this session's set before, then
        // the same set last time, then the plan.
        const g = cur ?? mine.findLast((l) => l.set_no < n) ?? last.find((l) => l.set_no === n) ?? last.at(-1) ?? { reps: x.reps, weight_kg: x.weight_kg, seconds: x.seconds }
        return <SetRow key={n + (cur?.at ?? '') + (g.weight_kg ?? '') + (g.reps ?? '')} n={n} x={x} g={g} on={!!cur} u={u} save={(v, on) => { if (on && !cur) onSet(); void send(n, v, on) }} />
      })}
      <button className="link" onClick={() => setExtra(extra + 1)}>Another set</button>
    </section>
  )
}

/** Counts a hold down, buzzing each half minute (time to change sides) and at the end. */
function Hold({ seconds, label, done }: { seconds: number; label: string; done: () => void }) {
  const [end, setEnd] = useState<number | null>(null)
  const now = useNow(200)
  const left = end === null ? seconds : Math.max(0, Math.ceil((end - now) / 1000))
  const said = useRef(seconds)
  const fin = useRef(done)
  useEffect(() => { fin.current = done })
  useEffect(() => {
    if (end === null || left === said.current) return
    if (left === 0) { navigator.vibrate?.([120, 80, 120]); setEnd(null); fin.current() }
    else if (Math.floor((seconds - left) / 30) > Math.floor((seconds - said.current) / 30)) navigator.vibrate?.(150)
    said.current = left
  }, [left, end, seconds])
  return <button type="button" className={'hold' + (end !== null ? ' on' : '')} aria-label={end === null ? `Time ${label}` : `Stop timing ${label}`} onClick={() => { said.current = seconds; setEnd(end === null ? Date.now() + seconds * 1000 : null) }}>{end === null ? <Play size={14} /> : left}</button>
}

function SetRow({ n, x, g, on, u, save }: { n: number; x: Step; g: { reps: number | null; weight_kg: number | null; seconds: number | null }; on: boolean; u: 'kg' | 'lb'; save: (v: { reps: number | null; weight_kg: number | null; seconds: number | null }, on: boolean) => void }) {
  const [w, setW] = useState(toUnit(g.weight_kg ?? x.weight_kg, u)?.toString() ?? '')
  const [c, setC] = useState((x.kind === 'timed' ? g.seconds ?? x.seconds : g.reps ?? x.reps)?.toString() ?? '')
  const num = (v: string) => (v.trim() === '' || Number.isNaN(+v) ? null : +v)
  const value = () => (x.kind === 'timed' ? { reps: null, weight_kg: null, seconds: num(c) } : { reps: num(c), weight_kg: fromUnit(num(w), u), seconds: null })
  const blur = () => { if (on) save(value(), true) }
  return (
    <div className={'set' + (on ? ' on' : '')}>
      <span>Set {n}</span>
      {x.kind === 'strength' && <label><input inputMode="decimal" value={w} onChange={(e) => setW(e.target.value)} onBlur={blur} aria-label={`${x.title} set ${n} weight`} placeholder="–" />{u}</label>}
      <label><input inputMode="numeric" value={c} onChange={(e) => setC(e.target.value)} onBlur={blur} aria-label={`${x.title} set ${n} ${x.kind === 'timed' ? 'seconds' : 'reps'}`} placeholder="–" />{x.kind === 'timed' ? 'sec' : 'reps'}</label>
      {x.kind === 'timed' && !on && num(c) ? <Hold seconds={num(c)!} label={`${x.title} set ${n}`} done={() => save(value(), true)} /> : null}
      <button type="button" className="setdone" aria-pressed={on} aria-label={`${x.title} set ${n} done`} onMouseDown={(e) => e.preventDefault()} onClick={() => save(value(), !on)}><Check size={20} strokeWidth={3} /></button>
    </div>
  )
}

/** The heaviest set of each session, so progress shows even when reps move. */
export function Progress({ title }: { title: string }) {
  const s = useS()
  const u = s.settings.units
  const { data } = useQuery<Past[]>(`/exercise?title=${encodeURIComponent(title)}`)
  const by = new Map<string, Past>()
  for (const p of data ?? []) { const d = wall(p.starts_at, s.tz).slice(0, 10); const c = by.get(d); const score = (q: Past) => q.weight_kg ?? q.reps ?? q.seconds ?? 0; if (!c || score(p) > score(c)) by.set(d, p) }
  const pts = [...by].sort((a, b) => a[0].localeCompare(b[0])).slice(-30)
  if (pts.length < 2) return null
  const useW = pts.some(([, p]) => p.weight_kg)
  return <Line label={title} unit={useW ? u : pts.some(([, p]) => p.reps) ? 'reps' : 's'} pts={pts.map(([d, p]) => ({ d, v: useW ? toUnit(p.weight_kg ?? 0, u)! : p.reps ?? p.seconds ?? 0 }))} />
}
export function Line({ label, unit, pts, target }: { label: string; unit: string; pts: { d: string; v: number }[]; target?: number | null }) {
  const W = 320, H = 96, vals = pts.map((p) => p.v).concat(target != null ? [target] : [])
  const lo = Math.min(...vals), hi = Math.max(...vals), pad = (hi - lo || Math.abs(hi) || 1) * 0.15
  const t0 = Date.parse(pts[0].d), t1 = Date.parse(pts.at(-1)!.d)
  const x = (d: string) => 6 + ((Date.parse(d) - t0) / Math.max(1, t1 - t0)) * (W - 12), y = (v: number) => 8 + (1 - (v - lo + pad) / (hi - lo + 2 * pad)) * (H - 30)
  const last = pts.at(-1)!
  return (
    <figure className="line"><figcaption><span>{label}</span><b>{last.v} {unit}</b></figcaption>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`${label}, from ${pts[0].v} to ${last.v} ${unit}`}>
        {target != null && <line x1="6" x2={W - 6} y1={y(target)} y2={y(target)} className="ref" />}
        <path d={pts.map((p, i) => `${i ? 'L' : 'M'}${x(p.d).toFixed(1)} ${y(p.v).toFixed(1)}`).join('')} className="left" />
        <circle cx={x(last.d)} cy={y(last.v)} r="4.5" className="end" />
        <text x="6" y={H - 4} className="dim">{monthDay(pts[0].d)}</text><text x={W - 6} y={H - 4} textAnchor="end" className="dim">{monthDay(last.d)}</text>
        {pts.map((p) => <circle key={p.d} cx={x(p.d)} cy={y(p.v)} r="10" fill="transparent" data-tip={`${monthDay(p.d)}: ${p.v} ${unit}`} />)}
      </svg></figure>
  )
}
