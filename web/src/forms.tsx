import { twoSided } from './phases'
import { GripVertical, Plus, X } from 'lucide-react'
import { useState } from 'react'
import { capture } from './capture'
import { addDays, containers, fromUnit, index, nowIn, toUnit } from './lib'
import { DAY_NAMES as NAMES, DAYS } from './repeat'
import { go, open, setQ, useLoc } from './router'
import { act, useS } from './store'
import type { Attrs, ObjType, Schedule, Step } from './types'
import { Button, Dialog, Field, Grow, Icon, Segments, Swatches, Toggle } from './ui'
import { typeName } from './parts'
import { Group, Moment, Reminders, RepeatPick } from './when'

// --- schedules ---------------------------------------------------------------

export type When = { mode: 'days' | 'flex' | 'other'; days: string[]; at: string; count: number; from: string; to: string }

export function readWhen(c?: Schedule): When {
  const w: When = { mode: 'days', days: DAYS, at: '09:00', count: 3, from: '09:00', to: '21:00' }
  if (!c) return w
  if (c.kind === 'fuzzy' && c.period === 'week' && !c.days_allowed?.length) return { ...w, mode: 'flex', count: c.count ?? 3, from: c.window?.[0] ?? w.from, to: c.window?.[1] ?? w.to }
  if (c.kind === 'fixed') {
    if (c.rrule === 'FREQ=DAILY') return { ...w, at: c.at ?? w.at }
    const m = c.rrule?.match(/^FREQ=WEEKLY;BYDAY=([A-Z,]+)$/)
    if (m) return { ...w, days: m[1].split(','), at: c.at ?? w.at }
  }
  return { ...w, mode: 'other' }
}
export const writeWhen = (w: When): Schedule =>
  w.mode === 'flex' ? { kind: 'fuzzy', period: 'week', count: w.count, window: [w.from, w.to] }
    : { kind: 'fixed', rrule: w.days.length === 7 ? 'FREQ=DAILY' : `FREQ=WEEKLY;BYDAY=${DAYS.filter((d) => w.days.includes(d)).join(',')}`, at: w.at }

export function WhenPicker({ w, set, text }: { w: When; set: (w: When) => void; text?: string }) {
  return (
    <div className="when">
      <Segments label="How often" value={w.mode === 'other' ? 'days' : w.mode} set={(mode) => set({ ...w, mode })} options={[['days', 'On set days'], ['flex', 'Some days a week']]} />
      {w.mode === 'other' && <p className="dim">Now: {text}. Choosing a day or time below replaces it.</p>}
      {w.mode === 'flex' ? (
        <div className="three"><Field label="Times a week"><input type="number" min={1} max={7} value={w.count} onChange={(e) => set({ ...w, count: Math.max(1, Math.min(7, +e.target.value || 1)) })} /></Field>
          <Field label="Not before"><Moment kind="time" label="Not before" value={w.from} set={(from) => set({ ...w, from })} /></Field><Field label="Not after"><Moment kind="time" label="Not after" value={w.to} set={(to) => set({ ...w, to })} /></Field></div>
      ) : <>
        <div className="dayset" role="group" aria-label="Days">{DAYS.map((d) => <button key={d} type="button" aria-pressed={w.mode === 'days' && w.days.includes(d)} aria-label={NAMES[d]} onClick={() => { const had = w.days.includes(d); const days = had ? w.days.filter((x) => x !== d) : [...w.days, d]; if (days.length) set({ ...w, mode: 'days', days }) }}>{NAMES[d][0]}</button>)}</div>
        <Field label="At"><Moment kind="time" label="At" value={w.at} set={(at) => set({ ...w, mode: 'days', at })} /></Field>
      </>}
    </div>
  )
}

