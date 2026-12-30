import { Copy, Download, RefreshCw } from 'lucide-react'
import { useEffect, useState } from 'react'
import { clock, containers, index, paint, relDay, SWATCHES, wall } from './lib'
import { act, call, toast, useQuery, useS } from './store'
import type { Settings as Set_ } from './types'
import { Moment } from './when'
import { Button, Edit, Field, Icon, Segments, Toggle } from './ui'

function Secret({ label, value }: { label: string; value: string }) {
  const [show, setShow] = useState(false)
  return <Field label={label} row><span className="inline"><code>{show || !value ? value : '•'.repeat(18)}</code><button type="button" className="link" onClick={() => setShow(!show)}>{show ? 'Hide' : 'Show'}</button><Icon label={`Copy ${label.toLowerCase()}`} onClick={() => navigator.clipboard.writeText(value).then(() => toast('Copied'))}><Copy size={14} /></Icon></span></Field>
}

export function SettingsPage() {
  const s = useS()
  const c = s.settings
  const save = (p: Partial<Set_>) => act('PATCH', '/settings', p)
  const { data: link } = useQuery<Record<string, string>>('/connect')
  const time = (k: 'morning_at' | 'evening_at' | 'quiet_from' | 'quiet_to', label: string) => <Field label={label}><Moment kind="time" label={label} value={c[k]} set={(v) => save({ [k]: v })} /></Field>
  const base = link?.url || location.origin
  return (
    <div className="page settings">
      <header className="pagehead"><h1>Settings</h1></header>
      <section><h2>Messages</h2><p className="dim">Navi writes to you on Telegram. Everything it asks can be answered with one tap, and an unanswered question is settled when the day closes.</p>
        <Toggle label="Morning plan" hint="What today holds, with the first thing to do" on={c.morning_plan} set={(morning_plan) => save({ morning_plan })} />
        <Toggle label="Evening checklist" hint="One message with every open habit as a button" on={c.evening} set={(evening) => save({ evening })} />
        <Toggle label="Weekly review" on={c.weekly_review} set={(weekly_review) => save({ weekly_review })} />
        <Toggle label="Get me back on track" hint="A smaller version after a few misses, and a hello after a few quiet days" on={c.comebacks} set={(comebacks) => save({ comebacks })} />
        <Toggle label="Ask what I am doing" hint="When nothing has been logged for a while" on={c.time_checkins} set={(time_checkins) => save({ time_checkins })} />
        <div className="two">{time('morning_at', 'Morning plan at')}{time('evening_at', 'Evening checklist at')}{time('quiet_from', 'Quiet from')}{time('quiet_to', 'Quiet until')}</div>
        <Field label="Follow-ups a day, at most" hint="Reminders you set yourself do not count." row><Edit type="number" min={0} value={String(c.max_nudges)} save={(v) => save({ max_nudges: +v })} /></Field>
        <Pause /></section>
      <section><h2>Days and units</h2>
        <Field label="A new day starts at" hint="Before this, ticks still count for the day before." row><select value={c.day_start_hour} onChange={(e) => save({ day_start_hour: +e.target.value })}>{[0, 1, 2, 3, 4, 5, 6].map((h) => <option key={h} value={h}>{clock(`0${h}:00`)}</option>)}</select></Field>
        <Field label="Weeks start on" row><select value={c.week_start} onChange={(e) => save({ week_start: +e.target.value })}><option value={1}>Monday</option><option value={0}>Sunday</option></select></Field>
        <Field label="Weights in" row><select value={c.units} onChange={(e) => save({ units: e.target.value as 'kg' })}><option value="kg">Kilograms</option><option value="lb">Pounds</option></select></Field>
        <Field label="Waking hours a day" hint="Used to work out time with no record." row><Edit type="number" min={1} value={String(c.waking_minutes / 60)} save={(v) => save({ waking_minutes: Math.round(+v * 60) })} /></Field>
        <Field label="Time zone" row><select value={c.tz} onChange={(e) => save({ tz: e.target.value })}><option value="">Follow the server ({s.tz})</option>{Intl.supportedValuesOf('timeZone').map((z) => <option key={z}>{z}</option>)}</select></Field></section>
      <Categories />
      <SyncBox feed={link?.calendar_feed} />
      <section id="claude"><h2>Connect Claude</h2><p className="dim">Claude can then read and change your habits, tasks, calendar, time and notes. What it does is marked in each item's history. Changes to the map and to tasks can be undone.</p>
        {link && <><Secret label="Address" value={`${base}/mcp`} /><Secret label="Access key" value={link.key} />
          <h3>claude.ai and the phone app</h3><p>Settings, Connectors, Add custom connector. Paste the address, then the key when a Navi page asks for it.{!link.url && ' This needs PUBLIC_URL set on the server, and an address Claude can reach.'}</p>
          <h3>Claude Code</h3><pre tabIndex={0}>claude mcp add --transport http navi {base}/mcp --header "Authorization: Bearer YOUR_KEY"</pre>
          <Button tip="Claude and anything else connected must sign in again" small onClick={() => act('POST', '/revoke', undefined, { done: 'Every connected app was signed out' })}>Sign out connected apps</Button></>}</section>
      <ImportBox />
      <section><h2>Your data</h2><p className="dim">Everything, as one JSON file.</p><a className="btn plain" href="/api/ws/export" download><Download size={15} />Download a copy</a></section>
    </div>
  )
}

