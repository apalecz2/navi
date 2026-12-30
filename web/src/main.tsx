import '@fontsource-variable/instrument-sans/index.css'
import '@xyflow/react/dist/style.css'
import './style.css'
import { CalendarDays, Clock, Map as MapIcon, MoreHorizontal, Plus, Redo2, RefreshCw, Repeat, Search as SearchIcon, Settings2, SquareKanban, Sun, Target, TrendingUp, Undo2, X } from 'lucide-react'
import { Component, StrictMode, Suspense, useEffect, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { AddDialog } from './forms'
import { explain, part } from './load'
import { Panel } from './Panel'
import { TimerPill } from './parts'
import { go, setQ, useLoc } from './router'
import { Search } from './Search'
import { act, dismiss, start, undo, useStore } from './store'
import { Button, Icon, Menu, Tips, usePhone } from './ui'
import { EventPanel } from './EventPanel'
import { Offer } from './Spent'
import { CalendarPage, EventDialog } from './views/Calendar'
import { HabitsPage } from './views/Habits'
import { TimeDialog, TimePage, TimerDialog } from './views/Time'
import { Today } from './views/Today'
import { BoardPage, GoalsPage, ReviewPage } from './views/Work'
import { WorkoutPage } from './views/Workout'

const MapPage = part(() => import('./Map').then((m) => ({ default: m.MapPage })))
const SettingsPage = part(() => import('./Settings').then((m) => ({ default: m.SettingsPage })))

const pages: [string, string, any][] = [['/map', 'Map', MapIcon], ['/today', 'Today', Sun], ['/habits', 'Habits', Repeat], ['/board', 'Tasks', SquareKanban], ['/calendar', 'Calendar', CalendarDays], ['/time', 'Time', Clock], ['/goals', 'Goals', Target], ['/review', 'Review', TrendingUp]]
const about: Record<string, string> = { '/map': 'Everything you have, laid out (1)', '/today': 'What to do today (2)', '/habits': 'Habits by week, and how they are going (3)', '/board': 'Tasks by stage (4)', '/calendar': 'Events and time set aside (5)', '/time': 'Where your time went (6)', '/goals': 'Targets and how close you are (7)', '/review': 'Look back over a week or month (8)' }
const phonePages = ['/today', '/map', '/calendar', '/habits']

function Welcome() {
  return (
    <div className="welcome"><div>
      <h1>One map for everything you do</h1>
      <p>Areas hold projects, habits, goals, tasks and notes. Put them where you like, go inside any of them, and tick things off right where they are.</p>
      <div className="acts"><Button tip="Fill the map with an example to change" kind="main" onClick={async () => { await act('POST', '/starter'); go('/map') }}>Start with an example map</Button>
        <Button tip="Begin with only an Inbox and a Journal" onClick={async () => { await act('PATCH', '/settings', { onboarded: true }); go('/map') }}>Start empty</Button>
        <Button tip="Bring in habits you tracked elsewhere" onClick={async () => { await act('PATCH', '/settings', { onboarded: true }); go('/settings'); setTimeout(() => document.getElementById('import')?.scrollIntoView(), 200) }}>Import my spreadsheet</Button></div>
      <p className="dim">The example has stretches, a workout and a goal to count them. Change or archive any of it.</p></div></div>
  )
}

function App() {
  const { state, error, offline, queue, toasts, stale } = useStore()
  const { path, q } = useLoc()
  const phone = usePhone()
  useEffect(() => { if (path === '/') go(phone ? '/today' : '/map', true) }, [path])
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const typing = (e.target as Element).closest?.('input,textarea,select,[contenteditable]')
      const cmd = e.metaKey || e.ctrlKey
      if (cmd && e.key.toLowerCase() === 'k') { e.preventDefault(); setQ({ find: '1' }) }
      if (typing || document.querySelector('dialog[open]')) return
      if (cmd && e.key.toLowerCase() === 'z') { e.preventDefault(); void undo(e.shiftKey) }
      if (cmd || e.altKey) return
      if (e.key === '/') { e.preventDefault(); setQ({ find: '1' }) }
      if (e.key === 'n') { e.preventDefault(); setQ({ add: 'task' }) }
      if (e.key === 't') { e.preventDefault(); setQ({ timer: '1' }) }
      const n = +e.key
      if (n >= 1 && n <= pages.length) go(pages[n - 1][0])
    }
    addEventListener('keydown', key)
    return () => removeEventListener('keydown', key)
  }, [])
  const page = pages.find(([p]) => path.startsWith(p))
  useEffect(() => { document.title = page ? `${page[1]} · Navi` : 'Navi' }, [page?.[1]])
  if (!state) return <div className="boot">{error ? <><p>{error}</p><Button tip="Load the page again" onClick={() => location.reload()}>Try again</Button></> : <span className="spinner" aria-label="Loading" />}</div>
  if (!state.settings.onboarded && path !== '/settings') return <><Welcome /><Toasts toasts={toasts} /></>
  const main = path.startsWith('/map') ? <MapPage id={path.slice(5) || null} /> : path === '/today' ? <Today /> : path === '/habits' ? <HabitsPage /> : path === '/board' ? <BoardPage /> : path === '/calendar' ? <CalendarPage />
    : path === '/time' ? <TimePage /> : path === '/goals' ? <GoalsPage /> : path === '/review' ? <ReviewPage /> : path === '/settings' ? <SettingsPage /> : path.startsWith('/workout/') ? <WorkoutPage id={path.slice(9)} /> : path === '/' ? null : <div className="page"><h1>Nothing at this address</h1><p><Button tip="Open the top of the map" onClick={() => go('/map')}>Go to the map</Button></p></div>
  const nav = phone ? pages.filter(([p]) => phonePages.includes(p)).sort((a, b) => phonePages.indexOf(a[0]) - phonePages.indexOf(b[0])) : pages
  const onEvent = !!q.get('ev') && q.get('ev') !== 'new'
  return (
    <div className={'app' + (q.get('o') || onEvent ? ' withpanel' : '')}>
      <nav className="rail" aria-label="Main">
        {nav.map(([to, name, I]) => <a key={to} href={to} data-tip={about[to]} aria-current={page?.[0] === to ? 'page' : undefined} onClick={(e) => { if (e.metaKey || e.ctrlKey) return; e.preventDefault(); go(to) }}><I size={19} aria-hidden /><span>{name}</span></a>)}
        <span className="grow" />
        {phone ? <Menu label="More" className="more" items={[...pages.filter(([p]) => !phonePages.includes(p)).map(([to, text, I]) => ({ text, icon: <I size={16} />, run: () => go(to) })), { text: 'Settings', icon: <Settings2 size={16} />, run: () => go('/settings') }, { text: 'Undo', icon: <Undo2 size={16} />, run: () => undo() }]}><MoreHorizontal size={19} /><span>More</span></Menu>
          : <a href="/settings" data-tip="Reminders, calendar, categories and import" aria-current={path === '/settings' ? 'page' : undefined} onClick={(e) => { e.preventDefault(); go('/settings') }}><Settings2 size={19} aria-hidden /><span>Settings</span></a>}
      </nav>
      <div className="top">
        <button type="button" className="searchbox" data-tip="Find anything, or type a new task (/)" onClick={() => setQ({ find: '1' })}><SearchIcon size={16} /><span>Find or add</span>{!phone && <kbd>/</kbd>}</button>
        <span className="grow" />
        {(offline || queue.length > 0) && <span className="offline" role="status">{offline ? 'Offline' : 'Saving'}{queue.length > 0 && offline ? `, ${queue.length} to send` : ''}</span>}
        {!phone && <><Icon label="Undo" tip="Undo the last change (Ctrl or ⌘ Z)" onClick={() => undo()}><Undo2 size={17} /></Icon><Icon label="Redo" tip="Do it again (Ctrl or ⌘ Shift Z)" onClick={() => undo(true)}><Redo2 size={17} /></Icon></>}
        {stale && <button type="button" className="chip update" data-tip="A newer version is ready. This loads it." onClick={() => location.reload()}><RefreshCw size={13} />Update</button>}
        <TimerPill />
        <Icon label="Add" tip="Add a task, habit, note and more (N)" className="plus" onClick={() => setQ({ add: 'task' })}><Plus size={19} /></Icon>
      </div>
      <main><Catch key={path} close={path === '/today' ? undefined : () => go('/today')}><Suspense fallback={<div className="boot"><span className="spinner" /></div>}>{main}</Suspense></Catch></main>
      {onEvent ? <Catch key={'e' + q.get('ev')} panel close={() => setQ({ ev: null, orig: null })}><EventPanel key={q.get('ev')! + q.get('orig')} /></Catch> : q.get('o') && <Catch key={q.get('o')} panel close={() => setQ({ o: null })}><Panel key={q.get('o')} /></Catch>}
      {q.get('add') && q.get('add') !== '1' && <AddDialog />}
      {q.get('ev') && (!onEvent || q.get('edit')) && <EventDialog />}
      {q.get('time') && <TimeDialog />}
      {q.get('timer') && <TimerDialog />}
      {q.get('find') && <Search />}
      <Toasts toasts={toasts} />
      <Tips />
    </div>
  )
}

