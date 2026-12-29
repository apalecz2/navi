import { addDays, dow, hhmm } from './lib'

export type Captured = { title: string; due_on?: string; due_time?: string; focus_on?: string; priority?: number; estimate_minutes?: number; within?: string }

const days = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat']

/**
 * Reads what a person types into the add box: "Call mum tomorrow 5pm !2 30m #work".
 * Only words it is sure about are taken out; the rest is the title.
 */
export function capture(text: string, today: string): Captured {
  const out: Captured = { title: '' }
  let t = ` ${text.trim()} `
  const take = (re: RegExp, fn: (m: RegExpMatchArray) => boolean | void) => {
    const m = t.match(re)
    if (m && fn(m) !== false) t = t.replace(m[0], ' ')
  }
  take(/ !([123])(?= )/, (m) => { out.priority = +m[1] })
  take(/ #([\p{L}\d_-]+)(?= )/u, (m) => { out.within = m[1].toLowerCase().replace(/_/g, ' ') })
  take(/ (\d+(?:\.\d)?)(h|hr|m|min)(?= )/i, (m) => { out.estimate_minutes = Math.round(+m[1] * (m[2][0].toLowerCase() === 'h' ? 60 : 1)) })
  take(/ (?:by |on |due )?(today|tonight|tomorrow|tmr)(?= )/i, (m) => {
    const tomorrow = m[1].toLowerCase().startsWith('tom') || m[1].toLowerCase() === 'tmr'
    if (tomorrow) out.due_on = addDays(today, 1)
    else out.due_on = out.focus_on = today
    if (m[1].toLowerCase() === 'tonight') out.due_time = '20:00'
  })
  if (!out.due_on) {
    take(/ (?:by |on |due |next )?(mon|tue|wed|thu|fri|sat|sun)(?:day|sday|nesday|rsday|urday)?(?= )/i, (m) => {
      const n = (days.indexOf(m[1].toLowerCase()) - dow(today) + 7) % 7 || 7
      out.due_on = addDays(today, n)
    })
  }
  if (!out.due_on) take(/ (?:by |on |due )?(\d{4}-\d{2}-\d{2})(?= )/, (m) => { out.due_on = m[1] })
  if (!out.due_on) take(/ in (\d{1,3}) (day|week)s?(?= )/i, (m) => { out.due_on = addDays(today, +m[1] * (m[2].toLowerCase() === 'week' ? 7 : 1)) })
  take(/ (?:at )?(\d{1,2})(?::(\d{2}))? ?(am|pm)(?= )/i, (m) => {
    const h = (+m[1] % 12) + (m[3].toLowerCase() === 'pm' ? 12 : 0)
    if (+m[1] > 12 || +(m[2] ?? 0) > 59) return false
    out.due_time = hhmm(h * 60 + +(m[2] ?? 0))
  })
  if (!out.due_time || out.due_time === '20:00') {
    take(/ (?:at )?([01]?\d|2[0-3]):([0-5]\d)(?= )/, (m) => { out.due_time = hhmm(+m[1] * 60 + +m[2]) })
  }
  if (out.due_time && !out.due_on) out.due_on = out.focus_on = today
  out.title = t.replace(/\s+/g, ' ').trim()
  return out
}