function Pause() {
  const s = useS()
  const on = s.paused_until && Date.parse(s.paused_until) > Date.now()
  const go = (d: number) => act('POST', '/pause', { until: new Date(Date.now() + d * 864e5).toISOString() }, { done: 'Paused. These days will not count against you.' })
  return on ? <p className="note">Everything is paused until {relDay(wall(s.paused_until!, s.tz).slice(0, 10), s.today)}. <button className="link" onClick={() => act('POST', '/pause', {})}>Resume</button></p>
    : <p>Away or ill? Pause everything for <button className="link" onClick={() => go(1)}>a day</button>, <button className="link" onClick={() => go(3)}>three days</button> or <button className="link" onClick={() => go(7)}>a week</button>.</p>
}

function Categories() {
  const s = useS()
  const put = (c: object) => act('PUT', '/categories', c)
  return <section><h2>Time categories</h2>
    {s.categories.map((c) => <div key={c.id} className={'catrow' + (c.archived ? ' off' : '')}>
      <select aria-label={`${c.name} colour`} value={c.color} style={{ background: paint(c.color) }} onChange={(e) => put({ ...c, color: e.target.value })}>{!SWATCHES.some(([, h]) => h === c.color) && <option value={c.color}>Other</option>}{SWATCHES.map(([n, h]) => <option key={h} value={h}>{n}</option>)}</select>
      <Edit aria-label="Name" value={c.name} save={(name) => name.trim() && put({ ...c, name })} />
      <select aria-label={`${c.name} counts as`} value={c.counts_as} onChange={(e) => put({ ...c, counts_as: e.target.value })}><option value="productive">Well spent</option><option value="neutral">Neither</option><option value="wasted">Wasted</option></select>
      <button type="button" className="link" onClick={() => put({ ...c, archived: !c.archived })}>{c.archived ? 'Show' : 'Hide'}</button></div>)}
    <Button tip="Add another kind of time" small onClick={() => put({ id: '', name: 'New category', color: '#8a94a6', counts_as: 'neutral', position: s.categories.length + 1, archived: false })}>Add a category</Button></section>
}

type Sync = { configured: boolean; account?: string; last_sync?: string; error?: string; held?: boolean }
function SyncBox({ feed }: { feed?: string }) {
  const s = useS()
  const [st, setSt] = useState<Sync>()
  const load = () => call<Sync>('GET', '/sync').then(setSt, () => {})
  useEffect(() => { void load(); const t = setInterval(load, 5000); return () => clearInterval(t) }, [])
  return <section id="calendar"><h2>Apple Calendar</h2>
    {!st ? null : st.configured ? <>
      <p>{st.error ? <span className="late">{st.error}</span> : st.last_sync ? `In step with ${st.account}, last checked ${clock(wall(st.last_sync, s.tz))}.` : `Connecting to ${st.account}…`}</p>
      <Button tip="Check Apple Calendar now" small onClick={() => call('POST', '/sync').then(() => toast('Checking now'))}><RefreshCw size={14} />{st.held ? 'Accept and sync' : 'Sync now'}</Button></>
      : <p className="dim">Not connected. On the server, set CALDAV_USERNAME to your Apple ID and CALDAV_PASSWORD to an app-specific password, and make a calendar named Navi in Apple Calendar. Events then travel both ways; your other calendars show up here and are never changed.</p>}
    {feed && <Secret label="Habit feed" value={location.origin + feed} />}</section>
}

