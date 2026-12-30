import { CalendarDays, ChevronLeft, ChevronRight, Clock, Plus, X } from 'lucide-react'
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { capture } from './capture'
import { addDays, clock, daysBetween, dow, hhmm, longDay, mins, monthYear, nowIn, range, relDay, shortDay, weekday, weekdayLetter, weekOf } from './lib'
import { DAY_NAMES, dayCode, DAYS, parts, sayReminder, sayRepeat } from './repeat'
import { useS } from './store'
import { Button, Icon, Segments, useMedia } from './ui'

// Every date and time in Navi is picked here. The box can be typed in, the way
// the add box can: "fri 2pm".

type Kind = 'date' | 'time' | 'both'

/** Reads what was typed into a value for kind, or null when it means nothing. was fills in the half not mentioned. */
export function readMoment(text: string, kind: Kind, was: string, today: string, now: string): string | null {
  const t = text.trim().toLowerCase()
  const iso = t.match(/^(\d{4}-\d\d-\d\d)?t?(\d\d:\d\d)?$/)
  let date = iso?.[1] ?? '', time = iso?.[2] ?? ''
  if (!iso) {
    // "2", "14" and "930" are times when only a time is asked for.
    const bare = t.match(/^(\d{1,2}?)(\d\d)?$/)
    const said = kind === 'time' && bare ? (bare[2] ? `${bare[1]}:${bare[2]}` : `at ${bare[1]}`) : t
    const c = capture(said, today, now)
    if (c.title || c.priority || c.estimate_minutes || c.within || c.repeat) return null
    time = c.due_time ?? ''
    if (c.due_on && !(time && c.focus_on === today && !/today|tonight|\bin \d/.test(t))) date = c.due_on
  }
  if (!date && !time) return null
  const [d0, t0] = kind === 'time' ? ['', was] : [was.slice(0, 10), was.slice(11)]
  if (kind === 'time') return time || null
  if (kind === 'date') return date || null
  date ||= d0 || today
  time ||= t0
  return time ? `${date}T${time}` : date
}

export function sayMoment(v: string, today: string, long = false): string {
  if (!v) return ''
  if (v.length === 5) return clock(v)
  const d = v.slice(0, 10)
  const near = Math.abs(daysBetween(today, d)) < 2
  const day = near ? relDay(d, today) : d.slice(0, 4) === today.slice(0, 4) || daysBetween(today, d) < 300 && d > today ? shortDay(d) : `${shortDay(d)} ${d.slice(0, 4)}`
  return day + (v.length > 10 ? `${long ? ' at ' : ', '}${clock(v)}` : '')
}

/**
 * A date, a time, or both. value is YYYY-MM-DD, HH:MM or YYYY-MM-DDTHH:MM; with
 * kind both and no timed, the time may be left out.
 */
