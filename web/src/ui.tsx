import { Check, ChevronDown, Minus, X } from 'lucide-react'
import { useEffect, useLayoutEffect, useRef, useState, type ButtonHTMLAttributes, type CSSProperties, type ReactNode } from 'react'
import { SWATCHES } from './lib'
import type { DayStatus } from './types'

/** tip says what pressing it does. It is required, so no button goes unexplained. */
export function Button({ kind = 'plain', small, tip, className = '', ...p }: ButtonHTMLAttributes<HTMLButtonElement> & { tip: string; kind?: 'plain' | 'main' | 'quiet' | 'danger'; small?: boolean }) {
  return <button type="button" data-tip={tip} {...p} className={`btn ${kind} ${small ? 'small' : ''} ${className}`} />
}
export function Icon({ label, tip, children, className = '', ...p }: ButtonHTMLAttributes<HTMLButtonElement> & { label: string; tip?: string }) {
  return <button type="button" aria-label={label} data-tip={tip ?? label} {...p} className={`icon ${className}`}>{children}</button>
}
export function Field({ label, hint, children, row }: { label: string; hint?: ReactNode; children: ReactNode; row?: boolean }) {
  return <label className={`field ${row ? 'side' : ''}`}><span>{label}</span>{children}{hint && <small>{hint}</small>}</label>
}
export function Toggle({ label, hint, on, set }: { label: string; hint?: string; on: boolean; set: (v: boolean) => void }) {
  return (
    <label className="toggle"><span>{label}{hint && <small>{hint}</small>}</span>
      <input type="checkbox" role="switch" checked={on} onChange={(e) => set(e.target.checked)} /></label>
  )
}
export function Segments<T extends string>({ value, set, options, label }: { value: T; set: (v: T) => void; options: [T, string, string?][]; label: string }) {
  return (
    <div className="segments" role="radiogroup" aria-label={label}>
      {options.map(([v, l, tip]) => <button key={v} type="button" role="radio" data-tip={tip} aria-checked={v === value} onClick={() => set(v)}>{l}</button>)}
    </div>
  )
}
/** A one-line box that wraps and grows, so nothing written in it is cut off. */
export function Grow({ set, ...p }: { set: (v: string) => void; value: string; placeholder?: string; className?: string; 'aria-label'?: string }) {
  const box = useRef<HTMLTextAreaElement>(null)
  useLayoutEffect(() => { const b = box.current!; const fit = () => { b.style.height = 'auto'; b.style.height = b.scrollHeight + 2 + 'px' }; fit(); const w = new ResizeObserver(() => { if (b.clientWidth !== last) { last = b.clientWidth; fit() } }); let last = b.clientWidth; w.observe(b); return () => w.disconnect() }, [p.value])
  return <textarea ref={box} rows={1} {...p} onChange={(e) => set(e.target.value.replace(/\n/g, ' '))} onKeyDown={(e) => { if (e.key === 'Enter') e.preventDefault() }} />
}
/** An input that saves when you leave it, or press Enter. */
export function Edit({ value, save, area, className = '', ...p }: { value: string; save: (v: string) => void; area?: boolean; className?: string; placeholder?: string; type?: string; 'aria-label'?: string; inputMode?: 'decimal' | 'numeric'; min?: number; step?: string; list?: string }) {
  const [v, setV] = useState(value)
  const live = useRef(false)
  useEffect(() => { if (!live.current) setV(value) }, [value])
  const box = useRef<HTMLTextAreaElement>(null)
  useLayoutEffect(() => { if (box.current) { box.current.style.height = 'auto'; box.current.style.height = box.current.scrollHeight + 2 + 'px' } }, [v])
  const on = {
    value: v, className,
    onFocus: () => { live.current = true },
    onChange: (e: any) => setV(e.target.value),
    onBlur: () => { live.current = false; if (v !== value) save(v) },
  }
  const keys = (e: any) => {
    if (e.key === 'Enter' && (!area || e.metaKey || e.ctrlKey)) e.currentTarget.blur()
    if (e.key === 'Escape') { e.stopPropagation(); setV(value); live.current = false; requestAnimationFrame(() => box.current?.blur()) }
  }
  return area ? <textarea rows={1} ref={box} {...p} {...on} onKeyDown={keys} /> : <input {...p} {...on} onKeyDown={keys} />
}