type Col = { name: string; kind: string; target: string; matched?: string; done: number; missed: number; blank: number; values: number; added: number }
type Result = { from: string; to: string; rows: number; bad: string[]; columns: Col[]; imported: boolean }
function ImportBox() {
  const s = useS()
  const [csv, setCsv] = useState('')
  const [day, setDay] = useState<'m' | 'd'>('m')
  const [cols, setCols] = useState<Record<string, string>>({})
  const [parent, setParent] = useState('')
  const [res, setRes] = useState<Result>()
  const [err, setErr] = useState('')
  const run = async (commit: boolean) => {
    try {
      const r = await call<Result>('POST', '/import', { csv, day_first: day === 'd', columns: cols, parent_id: parent || null, commit })
      setRes(r); setErr('')
      if (r.imported) toast('Imported')
    } catch (e: any) { setErr(e.message); setRes(undefined) }
  }
  useEffect(() => { if (csv.trim()) void run(false); else setRes(undefined) }, [csv, day, cols, parent])
  return <section id="import"><h2>Import a spreadsheet</h2><p className="dim">One row for each day, one column for each habit or number. Save the sheet as CSV, or copy the cells and paste them here. Nothing is stored until you press import, and doing it twice changes nothing.</p>
    <input type="file" accept=".csv,.tsv,.txt,text/csv" aria-label="CSV file" onChange={async (e) => { const f = e.target.files?.[0]; if (f) setCsv(await f.text()) }} />
    <textarea rows={4} aria-label="Or paste cells" placeholder={'Date, Morning stretch, Night stretch, Weight\n2026-01-01, x, , 71.2'} value={csv} onChange={(e) => setCsv(e.target.value)} />
    <Segments label="Dates like 03/04" value={day} set={setDay} options={[['m', '03/04 is 4 March'], ['d', '03/04 is 3 April']]} />
    {err && <p className="late" role="alert">{err}</p>}
    {res && !res.imported && <>
      <p>{res.rows} days, {res.from} to {res.to}.{res.bad.length > 0 && ` ${res.bad.length} rows had no readable date and are left out: ${res.bad.slice(0, 3).join(', ')}.`}</p>
      <div className="scroll"><table className="plain"><thead><tr><th>Column</th><th>Becomes</th><th>Found</th></tr></thead><tbody>{res.columns.map((c) => <tr key={c.name}><td>{c.name}</td><td><select aria-label={`${c.name} becomes`} value={cols[c.name] ?? c.target} onChange={(e) => setCols({ ...cols, [c.name]: e.target.value })}>
        <option value="new">{c.kind === 'tracker' ? 'A new number to track' : 'A new habit'}</option><option value="skip">Leave out</option>{(c.kind === 'tracker' ? s.trackers : s.habits).map((h) => <option key={h.id} value={h.id}>{h.title}</option>)}</select></td>
        <td>{c.kind === 'tracker' ? `${c.values} values` : `${c.done} done, ${c.missed} missed, ${c.blank} blank`}</td></tr>)}</tbody></table></div>
      <Field label="Put new ones in" row><select value={parent} onChange={(e) => setParent(e.target.value)}><option value="">Top of the map</option>{containers(index(s.objects)).map(({ o, label }) => <option key={o.id} value={o.id}>{label}</option>)}</select></Field>
      <Button tip="Add these days to your history" kind="main" onClick={() => run(true)}>Import {res.rows} days</Button></>}
    {res?.imported && <p className="note" role="status">Imported {res.columns.reduce((n, c) => n + c.added, 0)} entries. See them under Habits.</p>}</section>
}
