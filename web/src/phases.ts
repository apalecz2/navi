import type { Habit, Step, StepLog } from './types'

/** One stretch of the guide: getting into place, doing it, or changing sides. */
export type Phase = { kind: 'ready' | 'work' | 'switch'; step: Step; set: number; side: 0 | 1 | 2; secs: number | null; ends: boolean }

const READY = 8, AGAIN = 5, SWITCH = 4
/** A hold said to be for each side is halved, with a moment to change over. */
export const twoSided = (x: Step) => x.kind === 'timed' && /\b(each|per|both|either) (side|leg|arm|hip)s?\b|\bleft then right\b/i.test(`${x.title} ${x.note}`)
export const holdOf = (x: Step) => (x.kind === 'timed' ? x.seconds || 30 : x.seconds || null)
/** Lifting needs numbers written down, so it keeps its own page. */
export const canGuide = (steps: Step[]) => steps.some((x) => holdOf(x)) && steps.every((x) => x.kind !== 'strength')

export function phases(steps: Step[], logs: StepLog[] = []): Phase[] {
  const out: Phase[] = []
  for (const step of steps) {
    let first = true
    for (let set = 1; set <= (step.kind === 'check' ? 1 : Math.max(1, step.sets)); set++) {
      if (logs.some((l) => l.step_id === step.id && l.set_no === set)) continue
      const secs = holdOf(step), sides = secs !== null && secs > 1 && twoSided(step)
      out.push({ kind: 'ready', step, set, side: 0, secs: first ? READY : AGAIN, ends: false })
      if (sides) {
        out.push({ kind: 'work', step, set, side: 1, secs: Math.ceil(secs / 2), ends: false }, { kind: 'switch', step, set, side: 0, secs: SWITCH, ends: false })
        out.push({ kind: 'work', step, set, side: 2, secs: Math.floor(secs / 2), ends: true })
      } else out.push({ kind: 'work', step, set, side: 0, secs, ends: true })
      first = false
    }
  }
  return out
}
/** Seconds the timed part takes. Steps with no time count as nothing. */
export const lasts = (ps: Phase[]) => ps.reduce((n, p) => n + (p.secs ?? 0), 0)
export const mmss = (s: number) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`

/** Where Start goes: led through it when it can be, its list of sets when not. */
export const startOf = (h: Habit, date: string | null = null) => {
  const q = [canGuide(h.steps) && 'guide=1', date && `date=${date}`].filter(Boolean).join('&')
  return `/workout/${h.id}${q ? '?' + q : ''}`
}