export function Moment({ kind, value, set, min, max, label, timed, clear, required, placeholder }: {
  kind: Kind; value: string; set: (v: string) => void; min?: string; max?: string; label?: string
  timed?: boolean; clear?: boolean; required?: boolean; placeholder?: string
}) {
  const s = useS()
  const [today, now] = [s.today, nowIn(s.tz)[1]]
  const touch = useMedia('(pointer: coarse)')
  const [text, setText] = useState<string | null>(null) // what is being typed
  const [at, setAt] = useState<{ x: number; y: number; h: number } | null>(null)
  const [bad, setBad] = useState(false)
  const box = useRef<HTMLSpanElement>(null), pop = useRef<HTMLDivElement>(null), input = useRef<HTMLInputElement>(null)
  const [month, setMonth] = useState('')
  const hintId = useId()
  const ok = (v: string) => (!min || v.slice(0, min.length) >= min) && (!max || v.slice(0, max.length) <= max)
  const open = () => {
    if (at) return
    const r = box.current!.getBoundingClientRect(), w = kind === 'both' ? 372 : kind === 'date' ? 272 : 150, h = kind === 'time' ? 262 : 354
    const up = r.bottom + h + 8 > innerHeight && r.top > innerHeight - r.bottom
    setMonth((value.length >= 10 ? value : today).slice(0, 8) + '01')
    setAt({ x: Math.max(8, Math.min(r.left, innerWidth - w - 8)), y: up ? Math.max(8, r.top - h - 4) : Math.min(r.bottom + 4, Math.max(8, innerHeight - h - 8)), h })
  }
  const shut = () => { setAt(null); setText(null); setBad(false) }
  const commit = (v: string) => { setText(null); setBad(false); if (v !== value) set(v) }
  const typed = () => {
    if (text === null) return true
    if (!text.trim()) { if (clear) commit(''); else setText(null); return true }
    const v = readMoment(text, kind, value, today, now)
    const full = v && kind === 'both' && timed && v.length === 10 ? `${v}T09:00` : v
    if (!full || !ok(full)) { setBad(true); return false }
    commit(full)
    return true
  }
  useEffect(() => {
    if (!at) return
    pop.current?.showPopover?.()
    const away = (e: Event) => { const n = e.target as Node; if (!pop.current?.contains(n) && !box.current?.contains(n)) { typed(); shut() } }
    // Only a scroll that carries the box away closes the picker; a long text
    // scrolling inside the box does not, and what was typed is kept either way.
    const was = box.current!.getBoundingClientRect()
    const moved = (e: Event) => {
      if (!(e.target as Node).contains(box.current) || e.target === box.current) return
      const r = box.current!.getBoundingClientRect()
      if (Math.abs(r.top - was.top) + Math.abs(r.left - was.left) > 2) setAt(null)
    }
    addEventListener('pointerdown', away, true)
    addEventListener('scroll', moved, true)
    return () => { removeEventListener('pointerdown', away, true); removeEventListener('scroll', moved, true) }
  })
  const date = kind === 'time' ? '' : value.slice(0, 10), time = kind === 'time' ? value : value.slice(11)
  const pickDate = (d: string) => {
    commit(kind === 'date' ? d : time ? `${d}T${time}` : timed ? `${d}T09:00` : d)
    if (kind === 'date') shut()
  }
  const pickTime = (t: string) => { commit(kind === 'time' ? t : `${date || today}T${t}`); shut() }
  const step = (n: number) => {
    if (kind === 'time') return commit(hhmm((((value ? mins(value) : mins(now)) + n * 15) % 1440 + 1440) % 1440))
    const d = addDays(date || today, n)
    if (ok(d)) commit(kind === 'both' && time ? `${d}T${time}` : kind === 'both' && timed ? `${d}T09:00` : d)
  }
  const keys = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); if (!at) open(); else step(e.key === 'ArrowDown' ? 1 : -1) }
    if (e.key === 'Enter' && text !== null) { e.preventDefault(); if (typed()) shut() }
    if (e.key === 'Escape' && (at || text !== null)) { e.preventDefault(); e.stopPropagation(); shut() }
  }
  const says = text !== null ? readMoment(text, kind, value, today, now) : null
  const hint = kind === 'time' ? 'Type a time: 2pm' : kind === 'date' ? 'Type a day: fri' : 'Type it: fri 2pm'
  return (
    <span className={'moment ' + kind} ref={box}>
      <input ref={input} type="text" autoComplete="off" role="combobox" aria-expanded={!!at} aria-haspopup="dialog" aria-label={label} aria-invalid={bad || undefined} aria-describedby={hintId} inputMode={touch ? 'none' : undefined}
        required={required} placeholder={placeholder ?? (kind === 'time' ? 'No time' : 'No date')} value={text ?? sayMoment(value, today)}
        onClick={open} onFocus={(e) => { if (!touch) e.target.select() }} onChange={(e) => { setText(e.target.value); setBad(false); open() }} onKeyDown={keys}
        onBlur={(e) => { if (!pop.current?.contains(e.relatedTarget)) { typed(); shut() } }} />
      <span id={hintId} hidden>{hint}</span>
      {clear && value ? <Icon label={`Clear ${label?.toLowerCase() ?? (kind === 'time' ? 'time' : 'date')}`} onClick={() => { commit(''); shut() }}><X size={14} /></Icon>
        : kind === 'time' ? <Clock size={15} aria-hidden /> : <CalendarDays size={15} aria-hidden />}
      {at && (
        <div ref={pop} className={'picker ' + kind} popover="manual" role="dialog" aria-label={kind === 'time' ? 'Pick a time' : 'Pick a day'} style={{ left: at.x, top: at.y }} onMouseDown={(e) => e.preventDefault()}>
          {text !== null && <p className={'reads' + (bad ? ' late' : '')}>{says ? sayMoment(says, today, true) : bad ? 'That is not a time I know. Try fri 2pm.' : hint}</p>}
          <div className="pickcols">
            {kind !== 'time' && <Month month={month} setMonth={setMonth} date={date} pick={pickDate} ok={ok} today={today} start={s.settings.week_start} />}
            {kind !== 'date' && <Times value={time} pick={pickTime} now={now} none={kind === 'both' && !timed && !!time ? () => { commit(date); shut() } : undefined} />}
          </div>
        </div>
      )}
    </span>
  )
}

