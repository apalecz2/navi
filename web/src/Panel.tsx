import { Archive, ArrowUpRight, CalendarPlus, Pencil, Plus, X } from 'lucide-react'
import { Suspense, useState } from 'react'
import { HabitExtras, PrioritySelect, readWhen, StepsEditor, WhenPicker, writeWhen } from './forms'
import { addDays, clock, containers, dur, entryMinutes, index, isContainer, monthDay, pathOf, plural, relDay, wall, within } from './lib'
import { openObject, TaskAdd, toTask, TypeIcon, typeName } from './parts'
import { HabitView, TaskView } from './Doing'
import { part } from './load'
import { Group, Moment, Reminders, RepeatPick } from './when'
import { go, open, setQ, useLoc } from './router'
import { act, toast, useQuery, useRange, useS } from './store'
import type { Goal, Habit, HistoryRow, Link, Obj, Step, Task, Tracker, TrackerLog } from './types'
import { Button, Edit, Field, Icon, Swatches, Toggle } from './ui'
import { GoalBar, GoalHistory } from './views/Work'
import { Line } from './views/Workout'

const NoteEditor = part(() => import('./Note'))
const patch = (o: Obj, f: object) => act('PATCH', '/objects', { [o.id]: f })

export async function archive(o: Obj) {
  const s = await act('DELETE', `/objects/${o.id}`)
  if (s) toast(`${o.title || typeName[o.type]} archived`, { undo: true })
  return !!s
}

export function Panel() {
  const s = useS()
  const { q, path } = useLoc()
  const id = q.get('o')!
  const ix = index(s.objects)
  let o = ix.by.get(id)
  if (o?.type === 'shortcut' && o.target_id) o = ix.by.get(o.target_id)
  const close = () => open(null)
  const [editing, setEditing] = useState(false)
  if (!o) return <aside className="panel"><header><span className="grow" /><Icon label="Close" onClick={close}><X size={18} /></Icon></header><p className="dim">This was archived or removed.</p></aside>
  const O = o
  const journal = s.notes.find((n) => n.id === O.id)?.journal_on
  const inside = within(ix, O.id)!
  const does = O.type === 'habit' || O.type === 'task' // these open ready to do, not to change
  const rename = (title: string) => { if (title.trim() || O.type === 'text') void (O.type === 'task' ? act('PATCH', `/tasks/${O.id}`, { title }) : patch(O, { title: title.trim() })) }
  return (
    <aside className={'panel' + (O.type === 'note' ? ' wide' : '')} aria-label={O.title || typeName[O.type]} onKeyDown={(e) => { if (e.key === 'Escape' && !(e.target as Element).closest('input,textarea,select,.prose')) close() }}>
      <header>
        <span className="kind"><TypeIcon type={O.type} />{typeName[O.type]}</span><span className="grow" />
        {does && <Button small tip={editing ? 'Back to just what you need to do it' : 'Change its name, dates, reminders, steps and place'} onClick={() => setEditing(!editing)}>{editing ? 'Finish editing' : <><Pencil size={13} />Edit</>}</Button>}
        {!path.startsWith('/map') && <Icon label="Show on the map" onClick={() => go(`/map${O.parent_id ? '/' + O.parent_id : ''}?o=${O.id}`)}><ArrowUpRight size={17} /></Icon>}
        <Icon label="Close" onClick={close}><X size={18} /></Icon>
      </header>
      <div className="panelbody">
        {does && !editing ? <>
          <h2 className="title">{O.title}</h2>
          {O.type === 'habit' ? s.habits.filter((h) => h.id === O.id).map((h) => <HabitView key={h.id} h={h} />) : s.tasks.filter((t) => t.id === O.id).map((t) => <TaskView key={t.id} t={t} />)}
          <History id={O.id} />
        </> : <>
        {journal ? <h2 className="title">{relDay(journal, s.today)}, {monthDay(journal)}</h2> : <Edit area className="title" aria-label="Name" value={O.title} save={rename} />}
        {O.type === 'habit' && s.habits.filter((h) => h.id === O.id).map((h) => <HabitDetail key={h.id} h={h} />)}
        {O.type === 'task' && s.tasks.filter((t) => t.id === O.id).map((t) => <TaskDetail key={t.id} t={t} />)}
        {O.type === 'goal' && s.goals.filter((g) => g.id === O.id).map((g) => <GoalDetail key={g.id} g={g} />)}
        {O.type === 'tracker' && s.trackers.filter((t) => t.id === O.id).map((t) => <TrackerDetail key={t.id} t={t} />)}
        {O.type === 'note' && <Suspense fallback={<div className="skeleton" />}><NoteEditor id={O.id} /></Suspense>}
        {isContainer(O.type) && <>
          <div className="acts"><Button tip="Go inside it" kind="main" onClick={() => go('/map/' + O.id)}>Open on the map</Button><Button tip="See its tasks as a board" onClick={() => go('/board?scope=' + O.id)}>Board</Button></div>
          <p className="dim">{plural(inside.size - 1, 'thing')} inside.</p>
          <h3>Add a task here</h3><TaskAdd parent={O.id} /></>}
        {O.type === 'view' && <ViewDetail o={O} />}
        {!journal && <Place o={O} />}
        <Links o={O} />
        <History id={O.id} />
        {!journal && <Button tip="Put it away. You can undo this." kind="danger" small onClick={async () => { if (await archive(O)) close() }}><Archive size={14} />{s.tasks.some((t) => t.id === O.id && t.repeat) ? 'Archive and stop repeating' : 'Archive'}</Button>}
        </>}
      </div>
    </aside>
  )
}

