import { ArrowRight, Check, Pause, Play, SkipBack, SkipForward, Volume2, VolumeX, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { holdOf, lasts, mmss, phases, twoSided, type Phase } from './phases'
import { colorOf, dur, index } from './lib'
import { stepDone } from './parts'
import { go } from './router'
import { act, setDay, useS } from './store'
import type { Habit, HabitDay, StepLog, TimeEntry } from './types'
import { Button, Icon, useNow } from './ui'

// Eyes are on the mat, not the screen: tones mark the changes and a voice names them.
let audio: AudioContext | null = null
function tone(hz: number, ms: number, on: boolean) {
  if (!on || !audio) return
  const o = audio.createOscillator(), g = audio.createGain(), t = audio.currentTime
  o.frequency.value = hz
  g.gain.setValueAtTime(0.0001, t); g.gain.exponentialRampToValueAtTime(0.2, t + 0.02); g.gain.exponentialRampToValueAtTime(0.0001, t + ms / 1000)
  o.connect(g).connect(audio.destination); o.start(t); o.stop(t + ms / 1000 + 0.05)
}
function say(text: string, on: boolean) {
  if (!('speechSynthesis' in window)) return
  speechSynthesis.cancel()
  if (on) speechSynthesis.speak(new SpeechSynthesisUtterance(text))
}

type Log = { step_id: string; set_no: number; seconds: number | null }
type Run = { list: Phase[]; at: number; end: number | null; left: number; began: number } // end is null while paused or untimed

export function Guide({ h, date, rows, logs, close }: { h: Habit; date: string; rows: HabitDay[]; logs: StepLog[]; close: () => void }) {
  const s = useS()
  const box = useRef<HTMLDialogElement>(null)
  const [run, setRun] = useState<Run | null>(null)
  const [paused, setPaused] = useState(false)
  const [lost, setLost] = useState<Log[]>([])
  const [ended, setEnded] = useState(0)
  const [logged, setLogged] = useState<'' | 'yes' | 'no'>('')
  const [sound, setSound] = useState(() => localStorage.getItem('navi.sound') !== '0')
  const now = useNow(100)
  const undone = phases(h.steps, logs), again = undone.length === 0
  const todo = again ? phases(h.steps) : undone

  useEffect(() => { const d = box.current!; if (!d.open) d.showModal(); return () => { d.close(); say('', false) } }, [])
  // Keep the screen on for as long as it leads.
  const going = !!run && !ended
  useEffect(() => {
    if (!going) return
    let lock: any, off = false
    const ask = () => { if (document.visibilityState === 'visible') (navigator as any).wakeLock?.request('screen').then((l: any) => { if (off) void l.release(); else lock = l }).catch(() => {}) }
    ask()
    document.addEventListener('visibilitychange', ask)
    return () => { off = true; document.removeEventListener('visibilitychange', ask); void lock?.release?.() }
  }, [going])

  const save = async (l: Log) => {
    const ok = await act('POST', `/habits/${h.id}/step`, { date, ...l, reps: null, weight_kg: null, done: true })
    if (!ok) setLost((x) => [...x.filter((y) => y.step_id !== l.step_id || y.set_no !== l.set_no), l])
  }
  const enter = (r: Run, at: number) => {
    const p = r.list[at]
    setPaused(false)
    if (!p) { setRun({ ...r, at, end: null, left: 0 }); setEnded(Date.now()); tone(880, 500, sound); say('All done', sound); navigator.vibrate?.([120, 80, 120]); return }
    setRun({ ...r, at, end: p.secs === null ? null : Date.now() + p.secs * 1000, left: p.secs ?? 0 })
    if (p.kind === 'work') tone(880, 350, sound)
    else say(p.kind === 'switch' ? 'Switch sides' : p.set > 1 && r.list[at - 1]?.step.id === p.step.id ? 'Again' : `${at ? 'Next' : 'First'}, ${p.step.title}`, sound)
    navigator.vibrate?.(150)
  }
  const start = () => {
    try { audio ??= new AudioContext(); void audio.resume() } catch { /* no sound here */ }
    setEnded(0); setLost([]); setLogged('')
    box.current?.focus()
    enter({ list: todo, at: 0, end: null, left: 0, began: run?.began ?? Date.now() }, 0)
  }
  const p = run?.list[run.at]
  const forward = () => {
    if (!run || !p) return
    if (p.ends) void save({ step_id: p.step.id, set_no: p.set, seconds: holdOf(p.step) })
    enter(run, run.at + 1)
  }
  // Skipping leaves the step unticked; going back starts it, or the one before, over.
  const skip = () => { if (!run || !p) return; let i = run.at; while (run.list[i]?.step.id === p.step.id) i++; enter(run, i) }
  const back = () => {
    if (!run || !p) return
    const first = (i: number) => { while (i > 0 && run.list[i - 1].step.id === run.list[i].step.id) i--; return i }
    const here = first(run.at)
    enter(run, run.at - here < 2 && here > 0 ? first(here - 1) : here)
  }
  const hold = () => {
    if (!run || !p || p.secs === null) return
    if (paused) { setRun({ ...run, end: Date.now() + run.left * 1000 }); setPaused(false) }
    else { setRun({ ...run, end: null, left: Math.max(0, (run.end! - Date.now()) / 1000) }); setPaused(true); say('', false) }
  }
  const left = !run || !p ? 0 : run.end === null ? run.left : Math.max(0, (run.end - now) / 1000)
  const shown = Math.ceil(left)
  const beat = useRef(0)
  useEffect(() => {
    if (!run || run.end === null) return
    // A phone that slept through several does one at a time, from when it woke.
    if (left <= 0) forward()
    else if (shown !== beat.current && shown <= 3) tone(520, 90, sound)
    beat.current = shown
  }, [left, shown])

  const mute = () => { localStorage.setItem('navi.sound', sound ? '0' : '1'); setSound(!sound); if (sound) say('', false) }
  const steps = useMemo(() => [...new Map((run?.list ?? todo).map((x) => [x.step.id, x.step])).values()], [run?.list, todo.length])
  /** How much of a step is behind us, 0 to 1, for its part of the bar. */
  const filled = (id: string) => {
    if (!run) return 0
    let all = 0, past = 0
    run.list.forEach((x, i) => { if (x.step.id !== id || x.kind !== 'work') return; const n = x.secs ?? 1; all += n; if (i < run.at) past += n; else if (i === run.at && x.secs) past += n - left })
    return all ? past / all : 0
  }
  const part = p?.secs ? 1 - left / p.secs : 0
  const next = run && p ? run.list.slice(run.at).find((x) => x.step.id !== p.step.id)?.step : undefined
  const rest = run ? left + lasts(run.list.slice(run.at + 1)) : lasts(todo)
  const missing = h.steps.filter((x) => !stepDone(x, rows, logs) && !lost.some((l) => l.step_id === x.id))
  const minutes = run && ended ? Math.max(1, Math.round((ended - run.began) / 6e4)) : 0
  const logTime = async () => {
    const e = await act<TimeEntry>('POST', '/time', { object_id: h.id, started_at: new Date(Math.min(run!.began, ended - 6e4)).toISOString(), ended_at: new Date(ended).toISOString() })
    setLogged(e ? 'yes' : 'no')
  }
  const retry = async () => { const l = lost; setLost([]); for (const x of l) await save(x) }

  const count = `${steps.findIndex((x) => x.id === p?.step.id) + 1} of ${steps.length}`
  const what = !p ? '' : paused ? 'Paused' : p.kind === 'ready' ? 'Get ready' : p.kind === 'switch' ? 'Switch sides' : p.side ? `Side ${p.side} of 2` : p.secs === null ? 'Take your time' : 'Hold'
  const sets = p && p.step.kind !== 'check' && p.step.sets > 1 ? `Set ${p.set} of ${p.step.sets}` : ''
  return (
    <dialog ref={box} className="guide" tabIndex={-1} aria-label={`Guide: ${h.title}`} style={{ '--tint': colorOf(index(s.objects), h.id) } as any} onCancel={(e) => { e.preventDefault(); close() }}
      onKeyDown={(e) => { if (e.key === ' ' && !(e.target as Element).closest('button')) { e.preventDefault(); hold() } }}>
      <header><b>{h.title}</b><Icon label={sound ? 'Turn the voice and tones off' : 'Turn the voice and tones on'} aria-pressed={sound} onClick={mute}>{sound ? <Volume2 size={19} /> : <VolumeX size={19} />}</Icon><Icon label="Close the guide" onClick={close}><X size={20} /></Icon></header>
      {!run ? <div className="gmid intro">
        <h2>{again ? 'Go through it again?' : `About ${dur(Math.max(1, Math.round(rest / 60)))}`}</h2>
        <p className="dim">It names each step, times it and moves on by itself. Pause or skip whenever you like.</p>
        <ol>{steps.map((x) => <li key={x.id}><span>{x.title}</span><small>{[x.kind === 'timed' && x.sets > 1 && `${x.sets} ×`, holdOf(x) ? `${holdOf(x)}s` : 'Your pace', twoSided(x) && 'both sides'].filter(Boolean).join(' ')}</small></li>)}</ol>
        <Button tip="Start with the first step" kind="main" autoFocus onClick={start}><Play size={17} />Begin</Button>
      </div> : p ? <>
        <div className="gbar" role="progressbar" aria-label="Whole routine" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round((steps.reduce((n, x) => n + filled(x.id), 0) / steps.length) * 100)}>{steps.map((x) => <i key={x.id}><u style={{ width: filled(x.id) * 100 + '%' }} /></i>)}</div>
        <p className="gmeta"><span>{count}</span><span>{rest >= 60 ? `About ${dur(Math.round(rest / 60))} left` : 'Nearly there'}</span></p>
        <div className={'gmid ' + p.kind}>
          <h2>{p.step.title}</h2>
          {p.step.note && <p>{p.step.note}</p>}
          <div className="gtime"><span role="status">{what}</span>{p.secs !== null && <strong role="timer" aria-label={`${shown} seconds left`}>{shown >= 60 ? mmss(shown) : shown}</strong>}{sets && <span>{sets}</span>}</div>
          {p.secs !== null && <div className="gstep" role="progressbar" aria-label={p.step.title} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(part * 100)}><u style={{ width: part * 100 + '%' }} /></div>}
          <p className="dim gnext">{next ? <>Next: {next.title}</> : 'Last one'}</p>
        </div>
        <div className="gacts">
          <Icon label="Start this step over, or go back one" onClick={back}><SkipBack size={22} /></Icon>
          {p.secs !== null && <Button tip={paused ? 'Carry on' : 'Hold the clock'} kind="main" onClick={hold}>{paused ? <><Play size={18} />Resume</> : <><Pause size={18} />Pause</>}</Button>}
          <Button tip={p.kind === 'work' ? 'Count it as done and move on' : 'Start it now'} kind={p.secs === null ? 'main' : 'plain'} onClick={forward}>{p.kind !== 'work' ? <><ArrowRight size={18} />Go</> : p.side === 1 ? 'Other side' : <><Check size={18} />Done</>}</Button>
          <Icon label="Skip this step and leave it unticked" onClick={skip}><SkipForward size={22} /></Icon>
        </div>
      </> : <div className="gmid fin">
        <span className="gdone"><Check size={40} strokeWidth={3} /></span>
        <h2>{missing.length || lost.length ? 'That is the end' : 'All done'}</h2>
        <p>{lost.length ? 'Some of it could not be saved. Check the connection and try again.' : missing.length ? `Left out: ${missing.map((x) => x.title).join(', ')}.` : `${h.title} is ticked off.${h.stats.streak > 1 ? ` ${h.stats.streak} ${h.stats.streak_unit || 'day'}s in a row.` : ''}`}</p>
        <div className="acts">
          {lost.length > 0 && <Button tip="Send what was not saved" kind="main" onClick={retry}>Try again</Button>}
          {!lost.length && missing.length > 0 && <><Button tip="Go through the steps you skipped" onClick={start}>Do {missing.length > 1 ? 'those' : 'it'} now</Button><Button tip="Mark the day done anyway" onClick={() => setDay(h.id, date, 'completed')}>Count it as done</Button></>}
          {date === s.today && s.settings.offer_time && !s.timer && !logged && <Button tip="Write down the time this took" onClick={logTime}>Log {dur(minutes)}</Button>}
          {logged && <span className={'state' + (logged === 'yes' ? ' completed' : '')}>{logged === 'yes' ? <><Check size={16} />{dur(minutes)} logged</> : 'Other time is already logged then'}</span>}
          {!lost.length && <Button tip="Leave this and go to Today" kind={missing.length ? 'quiet' : 'main'} onClick={() => go('/today')}>Back to today</Button>}
        </div>
      </div>}
    </dialog>
  )
}