function Month({ month, setMonth, date, pick, ok, today, start }: { month: string; setMonth: (m: string) => void; date: string; pick: (d: string) => void; ok: (d: string) => boolean; today: string; start: number }) {
  const first = weekOf(month, start)
  const by = (n: number) => { const t = new Date(month + 'T00:00Z'); t.setUTCMonth(t.getUTCMonth() + n); setMonth(t.toISOString().slice(0, 10)) }
  const sat = addDays(today, (6 - dow(today) + 7) % 7 || 7), mon = addDays(today, (1 - dow(today) + 7) % 7 || 7)
  const quick = ([['Today', today], ['Tomorrow', addDays(today, 1)], [weekday(sat), sat], [`Next ${weekday(mon)}`, mon]] as [string, string][]).filter(([, d]) => ok(d))
  return (
    <div className="monthpick">
      {quick.length > 0 && <div className="quick">{quick.map(([l, d]) => <button key={l} type="button" tabIndex={-1} aria-label={longDay(d)} onClick={() => pick(d)}>{l}</button>)}</div>}
      <header><b>{monthYear(month)}</b><Icon label="Earlier month" tabIndex={-1} onClick={() => by(-1)}><ChevronLeft size={16} /></Icon><Icon label="Later month" tabIndex={-1} onClick={() => by(1)}><ChevronRight size={16} /></Icon></header>
      <div className="grid">{range(first, 7).map((d) => <small key={d} aria-hidden>{weekdayLetter(d)}</small>)}
        {range(first, 42).map((d) => <button key={d} type="button" tabIndex={-1} aria-label={longDay(d)} aria-pressed={d === date} disabled={!ok(d)} className={(d.slice(0, 7) !== month.slice(0, 7) ? 'out ' : '') + (d === today ? 'today' : '')} onClick={() => pick(d)}>{+d.slice(8)}</button>)}</div>
    </div>
  )
}