export const statusWord: Record<DayStatus, string> = { completed: 'done', skipped: 'skipped', missed: 'missed', open: 'not done' }
export function Tick({ status, onClick, label, size = 26, color, partial }: { status: DayStatus; onClick?: (e: React.MouseEvent) => void; label: string; size?: number; color?: string; partial?: string }) {
  return (
    <button type="button" className={`tick ${status} nodrag`} style={{ '--s': size + 'px', '--tick': color } as CSSProperties} aria-pressed={status === 'completed'} aria-label={`${label}, ${statusWord[status]}`} data-tip={status === 'open' ? `Mark ${label} done` : `Clear: ${label} is marked ${statusWord[status]}`} onClick={onClick}>
      {status === 'completed' ? <Check size={size * 0.62} strokeWidth={3} /> : status === 'skipped' ? <Minus size={size * 0.55} strokeWidth={3} /> : partial}
    </button>
  )
}

export function Menu({ label, children, items, className = '' }: { label: string; children?: ReactNode; className?: string; items: (false | null | undefined | { text: string; run: () => void; icon?: ReactNode; danger?: boolean; on?: boolean })[] }) {
  const [at, setAt] = useState<{ x: number; y: number; up: boolean } | null>(null)
  const btn = useRef<HTMLButtonElement>(null)
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!at) return
    list.current?.showPopover?.()
    list.current?.querySelector('button')?.focus({ preventScroll: true })
    const shut = (e: Event) => { if (!(e.target instanceof Node && (list.current?.contains(e.target) || (e.type === 'pointerdown' && btn.current?.contains(e.target))))) setAt(null) }
    addEventListener('pointerdown', shut, true)
    addEventListener('wheel', shut, { capture: true, passive: true })
    return () => { removeEventListener('pointerdown', shut, true); removeEventListener('wheel', shut, true) }
  }, [at])
  const toggle = (e: React.MouseEvent) => {
    e.stopPropagation()
    if (at) return setAt(null)
    const r = btn.current!.getBoundingClientRect()
    const up = r.bottom + items.length * 38 + 16 > innerHeight && r.top > innerHeight / 2
    setAt({ x: Math.max(8, Math.min(r.left, innerWidth - 228)), y: up ? innerHeight - r.top + 4 : r.bottom + 4, up })
  }
  const keys = (e: React.KeyboardEvent) => {
    const all = [...(list.current?.querySelectorAll('button') ?? [])]
    const i = all.indexOf(document.activeElement as HTMLButtonElement)
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); all[(i + (e.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length]?.focus() }
    if (e.key === 'Escape') { e.stopPropagation(); setAt(null); btn.current?.focus() }
  }
  return (
    <>
      <button ref={btn} type="button" className={`${className || 'icon'} nodrag`} aria-haspopup="menu" aria-expanded={!!at} aria-label={children && className ? undefined : label} data-tip={label} onClick={toggle}>{children ?? <ChevronDown size={16} />}</button>
      {at && (
        <div ref={list} className="menu" role="menu" aria-label={label} onKeyDown={keys} popover="manual" onClick={(e) => e.stopPropagation()}
          style={{ left: at.x, [at.up ? 'bottom' : 'top']: at.y }}>
          {items.map((it, i) => it && (
            <button key={i} type="button" role="menuitem" className={it.danger ? 'danger' : ''} onClick={() => { setAt(null); it.run() }}>
              {it.icon}<span>{it.text}</span>{it.on && <Check size={15} />}
            </button>
          ))}
        </div>
      )}
    </>
  )
}

export function Dialog({ title, close, children, wide, typing }: { title: string; close: () => void; children: ReactNode; wide?: boolean; typing?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => { const d = ref.current!; if (!d.open) d.showModal(); if (!typing && matchMedia('(pointer: coarse)').matches) d.querySelector<HTMLElement>('.dialog')!.focus(); else d.querySelector<HTMLElement>('.dialog > header ~ * :is(input:not([type=radio],[type=checkbox]), textarea), .dialog > input')?.focus(); return () => d.close() }, [])
  return (
    <dialog ref={ref} className={wide ? 'wide' : ''} aria-label={title} onCancel={(e) => { e.preventDefault(); close() }} onPointerDown={(e) => { if (e.target === ref.current) close() }}>
      <div className="dialog" tabIndex={-1}><header><h2>{title}</h2><Icon label="Close" onClick={close}><X size={18} /></Icon></header>{children}</div>
    </dialog>
  )
}