const Toasts = ({ toasts }: { toasts: { id: number; text: string; undo?: boolean | (() => unknown); bad?: boolean }[] }) => (
  <div className="toasts" role="status" aria-live="polite"><Offer />{toasts.map((t) => <div key={t.id} className={t.bad ? 'bad' : ''}><span>{t.text}</span>{t.undo && <button type="button" className="link" onClick={() => { dismiss(t.id); void (typeof t.undo === 'function' ? t.undo() : undo()) }}>Undo</button>}<Icon label="Dismiss" onClick={() => dismiss(t.id)}><X size={14} /></Icon></div>)}</div>
)

class Catch extends Component<{ children: ReactNode; close?: () => void; panel?: boolean }, { err?: Error }> {
  state: { err?: Error } = {}
  static getDerivedStateFromError(err: Error) { return { err } }
  render() {
    const { children, close, panel } = this.props
    if (!this.state.err) return children
    const body = <div className="broke" role="alert"><h2>This part did not open</h2><p>{explain(this.state.err)}</p><div className="acts"><Button tip="Load the page again" kind="main" onClick={() => location.reload()}>Reload</Button>{close && <Button tip={panel ? 'Close this and carry on' : 'Go to Today'} onClick={close}>{panel ? 'Close' : 'Go to Today'}</Button>}</div></div>
    return panel ? <aside className="panel"><header><span className="grow" /><Icon label="Close" onClick={close}><X size={18} /></Icon></header>{body}</aside> : <div className="page">{body}</div>
  }
}

createRoot(document.getElementById('root')!).render(<StrictMode><App /></StrictMode>)
start()
if ('serviceWorker' in navigator && import.meta.env.PROD) void navigator.serviceWorker.register('/sw.js')