function Place({ o }: { o: Obj }) {
  const s = useS()
  const ix = index(s.objects)
  const mine = within(ix, o.id)!
  return (
    <section className="place">
      <Field label="In" row><select value={o.parent_id ?? ''} onChange={(e) => patch(o, { parent_id: e.target.value || null })}><option value="">Top of the map</option>{containers(ix).filter(({ o: c }) => !mine.has(c.id)).map(({ o: c, label }) => <option key={c.id} value={c.id}>{label}</option>)}</select></Field>
      <Swatches value={o.color} set={(color) => patch(o, { color })} />
    </section>
  )
}

const said: Record<Link['relation'], [string, string]> = { relates_to: ['Related to', 'Related to'], supports: ['Supports', 'Supported by'], blocks: ['Blocks', 'Blocked by'] }
function Links({ o }: { o: Obj }) {
  const s = useS()
  const ix = index(s.objects)
  const [adding, setAdding] = useState(false)
  const [q, setQ_] = useState('')
  const [rel, setRel] = useState<Link['relation']>(o.type === 'habit' ? 'supports' : 'relates_to')
  const links = s.links.filter((l) => l.from_id === o.id || l.to_id === o.id)
  const hits = q ? s.objects.filter((x) => x.id !== o.id && x.title.toLowerCase().includes(q.toLowerCase()) && !['view', 'text', 'shape', 'shortcut'].includes(x.type)).slice(0, 6) : []
  return (
    <section><h3>Links <Icon label="Add a link" onClick={() => setAdding(!adding)}><Plus size={15} /></Icon></h3>
      {adding && <div className="linkadd"><select aria-label="Relation" value={rel} onChange={(e) => setRel(e.target.value as any)}>{Object.entries(said).map(([k, [a]]) => <option key={k} value={k}>{a}</option>)}</select><input autoFocus aria-label="Link to" placeholder="Find something" value={q} onChange={(e) => setQ_(e.target.value)} />
        {hits.map((h) => <button key={h.id} type="button" className="hit" onClick={async () => { if (await act('POST', '/links', { from_id: o.id, to_id: h.id, relation: rel })) { setAdding(false); setQ_('') } }}><TypeIcon type={h.type} />{h.title}<small>{pathOf(ix, h.parent_id).map((p) => p.title).join(' / ')}</small></button>)}</div>}
      {links.map((l) => { const out = l.from_id === o.id; const other = ix.by.get(out ? l.to_id : l.from_id); return other && (
        <p key={l.id} className="linkrow"><small>{said[l.relation]?.[out ? 0 : 1] ?? l.relation}</small><button type="button" className="plain" data-tip="Open details" onClick={() => openObject(other)}><TypeIcon type={other.type} />{other.title}</button><Icon label={`Remove the link to ${other.title}`} onClick={() => act('DELETE', `/links/${l.id}`)}><X size={13} /></Icon></p>) })}
      {!links.length && !adding && <p className="dim">Not linked to anything.</p>}
    </section>
  )
}