export function Swatches({ value, set }: { value: string | null; set: (v: string | null) => void }) {
  return (
    <div className="swatches" role="radiogroup" aria-label="Colour">
      <button type="button" role="radio" aria-checked={!value} aria-label="No colour" className="none" onClick={() => set(null)}><X size={12} /></button>
      {SWATCHES.map(([name, hex], i) => (
        <button key={hex} type="button" role="radio" aria-checked={value?.toLowerCase() === hex} aria-label={name} style={{ background: `var(--c${i})` }} onClick={() => set(hex)} />
      ))}
    </div>
  )
}

export const Empty = ({ children, action }: { children: ReactNode; action?: ReactNode }) => <div className="empty"><p>{children}</p>{action}</div>

/** What to say about the thing under the pointer: its tip, or its name when that is not already on show. */
function tipFor(target: EventTarget | null): [HTMLElement, string] | null {
  const el = (target as Element | null)?.closest?.('[data-tip], button, a[href], [role=radio]') as HTMLElement | null
  if (!el) return null
  if (el.dataset.tip) return [el, el.dataset.tip]
  const label = el.getAttribute('aria-label'), text = el.textContent?.trim() ?? ''
  if (label && label !== text) return [el, label]
  const cut = [el, ...el.querySelectorAll<HTMLElement>('*')].some((x) => x.scrollWidth > x.clientWidth + 1 && getComputedStyle(x).overflowX === 'hidden')
  return cut && text ? [el, text] : null
}
/** One tooltip for everything, by pointer or keyboard. Touch has no hover, so it gets none. */
export function Tips() {
  const [tip, setTip] = useState<{ text: string; r: DOMRect; side: boolean } | null>(null)
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    let t: ReturnType<typeof setTimeout>, on: HTMLElement | null = null
    const hide = () => { clearTimeout(t); on = null; setTip(null) }
    const show = (e: Event) => {
      if ((e as PointerEvent).pointerType === 'touch') return
      const found = tipFor(e.target)
      if (!found) return hide()
      const [el, text] = found
      if (el === on) return
      if (e.type === 'focusin' && !el.matches(':focus-visible')) return
      clearTimeout(t)
      on = el
      t = setTimeout(() => {
        if (!el.isConnected) return hide()
        // Beside the rail, so it does not cover the button above.
        setTip({ text, r: el.getBoundingClientRect(), side: !!el.closest('.rail') && innerWidth > 760 })
      }, el.matches('button, a') ? 350 : 60)
    }
    const all: [string, (e: Event) => void, boolean?][] = [['pointerover', show], ['focusin', show], ['focusout', hide], ['scroll', hide, true], ['pointerdown', hide, true], ['keydown', hide, true]]
    all.forEach(([k, f, c]) => addEventListener(k, f, c))
    return () => { clearTimeout(t); all.forEach(([k, f, c]) => removeEventListener(k, f, c)) }
  }, [])
  // A popover, so it sits above dialogs too.
  // Placed once its size is known, so all of it is on the screen whatever it says.
  useLayoutEffect(() => {
    const b = box.current
    if (!tip || !b) return
    b.showPopover?.()
    const { r, side } = tip, w = b.offsetWidth, h = b.offsetHeight, gap = 7, edge = 8
    const x = side ? r.right + gap : r.left + r.width / 2 - w / 2
    const above = r.top - h - gap
    const y = side ? r.top + r.height / 2 - h / 2 : above >= edge ? above : r.bottom + gap
    b.style.left = Math.max(edge, Math.min(innerWidth - w - edge, x)) + 'px'
    b.style.top = Math.max(edge, Math.min(innerHeight - h - edge, y)) + 'px'
  }, [tip])
  return tip && <div key={tip.text + tip.r.x + tip.r.y} ref={box} popover="manual" className="tip" role="presentation">{tip.text}</div>
}

export function useMedia(q: string) {
  const [on, set] = useState(() => matchMedia(q).matches)
  useEffect(() => { const m = matchMedia(q); const f = () => set(m.matches); m.addEventListener('change', f); return () => m.removeEventListener('change', f) }, [q])
  return on
}
export const usePhone = () => useMedia('(max-width: 760px)')
/** The clock, so timers and "now" lines move. */
export function useNow(ms = 30_000) {
  const [n, set] = useState(Date.now)
  useEffect(() => { const t = setInterval(() => set(Date.now()), ms); return () => clearInterval(t) }, [ms])
  return n
}
