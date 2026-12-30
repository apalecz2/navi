import { Background, BackgroundVariant, BaseEdge, ConnectionMode, Controls, EdgeLabelRenderer, getBezierPath, Handle, MiniMap, NodeResizer, NodeToolbar, Position, ReactFlow, ReactFlowProvider, useInternalNode, useReactFlow, useNodesInitialized, type Connection, type Edge, type EdgeProps, type Node, type NodeChangeset, type NodeProps } from '@xyflow/react'
import { Archive, ArrowDownRight, CornerDownRight, LayoutGrid, Maximize2, Minimize2, MoveVertical, PanelRight, Plus, Shapes, Type } from 'lucide-react'
import { createContext, memo, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { spot } from './forms'
import { addDays, colorOf, index, isContainer, paint, range as days, relDay, within } from './lib'
import { archive, viewNames } from './Panel'
import { Crumbs, dayOf, habitNote, HabitRow, isFlexible, isOpen, TaskRow, TypeIcon, typeName } from './parts'
import { go, open, setQ, useLoc } from './router'
import { act, toast, useRange, useS } from './store'
import type { Obj, ObjType, State } from './types'
import { Button, Edit, Icon, Menu, statusWord, usePhone } from './ui'
import { CalendarCard } from './views/Calendar'
import { Heatmap, WeekCard } from './views/Habits'
import { TimeCard } from './views/Time'
import { TodayCard, TrackerInput } from './views/Today'
import { Line } from './views/Workout'
import { Board, Burndown, GoalBar, GoalList, ListView } from './views/Work'

type Data = { o: Obj; drop?: boolean }
type N = Node<Data>
const width: Partial<Record<ObjType, number>> = { area: 250, project: 250, habit: 270, task: 250, goal: 260, note: 240, tracker: 260, text: 220, shape: 200, view: 480, shortcut: 220 }
const height: Partial<Record<ObjType, number>> = { shape: 120, view: 300 }
export const sizeOf = (o: Obj) => ({ w: o.w || width[o.type] || 240, h: o.h || height[o.type] || 0 })

const Enter = createContext<(id: string) => void>(() => {})

// --- cards -------------------------------------------------------------------

const Dots = () => <>{[Position.Left, Position.Right, Position.Top, Position.Bottom].map((p) => <Handle key={p} id={p} type="source" position={p} />)}</>

const Card = memo(function Card({ data, selected, id }: NodeProps<N>) {
  const s = useS()
  const enter = useContext(Enter)
  const ix = index(s.objects)
  const o = data.o
  const real = o.type === 'shortcut' && o.target_id ? ix.by.get(o.target_id) : o
  const box = !!real && isContainer(real.type)
  const sized = box || o.type === 'view' || o.type === 'shape' || o.type === 'text' || o.type === 'note'
  const resize = (_: unknown, p: { x: number; y: number; width: number; height: number }) => act('PATCH', '/objects', { [id]: { x: Math.round(p.x), y: Math.round(p.y), w: Math.round(p.width), h: Math.round(p.height) } })
  const patch = (f: object) => act('PATCH', '/objects', { [id]: f })
  const card = useRef<HTMLDivElement>(null)
  const fit = () => {
    const el = card.current, list = el?.querySelector<HTMLElement>('.kids'), row = list?.firstElementChild as HTMLElement | null
    if (el && list && row) void patch({ w: Math.round(el.offsetWidth), h: Math.min(1600, list.offsetTop + +list.dataset.n! * (row.offsetHeight + 4) + 16) })
  }
  return (
    <>
      <NodeToolbar className="nodetools">
        {real && isContainer(real.type) && <Icon label="Go inside" onClick={() => enter(real.id)}><Maximize2 size={15} /></Icon>}
        {box && <Icon label="Fit to contents" tip="Make it tall enough to show everything in it" onClick={fit}><MoveVertical size={15} /></Icon>}
        {box && o.h > 0 && <Icon label="Back to small" tip="Go back to the short version" onClick={() => patch({ w: 0, h: 0 })}><Minimize2 size={15} /></Icon>}
        <Icon label="Details" onClick={() => open(id)}><PanelRight size={15} /></Icon>
        <Icon label="Archive" tip="Put it away. You can undo this. (Delete)" onClick={() => archive(o)}><Archive size={15} /></Icon>
      </NodeToolbar>
      {sized && <NodeResizer isVisible={!!selected} minWidth={120} minHeight={o.type === 'text' ? 36 : box ? 60 : 80} onResizeEnd={resize} />}
      <Dots />
      <div ref={card} className={`card t-${o.type}` + (data.drop ? ' drop' : '')} data-title={real?.title} style={{ '--tint': colorOf(ix, real?.id ?? o.id) } as any}>
        {o.type === 'shortcut' && <span className="badge" data-tip="A shortcut to something kept elsewhere"><ArrowDownRight size={12} /></span>}
        {real ? <Body o={real} s={s} selected={!!selected} /> : <p className="dim">What this pointed at was archived.</p>}
      </div>
    </>
  )
})

function Body({ o, s, selected }: { o: Obj; s: State; selected: boolean }) {
  const enter = useContext(Enter)
  switch (o.type) {
    case 'area': case 'project': return <Container o={o} s={s} enter={enter} />
    case 'habit': { const h = s.habits.find((x) => x.id === o.id); return h ? <HabitCard id={h.id} /> : null }
    case 'task': { const t = s.tasks.find((x) => x.id === o.id); return t ? <TaskRow t={t} /> : null }
    case 'goal': { const g = s.goals.find((x) => x.id === o.id); return g ? <><b className="ct">{g.title}</b><GoalBar g={g} s={s} /></> : null }
    case 'tracker': { const t = s.trackers.find((x) => x.id === o.id); const pts = (t?.logs ?? []).map((l) => ({ d: l.on_date, v: l.value })); return t ? <><TrackerInput t={t} date={s.today} />{pts.length > 1 && <Line label="Last 60 days" unit={t.unit} pts={pts} target={t.target} />}</> : null }
    case 'note': { const n = s.notes.find((x) => x.id === o.id); return <><b className="ct">{o.title}</b><p className="excerpt">{plainText(n?.excerpt ?? '') || <span className="dim">Empty</span>}</p></> }
    case 'text': return <Label o={o} selected={selected} className={'label ' + (o.props?.size ?? 'm')} />
    case 'shape': return <div className={'shape ' + (o.props?.shape ?? 'rect')}><Label o={o} selected={selected} className="label s" /></div>
    case 'view': return <View o={o} s={s} />
  }
  return null
}
const plainText = (md: string) => md.replace(/^#+ |\*\*|__|`|^> /gm, '').replace(/- \[( |x)\] /g, '• ').replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')

function Label({ o, selected, className }: { o: Obj; selected: boolean; className: string }) {
  const save = (title: string) => act('PATCH', '/objects', { [o.id]: { title } })
  if (!selected) return <div className={className}>{o.title || <span className="dim">Text</span>}</div>
  return <Edit area className={className + ' nodrag'} aria-label="Text" value={o.title} save={save} placeholder="Text" />
}

/** What is inside, and how it stands, before you go in. */
function Container({ o, s, enter }: { o: Obj; s: State; enter: (id: string) => void }) {
  const ix = index(s.objects)
  const ids = within(ix, o.id)!
  const r = useRange(s.today, s.today)
  const habits = s.habits.filter((h) => ids.has(h.id) && (r?.habit_days.some((d) => d.item_id === h.id) ?? false))
  const done = habits.filter((h) => dayOf(r?.habit_days ?? [], h.id, s.today).status === 'completed').length
  const tasks = s.tasks.filter((t) => ids.has(t.id))
  const left = tasks.filter(isOpen).length
  const kids = (ix.kids.get(o.id) ?? []).filter((k) => k.title && !['view', 'text', 'shape', 'shortcut'].includes(k.type) && (k.type !== 'task' || isOpen(tasks.find((t) => t.id === k.id)!)))
  return (
    <button type="button" className={'plain container' + (o.h ? ' sized' : '')} data-tip="Double-click to go inside" onDoubleClick={(e) => { e.stopPropagation(); enter(o.id) }} onKeyDown={(e) => { if (e.key === 'Enter') { e.stopPropagation(); enter(o.id) } }}>
      <span className="ct"><TypeIcon type={o.type} />{o.title}</span>
      <span className="counts">{habits.length > 0 && <span><i className="ring" style={{ '--p': done / habits.length } as any} />{done}/{habits.length} today</span>}{left > 0 && <span>{left} open</span>}{o.type === 'project' && tasks.length > 0 && <span>{Math.round(((tasks.length - left) / tasks.length) * 100)}% done</span>}</span>
      <span className={'kids' + (o.h ? ' nowheel' : '')} data-n={kids.length}>{(o.h ? kids : kids.slice(0, kids.length > 5 ? 4 : 5)).map((k) => <span key={k.id} className="kid"><TypeIcon type={k.type} size={12} />{k.title}</span>)}</span>
      {!o.h && kids.length > 5 && <span className="kid dim">and {kids.length - 4} more</span>}
      {!kids.length && <span className="kid dim">Empty. {matchMedia('(pointer: coarse)').matches ? 'Tap' : 'Double-click'} to go in.</span>}
    </button>
  )
}

function HabitCard({ id }: { id: string }) {
  const s = useS()
  const h = s.habits.find((x) => x.id === id)!
  const from = addDays(s.today, -13)
  const r = useRange(from, s.today)
  return <>
    <HabitRow h={h} date={s.today} days={r?.habit_days ?? []} logs={r?.step_logs} dense />
    <div className="dots">{days(from, 14).map((d) => { const st = dayOf(r?.habit_days ?? [], id, d).status; return <i key={d} className={st ?? 'off'} data-tip={`${relDay(d, s.today)}: ${st && !(isFlexible(h) && st === 'open') ? statusWord[st] : 'not planned'}`} /> })}<small>{habitNote(h) ? '' : h.schedule_text}</small></div>
  </>
}

const lens: Record<string, string> = { today: '/today', week: '/habits', heatmap: '/habits', kanban: '/board', burndown: '/board', calendar: '/calendar', time: '/time', goals: '/goals' }
function View({ o, s }: { o: Obj; s: State }) {
  const kind = o.props?.view as string
  const scope = o.target_id ?? null
  const of = scope ? index(s.objects).by.get(scope)?.title : null
  const name = viewNames.find(([v]) => v === kind)?.[1] ?? 'View'
  return (
    <div className="view">
      <header><b className="ct">{o.title || name}</b>{of && <small>{of}</small>}<span className="grow" />{lens[kind] && <Icon label={`Open ${o.title || name} full size`} className="nodrag" onClick={() => go(lens[kind] + (scope ? '?scope=' + scope : ''))}><Maximize2 size={14} /></Icon>}</header>
      <div className="viewbody nowheel">
        {kind === 'today' && <TodayCard scope={scope} />}
        {kind === 'week' && <WeekCard scope={scope} />}
        {kind === 'heatmap' && <Heatmap scope={scope} weeks={Math.max(8, Math.min(52, Math.floor((sizeOf(o).w - 32) / 17)))} />}
        {kind === 'kanban' && <Board scope={scope} compact />}
        {kind === 'burndown' && <Burndown scope={scope} />}
        {kind === 'calendar' && <CalendarCard scope={scope} />}
        {kind === 'time' && <TimeCard scope={scope} />}
        {kind === 'goals' && <GoalList scope={scope} />}
        {kind === 'list' && <ListView scope={scope} />}
      </div>
    </div>
  )
}

// --- links -------------------------------------------------------------------

function side(a: any, b: any) {
  const ax = a.internals.positionAbsolute.x + a.measured.width / 2, ay = a.internals.positionAbsolute.y + a.measured.height / 2
  const bx = b.internals.positionAbsolute.x + b.measured.width / 2, by = b.internals.positionAbsolute.y + b.measured.height / 2
  const dx = bx - ax, dy = by - ay, w = a.measured.width / 2, h = a.measured.height / 2
  if (Math.abs(dx) * h > Math.abs(dy) * w) return dx > 0 ? { x: ax + w, y: ay, p: Position.Right } : { x: ax - w, y: ay, p: Position.Left }
  return dy > 0 ? { x: ax, y: ay + h, p: Position.Bottom } : { x: ax, y: ay - h, p: Position.Top }
}
const words: Record<string, string> = { supports: 'supports', blocks: 'blocks', relates_to: '' }
function LinkLine({ id, source, target, selected, data, markerEnd }: EdgeProps) {
  const a = useInternalNode(source), b = useInternalNode(target)
  if (!a?.measured.width || !b?.measured.width) return null
  const p = side(a, b), q = side(b, a)
  const [d, x, y] = getBezierPath({ sourceX: p.x, sourceY: p.y, sourcePosition: p.p, targetX: q.x, targetY: q.y, targetPosition: q.p })
  const rel = data?.relation as string
  const set = async (relation: string) => { await act('DELETE', `/links/${id}`); await act('POST', '/links', { from_id: source, to_id: target, relation }) }
  return <>
    <BaseEdge path={d} markerEnd={markerEnd} className={'rel-' + rel} interactionWidth={18} />
    {(selected || words[rel]) && <EdgeLabelRenderer><div className="edgelabel nodrag nopan" style={{ transform: `translate(-50%,-50%) translate(${x}px,${y}px)` }}>
      {selected ? <Menu label="Change this link" className="chip" items={[...Object.entries({ relates_to: 'Related to', supports: 'Supports', blocks: 'Blocks' }).map(([k, text]) => ({ text, on: k === rel, run: () => set(k) })), { text: 'Remove link', danger: true, run: () => act('DELETE', `/links/${id}`) }]}>{words[rel] || 'related'}</Menu> : words[rel]}
    </div></EdgeLabelRenderer>}
  </>
}

const nodeTypes = { card: Card }
const edgeTypes = { link: LinkLine }

// --- the map -----------------------------------------------------------------

const views = new Map<string, { x: number; y: number; zoom: number }>()

export function MapPage({ id }: { id: string | null }) {
  const s = useS()
  if (id && !index(s.objects).by.has(id)) return <div className="page"><Crumbs id={null} /><p>That part of the map was archived or removed.</p><Button tip="Open the top of the map" onClick={() => go('/map')}>Go to the top</Button></div>
  return <ReactFlowProvider key={id ?? 'root'}><Canvas id={id} /></ReactFlowProvider>
}

function Canvas({ id }: { id: string | null }) {
  const s = useS()
  const phone = usePhone()
  const { q } = useLoc()
  const flow = useReactFlow<N>()
  const here = id ?? ''
  const box = useRef<HTMLDivElement>(null)
  const kids = useMemo(() => {
    const status = new Map(s.tasks.map((t) => [t.id, t]))
    // Finished work leaves the map a day later; the board and review keep it.
    return (index(s.objects).kids.get(id) ?? []).filter((o) => { const t = status.get(o.id); return !t || isOpen(t) || (t.status === 'done' && Date.now() - Date.parse(t.completed_at ?? '') < 864e5) })
  }, [s.objects, s.tasks, id])
  const make = useCallback((o: Obj, old?: N): N => { const z = sizeOf(o); return { ...old, id: o.id, type: 'card', position: old?.dragging ? old.position : { x: o.x, y: o.y }, data: { o }, width: z.w, height: z.h || undefined, zIndex: o.type === 'shape' ? -1 : o.z, ariaLabel: `${typeName[o.type]} ${o.title}` } }, [])
  const [nodes, setNodes] = useState<N[]>(() => kids.map((o) => make(o)))
  useEffect(() => { setNodes((old) => { const by = new Map(old.map((n) => [n.id, n])); return kids.map((o) => make(o, by.get(o.id))) }) }, [kids, make])
  const ids = useMemo(() => new Set(kids.map((k) => k.id)), [kids])
  const edges = useMemo<Edge[]>(() => s.links.filter((l) => ids.has(l.from_id) && ids.has(l.to_id)).map((l) => ({ id: l.id, source: l.from_id, target: l.to_id, type: 'link', data: { relation: l.relation }, ...(l.relation === 'relates_to' ? {} : { markerEnd: { type: 'arrowclosed' as any, width: 16, height: 16 } }) })), [s.links, ids])
  const [selEdge, setSelEdge] = useState<string | null>(null)

  const enter = useCallback((to: string) => {
    const n = flow.getNode(to)
    if (!n || matchMedia('(prefers-reduced-motion: reduce)').matches) return go('/map/' + to)
    void flow.fitView({ nodes: [{ id: to }], duration: 260, padding: 0, maxZoom: 4 })
    setTimeout(() => go('/map/' + to), 240)
  }, [flow])

  // Arriving at something named in the address: bring it into view.
  const o = q.get('o')
  const ready = useNodesInitialized()
  const saw = useRef<string | null>(null)
  useEffect(() => { if (ready && o && ids.has(o) && saw.current === null && !views.has(here)) void flow.fitView({ nodes: [{ id: o }], maxZoom: 1, duration: 200 }); if (ready) saw.current = o ?? '' }, [ready])

  const over = (n: N) => {
    const w = n.measured?.width ?? 200, h = n.measured?.height ?? 80
    const cx = n.position.x + w / 2, cy = n.position.y + h / 2
    return flow.getNodes().find((m) => m.id !== n.id && !m.selected && isContainer(m.data.o.type) && cx > m.position.x && cx < m.position.x + (m.measured?.width ?? 0) && cy > m.position.y && cy < m.position.y + (m.measured?.height ?? 0))
  }
  const [target, setTarget] = useState<string | null>(null)
  const stop = (_: unknown, n: N, moved: N[]) => {
    const into = over(n)
    setTarget(null)
    const body: Record<string, object> = {}
    for (const m of moved.length ? moved : [n]) {
      const cur = kids.find((k) => k.id === m.id)
      if (into) body[m.id] = { parent_id: into.id, x: Math.round(m.position.x - into.position.x), y: Math.round(m.position.y - into.position.y) }
      else if (cur && (cur.x !== m.position.x || cur.y !== m.position.y)) body[m.id] = { x: Math.round(m.position.x), y: Math.round(m.position.y) }
    }
    if (Object.keys(body).length) void act('PATCH', '/objects', body, into ? { done: `Moved into ${into.data.o.title}`, undo: true } : {})
  }
  const change = useCallback((c: NodeChangeset<N>) => setNodes((ns) => c.applyTo(ns)), [])
  const connect = async (c: Connection) => {
    if (c.source === c.target) return
    const a = kids.find((k) => k.id === c.source)?.type, b = kids.find((k) => k.id === c.target)?.type
    await act('POST', '/links', { from_id: c.source, to_id: c.target, relation: b === 'goal' && a !== 'goal' ? 'supports' : 'relates_to' })
  }

  const centre = (): { x: number; y: number } => {
    const r = box.current!.getBoundingClientRect()
    const p = flow.screenToFlowPosition({ x: r.left + r.width / 2 - 120, y: r.top + r.height / 2 - 60 })
    let at = { x: Math.round(p.x / 20) * 20, y: Math.round(p.y / 20) * 20 }
    // Step out from the middle until it does not land on something.
    const hit = (q: typeof at) => flow.getNodes().some((n) => q.x < n.position.x + (n.measured?.width ?? 240) + 10 && q.x + 250 > n.position.x && q.y < n.position.y + (n.measured?.height ?? 80) + 10 && q.y + 90 > n.position.y)
    for (let k = 1; hit(at) && k < 60; k++) at = { x: at.x + (k % 3 === 0 ? -520 : 260), y: at.y + (k % 3 === 0 ? 120 : 0) }
    return at
  }
  const plain = async (type: ObjType, props: object, title = '', size = {}, at = centre(), target_id: string | null = null) => {
    const made = await act<{ id: string }>('POST', '/objects', { type, title, target_id, place: { parent_id: id, ...at, ...size, props } })
    if (made) setNodes((ns) => ns.map((n) => ({ ...n, selected: n.id === made.id })))
  }
  const add = (type: ObjType, at?: { x: number; y: number }) => { spot.at = at ?? centre(); setQ({ add: type }) }

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if ((e.target as Element).closest?.('input,textarea,select,[contenteditable],dialog,.panel') || e.metaKey || e.ctrlKey) return
      const sel = flow.getNodes().filter((n) => n.selected)
      if ((e.key === 'Backspace' || e.key === 'Delete') && sel.length) {
        e.preventDefault()
        void (async () => { for (const n of sel) if (!(await act('DELETE', `/objects/${n.id}`))) return; toast(sel.length === 1 ? `${sel[0].data.o.title || 'It'} archived` : `${sel.length} things archived`, { undo: true }) })()
      } else if ((e.key === 'Backspace' || e.key === 'Delete') && selEdge) { void act('DELETE', `/links/${selEdge}`, undefined, { done: 'Link removed', undo: true }); setSelEdge(null) }
      else if (e.key === 'Enter' && sel.length === 1) isContainer(sel[0].data.o.type) ? enter(sel[0].id) : open(sel[0].id)
      else if (e.key === 'Escape' && !sel.length && !document.querySelector('.panel') && id) go(up ? '/map/' + up : '/map')
    }
    addEventListener('keydown', key)
    return () => removeEventListener('keydown', key)
  })
  const up = id ? index(s.objects).by.get(id)?.parent_id : null
  const shown = useMemo(() => (target ? nodes.map((n) => (n.id === target ? { ...n, data: { ...n.data, drop: true } } : n)) : nodes), [nodes, target])
  // A phone cannot show the whole map and stay readable, so it starts at the top left.
  const start = views.get(here) ?? (phone && kids.length ? { zoom: 0.8, x: 14 - Math.min(...kids.map((k) => k.x)) * 0.8, y: 66 - Math.min(...kids.map((k) => k.y)) * 0.8 } : undefined)
  return (
    <Enter.Provider value={enter}>
      <div className="map" ref={box}>
        <div className="maphead"><Crumbs id={id} />{id && <Icon label="Details" onClick={() => open(id)}><PanelRight size={16} /></Icon>}</div>
        <ReactFlow<N> nodes={shown} edges={edges.map((e) => ({ ...e, selected: e.id === selEdge }))} nodeTypes={nodeTypes} edgeTypes={edgeTypes} onNodesChange={change} connectionMode={ConnectionMode.Loose}
          defaultViewport={start} fitView={!start} fitViewOptions={{ maxZoom: 1, minZoom: phone ? 0.45 : 0.3, padding: { top: '70px', bottom: '90px', x: '30px' } }} minZoom={0.1} maxZoom={2.5} onMoveEnd={(_, v) => views.set(here, v)}
          onNodeDrag={(_, n) => { const t = over(n)?.id ?? null; if (t !== target) setTarget(t) }} onNodeDragStop={stop} onConnect={connect} nodeDragThreshold={4}
          onNodeClick={(e, n) => { setSelEdge(null); const real = n.data.o.type === 'shortcut' && n.data.o.target_id ? index(s.objects).by.get(n.data.o.target_id) : n.data.o; if (matchMedia('(pointer: coarse)').matches && real && isContainer(real.type)) return enter(real.id); if (!(e.target as Element).closest('button,input,textarea,select,label,a') && !['text', 'shape', 'view', 'area', 'project'].includes(n.data.o.type)) open(n.id) }}
          onNodeDoubleClick={(_, n) => { const r = n.data.o.type === 'shortcut' && n.data.o.target_id ? index(s.objects).by.get(n.data.o.target_id) : n.data.o; if (r && isContainer(r.type)) enter(r.id) }}
          onEdgeClick={(_, e) => setSelEdge(e.id)} onPaneClick={(e) => { setSelEdge(null); if (e.detail === 2) add('task', snap(flow.screenToFlowPosition({ x: e.clientX, y: e.clientY }))) }}
          zoomOnDoubleClick={false} panOnScroll={!phone} selectionOnDrag={false} deleteKeyCode={null} snapToGrid snapGrid={[10, 10]} proOptions={{ hideAttribution: true }} onlyRenderVisibleElements={kids.length > 80}>
          <Background variant={BackgroundVariant.Dots} gap={24} size={1.4} />
          {!phone && <Controls showInteractive={false} position="bottom-right" />}
          {!phone && kids.length > 8 && <MiniMap pannable zoomable position="bottom-left" nodeColor={(n) => paint((n as N).data.o.color)} />}
        </ReactFlow>
        {!kids.length && <div className="mapempty"><p>Nothing in here yet.</p><Button tip="Add a task here" kind="main" onClick={() => add('task')}><Plus size={16} />Add the first thing</Button></div>}
        <div className="dock" role="toolbar" aria-label="Add to the map">
          {(['task', 'habit', 'note', 'goal', 'tracker', 'project', 'area'] as ObjType[]).slice(0, phone ? 3 : 7).map((t) => <Icon key={t} label={`Add ${typeName[t].toLowerCase()}`} onClick={() => add(t)}><TypeIcon type={t} size={18} />{!phone && <span>{typeName[t]}</span>}</Icon>)}
          <Menu label="Add a view" className="icon" items={viewNames.map(([v, text]) => ({ text, run: () => plain('view', { view: v }, '', v === 'kanban' ? { w: 760, h: 380 } : v === 'heatmap' ? { w: 520, h: 230 } : { w: 460, h: 320 }, undefined, id) }))}><LayoutGrid size={18} />{!phone && <span>View</span>}</Menu>
          <Menu label="Add text or a shape" className="icon" items={[
            { text: 'Heading', icon: <Type size={16} />, run: () => plain('text', { size: 'l' }, 'Heading') }, { text: 'Text', icon: <Type size={14} />, run: () => plain('text', { size: 'm' }, 'Text') },
            { text: 'Box', icon: <Shapes size={15} />, run: () => plain('shape', { shape: 'rect' }, '', { w: 320, h: 220 }) }, { text: 'Oval', icon: <Shapes size={15} />, run: () => plain('shape', { shape: 'ellipse' }, '', { w: 220, h: 140 }) },
            { text: 'Shortcut to something', icon: <CornerDownRight size={15} />, run: () => setQ({ find: 'shortcut' }) },
          ]}><Shapes size={18} />{!phone && <span>Draw</span>}</Menu>
        </div>
      </div>
    </Enter.Provider>
  )
}
const snap = (p: { x: number; y: number }) => ({ x: Math.round(p.x / 10) * 10, y: Math.round(p.y / 10) * 10 })