function Times({ value, pick, now, none }: { value: string; pick: (t: string) => void; now: string; none?: () => void }) {
  const list = useRef<HTMLDivElement>(null)
  const all = Array.from({ length: 48 }, (_, i) => hhmm(i * 30))
  if (value && !all.includes(value)) all.splice(all.findIndex((t) => t > value) >= 0 ? all.findIndex((t) => t > value) : 48, 0, value)
  // On the next frame: until the popover is up, nothing in it has a place.
  useLayoutEffect(() => { const f = requestAnimationFrame(() => {
    if (!list.current) return
    const want = value || (now < '08:00' ? '08:00' : now)
    const at = [...list.current.children].find((x) => (x as HTMLElement).dataset.t! >= want) as HTMLElement | undefined
    if (at) list.current.scrollTop = at.offsetTop - 70
  }); return () => cancelAnimationFrame(f) }, [value])
  return (
    <div className="timepick">
      {none && <button type="button" tabIndex={-1} aria-label="No time" className="notime" onClick={none}>No time</button>}
      <div ref={list} role="listbox" aria-label="Time">{all.map((t) => <button key={t} type="button" tabIndex={-1} role="option" data-t={t} aria-selected={t === value} aria-label={clock(t)} onClick={() => pick(t)}>{clock(t)}</button>)}</div>
    </div>
  )
}

// --- repeating ---------------------------------------------------------------

const UNITS: [string, string][] = [['DAILY', 'day'], ['WEEKLY', 'week'], ['MONTHLY', 'month'], ['YEARLY', 'year']]

/** How often something comes back. A rule without a day repeats on the day of due. */
export function RepeatPick({ rule, set, due, label = 'Repeats' }: { rule: string; set: (r: string) => void; due: string; label?: string }) {
  const [custom, setCustom] = useState(false)
  const day = dayCode(due)
  const usual = ['FREQ=DAILY', 'FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR', 'FREQ=WEEKLY', 'FREQ=WEEKLY;INTERVAL=2', 'FREQ=MONTHLY', 'FREQ=YEARLY']
  // A rule that names the day it would have fallen on anyway is the plain one.
  const plain = rule.replace(new RegExp(`;BYDAY=${day}$`), '').replace(/;BYMONTH=\d+/, '').replace(new RegExp(`;BYMONTHDAY=${+due.slice(8)}$`), '')
  const shown = usual.includes(plain) ? plain : rule
  const p = parts(rule || 'FREQ=WEEKLY'), n = +(p.INTERVAL ?? 1), days = (p.BYDAY ?? day).split(',')
  const write = (freq: string, every: number, on: string[]) => set(`FREQ=${freq}` + (every > 1 ? `;INTERVAL=${every}` : '') + (freq === 'WEEKLY' ? `;BYDAY=${DAYS.filter((d) => on.includes(d)).join(',')}` : ''))
  const word = (r: string) => { const t = sayRepeat(r, due); return t[0].toUpperCase() + t.slice(1) }
  return (
    <div className="repeat">
      <select aria-label={label} value={custom ? 'custom' : shown} onChange={(e) => { const v = e.target.value; setCustom(v === 'custom'); if (v !== 'custom') set(v); else if (!rule) set('FREQ=WEEKLY;INTERVAL=2;BYDAY=' + day) }}>
        <option value="">Does not repeat</option>
        {usual.map((r) => <option key={r} value={r}>{word(r)}</option>)}
        {rule && !usual.includes(plain) && <option value={rule}>{word(rule)}</option>}
        <option value="custom">Something else…</option>
      </select>
      {custom && <div className="customrepeat"><span className="inline">Every <input type="number" min={1} max={99} aria-label="How many" value={n} onChange={(e) => write(p.FREQ, Math.max(1, Math.min(99, +e.target.value || 1)), days)} />
        <select aria-label="Unit" value={p.FREQ} onChange={(e) => write(e.target.value, n, days)}>{UNITS.map(([v, l]) => <option key={v} value={v}>{l}{n > 1 ? 's' : ''}</option>)}</select></span>
        {p.FREQ === 'WEEKLY' && <div className="dayset" role="group" aria-label="Days">{DAYS.map((d) => <button key={d} type="button" aria-pressed={days.includes(d)} aria-label={DAY_NAMES[d]} onClick={() => { const on = days.includes(d) ? days.filter((x) => x !== d) : [...days, d]; if (on.length) write('WEEKLY', n, on) }}>{DAY_NAMES[d][0]}</button>)}</div>}</div>}
    </div>
  )
}