const by: Record<string, string> = { web: 'you', claude: 'Claude', telegram: 'you, from Telegram', calendar: 'the calendar', coach: 'Navi', import: 'an import' }
function History({ id }: { id: string }) {
  const s = useS()
  const [on, setOn] = useState(false)
  const { data } = useQuery<HistoryRow[]>(on ? `/history/${id}` : null)
  const word = (h: HistoryRow) => {
    const keys = Object.keys(h.after ?? {}).filter((k) => !['x', 'y', 'w', 'h', 'z', 'updated_at'].includes(k))
    if (h.kind.includes('creat')) return 'Created'
    if (keys.includes('archived_at')) return h.after.archived_at ? 'Archived' : 'Brought back'
    if (keys.includes('status')) return `Marked ${h.after.status}`
    if (!keys.length) return 'Moved'
    return `Changed ${keys.map((k) => k.replace(/_(on|id)$/, '').replace(/_/g, ' ')).join(', ')}`
  }
  return <details onToggle={(e) => setOn(e.currentTarget.open)}><summary>History</summary>{data?.map((h) => <p key={h.seq} className={'hist' + (h.undone ? ' undone' : '')}>{word(h)} by {by[h.source] ?? h.source}<small>{relDay(wall(h.at, s.tz).slice(0, 10), s.today)} {clock(wall(h.at, s.tz))}</small></p>)}</details>
}

function HabitDetail({ h }: { h: Habit }) {
  const s = useS()
  const [w, setW] = useState(readWhen(h.schedule))
  const [steps, setSteps] = useState<Step[]>(h.steps)
  const [attrs, setAttrs] = useState(h.attrs)
  const save = (b: object) => act('PATCH', `/habits/${h.id}`, b, { done: 'Saved' })
  const newWhen = w.mode !== 'other' && JSON.stringify(writeWhen(w)) !== JSON.stringify(writeWhen(readWhen(h.schedule)))
  const newSteps = JSON.stringify(steps) !== JSON.stringify(h.steps)
  const newAttrs = JSON.stringify(attrs) !== JSON.stringify(h.attrs)
  const until = h.paused_until && Date.parse(h.paused_until) > Date.now() ? wall(h.paused_until, s.tz).slice(0, 10) : null
  const pause = (days: number) => act('POST', `/habits/${h.id}/pause`, { until: new Date(Date.now() + days * 864e5).toISOString() }, { done: `Paused for ${plural(days, 'day')}. Those days will not count as missed.` })
  return <>
    <section><h3>When</h3><WhenPicker w={w} set={setW} text={h.schedule_text} />{newWhen && <Button tip="Use this schedule from now on" kind="main" small onClick={() => save({ schedule: writeWhen(w) })}>Save schedule</Button>}<Toggle label="Remind me" on={h.notify} set={(notify) => save({ notify })} />
      {until ? <p className="note">Paused until {relDay(until, s.today)}. <button className="link" onClick={() => act('POST', `/habits/${h.id}/pause`, {})}>Resume</button></p> : <p className="dim">Pause for <button className="link" onClick={() => pause(1)}>a day</button>, <button className="link" onClick={() => pause(7)}>a week</button> or <button className="link" onClick={() => pause(28)}>four weeks</button>.</p>}</section>
    <section><h3>Steps</h3><StepsEditor steps={steps} set={setSteps} units={s.settings.units} />{newSteps && <Button tip="Keep these steps" kind="main" small onClick={async () => { const keep = steps.filter((x) => x.title.trim()); if (await save({ steps: keep })) setSteps(keep) }}>Save steps</Button>}</section>
    <section><h3>Making it stick</h3><HabitExtras a={attrs} set={setAttrs} />{newAttrs && <Button tip="Keep these settings" kind="main" small onClick={() => save({ attrs })}>Save</Button>}</section>
    <div className="acts"><Button tip="For something with no streak to keep: it waits until it is done, then comes back" small onClick={() => toTask(h)}>Make it a repeating task</Button></div>
    <Field label="Notes"><Edit area value={h.notes} save={(notes) => save({ notes })} /></Field>
  </>
}

