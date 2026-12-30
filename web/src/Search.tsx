import { useEffect, useRef, useState } from 'react'
import { capture } from './capture'
import { index, nowIn } from './lib'
import { openObject, startTimer, TypeIcon, typeName } from './parts'
import { go, setQ, useLoc } from './router'
import { act, call, undo, useS } from './store'
import type { Hit } from './types'
import { Dialog } from './ui'

type Row = { key: string; icon?: React.ReactNode; text: string; sub?: string; run: () => unknown }

/** Find anything, do the common things, or add what you typed as a task. */
export function Search() {
  const s = useS()
  const { q: loc, path } = useLoc()
  const pick = loc.get('find') === 'shortcut'
  const [v, setV] = useState('')
  const [hits, setHits] = useState<Hit[]>([])
  const [at, setAt] = useState(0)
  const list = useRef<HTMLUListElement>(null)
  const close = () => setQ({ find: null })
  useEffect(() => {
    if (!v.trim()) { setHits([]); return }
    let on = true
    const t = setTimeout(() => call<Hit[]>('GET', '/search?q=' + encodeURIComponent(v)).then((h) => { if (on) { setHits(h ?? []); setAt(0) } }, () => {
      const w = v.toLowerCase()
      if (on) setHits(s.objects.filter((o) => o.title.toLowerCase().includes(w)).slice(0, 20).map((o) => ({ id: o.id, type: o.type, title: o.title, path: '' })))
    }), 90)
    return () => { on = false; clearTimeout(t) }
  }, [v])
  const pages: [string, string][] = [['Today', '/today'], ['Map', '/map'], ['Habits', '/habits'], ['Tasks', '/board'], ['Calendar', '/calendar'], ['Time', '/time'], ['Goals', '/goals'], ['Review', '/review'], ['Settings', '/settings'], ['Import a spreadsheet', '/settings#import']]
  const w = v.trim().toLowerCase()
  const ix = index(s.objects)
  const rows: Row[] = pick
    ? hits.filter((h) => h.type !== 'view' && h.type !== 'text' && h.type !== 'shape').map((h) => ({ key: h.id, icon: <TypeIcon type={h.type} />, text: h.title, sub: h.path, run: () => act('POST', '/objects', { type: 'shortcut', title: h.title, target_id: h.id, place: { parent_id: path.startsWith('/map/') ? path.slice(5) : null } }) }))
    : [
      ...hits.map((h) => ({ key: h.id, icon: <TypeIcon type={h.type} />, text: h.title, sub: [typeName[h.type], h.path, h.text].filter(Boolean).join(' · '), run: () => { const o = ix.by.get(h.id); if (o) openObject(o) } })),
      ...(w ? [{ key: 'add', text: `Add task: ${capture(v, ...nowIn(s.tz)).title || v}`, run: () => { const { title, within: _w, ...task } = capture(v, ...nowIn(s.tz)); return act('POST', '/objects', { type: 'task', title: title || v, task, place: {} }, { done: 'Added to the Inbox' }) } }, { key: 'timer', text: `Start a timer: ${v}`, run: () => startTimer({ note: v }) }] : []),
      ...pages.filter(([n]) => !w || n.toLowerCase().includes(w)).map(([n, to]) => ({ key: to, text: n, sub: 'Go to', run: () => { const [p, h] = to.split('#'); go(p); if (h) setTimeout(() => document.getElementById(h)?.scrollIntoView(), 60) } })),
      ...(!w || 'undo'.includes(w) ? [{ key: 'undo', text: 'Undo the last change', run: () => undo() }] : []),
    ]
  const run = async (r?: Row) => { if (!r) return; close(); await r.run() }
  useEffect(() => { list.current?.children[at]?.scrollIntoView({ block: 'nearest' }) }, [at])
  return (
    <Dialog typing title={pick ? 'Shortcut to' : 'Find or add'} close={close}>
      <input className="find" autoFocus role="combobox" aria-expanded aria-controls="hits" aria-activedescendant={rows[at] && 'hit-' + at} aria-label="Find or add" placeholder={pick ? 'Find what it should point at' : 'Find something, or type a new task'} value={v} onChange={(e) => { setV(e.target.value); setAt(0) }}
        onKeyDown={(e) => { if (e.key === 'ArrowDown') { e.preventDefault(); setAt(Math.min(rows.length - 1, at + 1)) } if (e.key === 'ArrowUp') { e.preventDefault(); setAt(Math.max(0, at - 1)) } if (e.key === 'Enter') { e.preventDefault(); void run(rows[at]) } }} />
      <ul id="hits" role="listbox" ref={list} className="results">{rows.map((r, i) => <li key={r.key} id={'hit-' + i} role="option" aria-selected={i === at} onPointerMove={() => setAt(i)} onClick={() => run(r)}>{r.icon}<span>{r.text}</span><small>{r.sub}</small></li>)}</ul>
    </Dialog>
  )
}