export function StepsEditor({ steps, set, units }: { steps: Step[]; set: (s: Step[]) => void; units: 'kg' | 'lb' }) {
  const [drag, setDrag] = useState<number | null>(null)
  const put = (i: number, p: Partial<Step>) => set(steps.map((x, k) => (k === i ? { ...x, ...p } : x)))
  const num = (v: string) => (v === '' ? null : +v)
  return (
    <div className="stepsedit">
      {steps.map((x, i) => (
        <div key={i} className={'stepedit' + (drag === i ? ' drag' : '')} onDragOver={(e) => { if (drag !== null) { e.preventDefault(); if (drag !== i) { const n = [...steps]; n.splice(i, 0, n.splice(drag, 1)[0]); set(n); setDrag(i) } } }}>
          <span className="handle" draggable onDragStart={() => setDrag(i)} onDragEnd={() => setDrag(null)} aria-hidden><GripVertical size={14} /></span>
          <Grow value={x.title} placeholder="Step" aria-label={`Step ${i + 1}`} set={(title) => put(i, { title })} />
          <Icon label={`Remove step ${i + 1}`} onClick={() => set(steps.filter((_, k) => k !== i))}><X size={14} /></Icon>
          <div className="plan">
            <select value={x.kind} aria-label={`Step ${i + 1} kind`} onChange={(e) => put(i, { kind: e.target.value as Step['kind'], sets: x.sets || (e.target.value === 'check' ? 1 : 3) })}><option value="check">Tick</option><option value="strength">Sets and reps</option><option value="timed">Timed sets</option></select>
            {x.kind !== 'check' && <label><input type="number" min={1} max={20} value={x.sets || 1} onChange={(e) => put(i, { sets: +e.target.value || 1 })} />sets</label>}
            {x.kind === 'check' ? <label data-tip="How long the guide gives it. Leave empty to go at your own pace."><input type="number" min={0} value={x.seconds ?? ''} placeholder="–" onChange={(e) => put(i, { seconds: num(e.target.value) || null })} />seconds</label> : x.kind === 'strength' ? <><label><input type="number" min={0} value={x.reps ?? ''} onChange={(e) => put(i, { reps: num(e.target.value) })} />reps</label><label><input type="number" min={0} step="any" value={toUnit(x.weight_kg, units) ?? ''} onChange={(e) => put(i, { weight_kg: fromUnit(num(e.target.value), units) })} />{units}</label></>
              : <label><input type="number" min={0} value={x.seconds ?? ''} onChange={(e) => put(i, { seconds: num(e.target.value) })} />seconds</label>}
            {twoSided(x) && <small className="dim">The guide switches sides halfway</small>}
          </div>
          {x.title && <Grow className="cue" value={x.note} placeholder="Cue, such as form, or 30 s each side" aria-label={`Step ${i + 1} cue`} set={(note) => put(i, { note })} />}
        </div>
      ))}
      <Button tip="Add another step to this routine" small onClick={() => set([...steps, { id: '', title: '', kind: steps.at(-1)?.kind ?? 'check', sets: steps.at(-1)?.sets ?? 1, reps: steps.at(-1)?.reps ?? null, weight_kg: null, seconds: null, note: '' }])}><Plus size={14} />Add a step</Button>
    </div>
  )
}

export function HabitExtras({ a, set }: { a: Attrs; set: (a: Attrs) => void }) {
  return <>
    <Field label="Smallest version that still counts" hint="Offered after a couple of misses, so a bad day is not a zero."><input value={a.tiny ?? ''} placeholder="One minute, one set, one line" onChange={(e) => set({ ...a, tiny: e.target.value })} /></Field>
    <Field label="Why it matters to you"><input value={a.why ?? ''} onChange={(e) => set({ ...a, why: e.target.value })} /></Field>
    <Segments label="Follow up" value={a.nag ?? 'gentle'} set={(nag) => set({ ...a, nag })} options={[['off', 'Never ask'], ['gentle', 'Ask once'], ['firm', 'Keep asking']]} />
    <Toggle label="Assume I did it" hint="If you say nothing, the day counts as done. Good for things you rarely miss." on={a.assume === 'done'} set={(v) => set({ ...a, assume: v ? 'done' : 'missed' })} />
    <Field label="Tick itself after this many minutes logged" hint="0 turns it off."><input type="number" min={0} max={600} value={a.auto_minutes ?? 0} onChange={(e) => set({ ...a, auto_minutes: +e.target.value || 0 })} /></Field>
  </>
}

export const PrioritySelect = ({ value, set }: { value: number; set: (v: number) => void }) =>
  <select value={value} onChange={(e) => set(+e.target.value)}><option value={0}>None</option><option value={1}>Low</option><option value={2}>Medium</option><option value={3}>High</option></select>

// --- goals -------------------------------------------------------------------