function TaskDetail({ t }: { t: Task }) {
  const s = useS()
  const save = (b: object) => act('PATCH', `/tasks/${t.id}`, b)
  const from = addDays(s.today, -60)
  const r = useRange(from, s.today)
  const spent = (r?.time ?? []).filter((e) => e.object_id === t.id).reduce((n, e) => n + entryMinutes(e), 0)
  return <>
    <Field label="Status" row><select value={t.status} onChange={(e) => save({ status: e.target.value })}>{[['backlog', 'Someday'], ['todo', 'To do'], ['doing', 'Doing'], ['waiting', 'Waiting'], ['done', 'Done'], ['dropped', 'Dropped']].map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select></Field>
    <Field label="Due" row><Moment kind="both" clear label="Due" placeholder="No date. Try fri 2pm" value={(t.due_on ?? '') + (t.due_time ? 'T' + t.due_time : '')} set={(v) => save({ due_on: v.slice(0, 10), due_time: v.slice(11) })} /></Field>
    <Field label="Repeats" row><RepeatPick rule={t.repeat} due={t.due_on ?? s.today} set={(repeat) => save({ repeat })} /></Field>
    <Group label="Reminders"><Reminders rules={t.reminders} date={t.due_on} time={t.due_time} set={(reminders) => save({ reminders })} /></Group>
    <Field label="Priority" row><PrioritySelect value={t.priority} set={(priority) => save({ priority })} /></Field>
    <Field label="Estimate" row><span className="inline"><Edit type="number" min={0} aria-label="Estimate in minutes" value={String(t.estimate_minutes ?? '')} save={(v) => save({ estimate_minutes: +v || 0 })} /> min{spent > 0 && <small>{dur(spent)} spent</small>}</span></Field>
    <Toggle label="Do today" on={t.focus_on === s.today} set={(v) => save({ focus_on: v ? s.today : '' })} />
    <div className="acts"><Button tip="Book time for it in the calendar" onClick={() => setQ({ ev: 'new', task: t.id })}><CalendarPlus size={15} />Set time aside</Button></div>
    <Field label="Notes"><Edit area value={t.notes} save={(notes) => save({ notes })} placeholder="Details, links, next step" /></Field>
  </>
}

function GoalDetail({ g }: { g: Goal }) {
  const s = useS()
  const ix = index(s.objects)
  const save = (b: object) => act('PATCH', `/goals/${g.id}`, b, { done: 'Saved' })
  const what = { completions: 'times habits are done', minutes: 'time logged', tasks: 'tasks finished', percent: 'progress you set' }[g.metric]
  const of = g.scope_id ? ix.by.get(g.scope_id)?.title ?? s.categories.find((c) => c.id === g.scope_id)?.name : null
  const unit = g.metric === 'minutes' ? 60 : 1
  return <>
    <GoalBar g={g} s={s} />
    <p className="dim">Counts {what}{of ? ` in ${of}` : ''}{g.repeats ? `, every ${g.period_kind}` : `, by ${monthDay(g.period_end)}`}.</p>
    {g.metric === 'percent' ? <><Field label="Progress"><input type="range" min={0} max={100} step={5} defaultValue={g.percent} key={g.percent} onPointerUp={(e) => save({ percent: +e.currentTarget.value })} onKeyUp={(e) => save({ percent: +e.currentTarget.value })} /></Field><Field label="Note"><Edit value={g.note} save={(note) => save({ note, percent: g.percent })} /></Field></>
      : <Field label={g.metric === 'minutes' ? 'Target hours' : 'Target'} row><Edit type="number" min={1} value={String(g.target / unit)} save={(v) => +v > 0 && save({ target: Math.round(+v * unit) })} /></Field>}
    {g.repeats && <section><h3>Past {g.period_kind}s</h3><GoalHistory g={g} /></section>}
  </>
}

function TrackerDetail({ t }: { t: Tracker }) {
  const s = useS()
  const r = useRange(addDays(s.today, -364), s.today)
  const logs: TrackerLog[] = (r?.tracker_logs ?? t.logs ?? []).filter((l) => l.tracker_id === t.id)
  const [date, setDate] = useState(s.today)
  const [v, setV] = useState('')
  const save = (b: Partial<Tracker>) => act('PUT', `/trackers/${t.id}`, { unit: t.unit, target: t.target, direction: t.direction, ...b })
  return <>
    <form className="inline" onSubmit={async (e) => { e.preventDefault(); if (v !== '' && (await act('POST', `/trackers/${t.id}/log`, { date, value: +v.replace(',', '.'), note: '' }))) setV('') }}><Moment kind="date" label="Day" max={s.today} value={date} set={setDate} /><input inputMode="decimal" aria-label="Value" value={v} placeholder={t.unit || 'Value'} onChange={(e) => setV(e.target.value)} /><Button tip="Record this number" kind="main" type="submit">Log</Button></form>
    {logs.length > 1 ? <Line label="Last year" unit={t.unit} pts={logs.map((l) => ({ d: l.on_date, v: l.value }))} target={t.target} /> : <p className="dim">Two entries make a chart.</p>}
    <div className="three"><Field label="Unit"><Edit value={t.unit} save={(unit) => save({ unit })} /></Field><Field label="Target"><Edit type="number" step="any" value={String(t.target ?? '')} save={(x) => save({ target: x === '' ? null : +x })} /></Field><Field label="Better is"><select value={t.direction} onChange={(e) => save({ direction: e.target.value as any })}><option value="up">Higher</option><option value="down">Lower</option></select></Field></div>
    {logs.length > 0 && <details><summary>Every entry</summary>{[...logs].reverse().map((l) => <p key={l.on_date} className="hist">{l.value} {t.unit}<small>{monthDay(l.on_date)} <button className="link" onClick={() => act('POST', `/trackers/${t.id}/log`, { date: l.on_date, value: null, note: '' })}>Remove</button></small></p>)}</details>}
  </>
}

export const viewNames: [string, string][] = [['today', 'Today'], ['week', 'Habit week'], ['heatmap', 'Every day'], ['kanban', 'Board'], ['burndown', 'Burndown'], ['calendar', 'Coming up'], ['time', 'Where time went'], ['goals', 'Goals'], ['list', 'Outline']]
function ViewDetail({ o }: { o: Obj }) {
  const s = useS()
  return <>
    <Field label="Shows" row><select value={o.props?.view} onChange={(e) => patch(o, { props: { ...o.props, view: e.target.value } })}>{viewNames.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select></Field>
    <Field label="Of" row><select value={o.target_id ?? ''} onChange={(e) => patch(o, { target_id: e.target.value || null })}><option value="">Everything</option>{containers(index(s.objects)).map(({ o: c, label }) => <option key={c.id} value={c.id}>{label}</option>)}</select></Field>
  </>
}