// --- reminders ---------------------------------------------------------------

/** The reminders on one thing. date and time are its own, and may be missing. */
export function Reminders({ rules, set, date, time }: { rules: string[]; set: (r: string[]) => void; date?: string | null; time?: string | null }) {
  const s = useS()
  const [adding, setAdding] = useState(false)
  const [mode, setMode] = useState<'day' | 'before' | 'at'>('day')
  const [n, setN] = useState(30), [unit, setUnit] = useState(1), [back, setBack] = useState(0), [hm, setHm] = useState('09:00'), [when, setWhen] = useState('')
  const add = (r: string) => { if (!rules.includes(r)) set([...rules, r]); setAdding(false) }
  const quick = [...(time ? ['m:0', 'm:10', 'm:30', 'm:60'] : []), ...(date ? ['d:0:09:00', 'd:1:17:00'] : [])].filter((r) => !rules.includes(r))
  const modes: [typeof mode, string, string?][] = [...(date ? [['day', 'On a day', 'A clock time on the day, or some days before'] as [typeof mode, string, string]] : []), ...(time ? [['before', 'Before', 'Some minutes, hours or days ahead'] as [typeof mode, string, string]] : []), ['at', 'Exact time', 'Any date and time']]
  const now = modes.some(([m]) => m === mode) ? mode : modes[0][0]
  const custom = now === 'day' ? `d:${back}:${hm}` : now === 'before' ? `m:${Math.min(20160, n * unit)}` : when ? `at:${when}` : ''
  return (
    <div className="reminders">
      <div className="chips">
        {rules.map((r) => <span key={r} className="chip set">{sayReminder(r)}<button type="button" className="plain" aria-label={`Remove the reminder ${sayReminder(r).toLowerCase()}`} onClick={() => set(rules.filter((x) => x !== r))}><X size={13} /></button></span>)}
        <button type="button" className="chip" data-tip="Be told about it on Telegram" aria-expanded={adding} onClick={() => setAdding(!adding)}><Plus size={13} />{rules.length ? 'Another' : 'Add a reminder'}</button>
      </div>
      {adding && <div className="addreminder">
        {quick.length > 0 && <div className="chips">{quick.map((r) => <button key={r} type="button" className="chip" onClick={() => add(r)}>{sayReminder(r)}</button>)}</div>}
        {modes.length > 1 && <Segments label="Kind of reminder" value={now} set={setMode} options={modes} />}
        <div className="inline">
          {now === 'day' && <><select aria-label="Which day" value={back} onChange={(e) => setBack(+e.target.value)}><option value={0}>That day</option><option value={1}>The day before</option>{[2, 3, 7, 14].map((d) => <option key={d} value={d}>{d} days before</option>)}</select><Moment kind="time" label="Reminder time" value={hm} set={setHm} /></>}
          {now === 'before' && <><input type="number" min={0} aria-label="How long before" value={n} onChange={(e) => setN(Math.max(0, +e.target.value))} /><select aria-label="Unit" value={unit} onChange={(e) => setUnit(+e.target.value)}><option value={1}>minutes before</option><option value={60}>hours before</option><option value={1440}>days before</option></select></>}
          {now === 'at' && <Moment kind="both" timed label="Remind me at" min={s.today} placeholder="fri 2pm" value={when} set={setWhen} />}
          <Button tip="Add this reminder" small disabled={!custom} onClick={() => add(custom)}>Add</Button>
        </div>
      </div>}
    </div>
  )
}

/** A labelled group for controls that are more than one input, where a label element would swallow clicks. */
export function Group({ label, children, hint }: { label: string; children: ReactNode; hint?: ReactNode }) {
  return <div className="field" role="group" aria-label={label}><span>{label}</span>{children}{hint && <small>{hint}</small>}</div>
}