export function ScopeSelect({ value, set, metric }: { value: string; set: (v: string) => void; metric: string }) {
  const s = useS()
  const ix = index(s.objects)
  return (
    <select value={value} onChange={(e) => set(e.target.value)}>
      <option value="">Everything</option>
      {metric !== 'tasks' && <optgroup label="A habit">{s.habits.map((h) => <option key={h.id} value={h.id}>{h.title}</option>)}</optgroup>}
      <optgroup label="An area or project">{containers(ix).map(({ o, label }) => <option key={o.id} value={o.id}>{label}</option>)}</optgroup>
      {metric === 'minutes' && <optgroup label="A category">{s.categories.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}</optgroup>}
    </select>
  )
}

// --- adding ------------------------------------------------------------------

/** Where the next thing goes on the map. The map sets it when asked to add at a point. */
export const spot: { at: { x: number; y: number } | null } = { at: null }

const kinds: ObjType[] = ['task', 'habit', 'note', 'goal', 'tracker', 'area', 'project']
export function AddDialog() {
  const s = useS()
  const { q, path } = useLoc()
  const ix = index(s.objects)
  const asked = q.get('add') as ObjType
  const [type, setType] = useState<ObjType>(kinds.includes(asked) ? asked : 'task')
  const here = path.startsWith('/map/') ? path.slice(5) : q.get('scope')
  const [parent, setParent] = useState(here ?? '')
  const [title, setTitle] = useState('')
  const [w, setW] = useState(readWhen())
  const [steps, setSteps] = useState<Step[]>([])
  const [remind, setRemind] = useState(true)
  const [a, setA] = useState<Attrs>({})
  const [g, setG] = useState({ metric: 'completions', scope: here ?? '', target: 5, period: 'week', end: addDays(s.today, 30) })
  const [t, setT] = useState({ unit: '', target: '', direction: 'up' })
  const [color, setColor] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  // What the name says fills the boxes in, until one is set by hand.
  const said = capture(title, ...nowIn(s.tz))
  const [own, setOwn] = useState<{ due?: string; repeat?: string; reminders?: string[]; priority?: number; estimate?: number }>({})
  const due = own.due ?? (said.due_on ? said.due_on + (said.due_time ? 'T' + said.due_time : '') : '')
  const repeat = own.repeat ?? said.repeat ?? '', priority = own.priority ?? said.priority ?? 0, estimate = own.estimate ?? said.estimate_minutes ?? 0
  const reminders = (own.reminders ?? (due.length > 10 ? ['m:0'] : [])).filter((r) => r.startsWith('at:') || (r.startsWith('m:') ? due.length > 10 : !!due))
  const named = said.within ? containers(ix).find(({ o }) => o.title.toLowerCase().startsWith(said.within!)) : undefined
  const close = () => { spot.at = null; setQ({ add: null }) }
  const save = async () => {
    setBusy(true)
    const at = spot.at
    const place = { parent_id: parent || null, color, ...(at && parent === (here ?? '') ? at : {}) }
    let name = title.trim()
    const body: any = { type, place }
    if (type === 'task') {
      name = said.title || name
      if (named) place.parent_id = named.o.id
      body.task = { due_on: due.slice(0, 10), due_time: due.slice(11), repeat, reminders, priority, estimate_minutes: estimate, ...(due.slice(0, 10) === s.today ? { focus_on: s.today } : {}) }
    }
    if (type === 'habit') body.habit = { schedule: writeWhen(w), notify: remind, attrs: a, steps: steps.filter((x) => x.title.trim()) }
    if (type === 'goal') body.goal = { metric: g.metric, scope_id: g.scope || null, target: g.metric === 'minutes' ? g.target * 60 : g.target, repeats: g.metric !== 'percent' && g.period !== 'once', period_kind: g.period === 'once' || g.metric === 'percent' ? '' : g.period, end: g.end }
    if (type === 'tracker') body.tracker = { unit: t.unit, target: t.target === '' ? null : +t.target, direction: t.direction }
    body.title = name
    const made = await act<{ id: string }>('POST', '/objects', body)
    setBusy(false)
    if (!made) return
    close()
    if (type === 'note') open(made.id)
    if ((type === 'area' || type === 'project') && !path.startsWith('/map')) go('/map/' + made.id)
  }
  const spots = containers(ix)
  return (
    <Dialog typing title="Add" close={close}>
      <form onSubmit={(e) => { e.preventDefault(); if (title.trim() && !busy) void save() }}>
        <div className="chips kinds" role="radiogroup" aria-label="What to add">{kinds.map((k) => <button key={k} type="button" role="radio" aria-checked={k === type} className="chip" onClick={() => setType(k)}>{typeName[k]}</button>)}<button type="button" className="chip" data-tip="Something at a set time, in the calendar" onClick={() => { spot.at = null; setQ({ add: null, ev: 'new' }) }}>Event</button></div>
        <Field label="Name"><input autoFocus required value={title} onChange={(e) => setTitle(e.target.value)} placeholder={{ task: 'Call the bank tomorrow 2pm !2', habit: 'Night stretch', goal: '10 stretches a week', note: 'Trip ideas', tracker: 'Weight', area: 'Health', project: 'Move house' }[type as 'task']} /></Field>
        {type === 'task' && <>
          {said.title && said.title !== title.trim() && <p className="understood">Saved as <b>{said.title}</b>{named ? `, in ${named.label}` : ''}. The rest filled in the boxes below.</p>}
          <div className="two"><Field label="Due"><Moment kind="both" clear label="Due" placeholder="No date. Try fri 2pm" value={due} set={(v) => setOwn({ ...own, due: v })} /></Field>
            <Field label="Repeats"><RepeatPick rule={repeat} due={due.slice(0, 10) || s.today} set={(r) => setOwn({ ...own, repeat: r, ...(r && !due ? { due: s.today } : {}) })} /></Field></div>
          <Group label="Reminders"><Reminders rules={reminders} date={due.slice(0, 10)} time={due.slice(11)} set={(r) => setOwn({ ...own, reminders: r })} /></Group>
          <div className="two"><Field label="Priority"><PrioritySelect value={priority} set={(p) => setOwn({ ...own, priority: p })} /></Field>
            <Field label="Estimate, in minutes"><input type="number" min={0} step={5} value={estimate || ''} placeholder="None" onChange={(e) => setOwn({ ...own, estimate: Math.max(0, +e.target.value || 0) })} /></Field></div></>}
        {type === 'habit' && <><WhenPicker w={w} set={setW} /><Toggle label="Remind me" on={remind} set={setRemind} />
          <details><summary>Steps</summary><StepsEditor steps={steps} set={setSteps} units={s.settings.units} /></details><details><summary>Making it stick</summary><HabitExtras a={a} set={setA} /></details></>}
        {type === 'goal' && <>
          <Field label="Count"><select value={g.metric} onChange={(e) => setG({ ...g, metric: e.target.value })}><option value="completions">Times habits are done</option><option value="minutes">Hours logged</option><option value="tasks">Tasks finished</option><option value="percent">A percentage I set myself</option></select></Field>
          {g.metric !== 'percent' && <Field label="Of"><ScopeSelect metric={g.metric} value={g.scope} set={(scope) => setG({ ...g, scope })} /></Field>}
          <div className="two">{g.metric !== 'percent' && <Field label={g.metric === 'minutes' ? 'Hours' : 'How many'}><input type="number" min={1} value={g.target} onChange={(e) => setG({ ...g, target: +e.target.value || 1 })} /></Field>}
            {g.metric !== 'percent' && <Field label="Every"><select value={g.period} onChange={(e) => setG({ ...g, period: e.target.value })}><option value="day">Day</option><option value="week">Week</option><option value="month">Month</option><option value="once">Once, by a date</option></select></Field>}
            {(g.period === 'once' || g.metric === 'percent') && <Field label="By"><Moment kind="date" label="By" min={s.today} value={g.end} set={(end) => setG({ ...g, end })} /></Field>}</div></>}
        {type === 'tracker' && <div className="three"><Field label="Unit"><input value={t.unit} placeholder="kg" onChange={(e) => setT({ ...t, unit: e.target.value })} /></Field><Field label="Target"><input type="number" step="any" value={t.target} onChange={(e) => setT({ ...t, target: e.target.value })} /></Field><Field label="Better is"><select value={t.direction} onChange={(e) => setT({ ...t, direction: e.target.value })}><option value="up">Higher</option><option value="down">Lower</option></select></Field></div>}
        {(type === 'area' || type === 'project') && <Swatches value={color} set={setColor} />}
        <Field label="In"><select value={parent} onChange={(e) => setParent(e.target.value)}><option value="">{type === 'task' ? 'Inbox' : 'Top of the map'}</option>{spots.map(({ o, label }) => <option key={o.id} value={o.id}>{label}</option>)}</select></Field>
        <footer><span className="grow" /><Button tip={`Save this ${typeName[type].toLowerCase()} (Enter)`} kind="main" type="submit" disabled={busy}>Add {typeName[type].toLowerCase()}</Button></footer>
      </form>
    </Dialog>
  )
}
