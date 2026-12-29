import { Check, ChevronDown, Minus, X } from 'lucide-react'
import { useEffect, useLayoutEffect, useRef, useState, type ButtonHTMLAttributes, type CSSProperties, type ReactNode } from 'react'
import { SWATCHES } from './lib'
import type { DayStatus } from './types'

export function Button({ kind = 'plain', small, className = '', ...p }: ButtonHTMLAttributes<HTMLButtonElement> & { kind?: 'plain' | 'main' | 'quiet' | 'danger'; small?: boolean }) {
  return <button type="button" {...p} className={`btn ${kind} ${small ? 'small' : ''} ${className}`} />
}
export function Icon({ label, children, className = '', ...p }: ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return <button type="button" aria-label={label} title={label} {...p} className={`icon ${className}`}>{children}</button>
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
export function Segments<T extends string>({ value, set, options, label }: { value: T; set: (v: T) => void; options: [T, string][]; label: string }) {
  return (
    <div className="segments" role="radiogroup" aria-label={label}>
      {options.map(([v, l]) => <button key={v} type="button" role="radio" aria-checked={v === value} onClick={() => set(v)}>{l}</button>)}
    </div>
  )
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
    <button type="button" className={`tick ${status} nodrag`} style={{ '--s': size + 'px', '--tick': color } as CSSProperties} aria-pressed={status === 'completed'} aria-label={`${label}, ${statusWord[status]}`} onClick={onClick}>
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
      <button ref={btn} type="button" className={`${className || 'icon'} nodrag`} aria-haspopup="menu" aria-expanded={!!at} aria-label={children && className ? undefined : label} title={label} onClick={toggle}>{children ?? <ChevronDown size={16} />}</button>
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

/** One tooltip for every mark: anything with data-tip, by pointer or keyboard. */
export function Tips() {
  const [tip, setTip] = useState<{ text: string; x: number; y: number } | null>(null)
  useEffect(() => {
    const show = (e: Event) => {
      const el = (e.target as Element | null)?.closest?.('[data-tip]') as HTMLElement | null
      if (!el) return setTip(null)
      const r = el.getBoundingClientRect()
      setTip({ text: el.dataset.tip!, x: Math.max(90, Math.min(innerWidth - 90, r.left + r.width / 2)), y: r.top })
    }
    const hide = () => setTip(null)
    addEventListener('pointerover', show); addEventListener('focusin', show); addEventListener('focusout', hide); addEventListener('scroll', hide, true); addEventListener('pointerdown', hide)
    return () => { removeEventListener('pointerover', show); removeEventListener('focusin', show); removeEventListener('focusout', hide); removeEventListener('scroll', hide, true); removeEventListener('pointerdown', hide) }
  }, [])
  return tip && <div className="tip" role="presentation" style={{ left: tip.x, top: tip.y }}>{tip.text}</div>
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
