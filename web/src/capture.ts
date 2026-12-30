import { addDays, dow, hhmm, mins } from './lib'
import { DAYS, firstRepeat } from './repeat'

export type Captured = { title: string; due_on?: string; due_time?: string; focus_on?: string; priority?: number; estimate_minutes?: number; within?: string; repeat?: string }

const days = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat']
const dayWord = '(?:mon|tue|wed|thu|fri|sat|sun)(?:day|sday|nesday|rsday|urday)?'
const every = new RegExp(` every (other |\\d{1,2} )?(?:(day|weekday|week|month|year)s?|(${dayWord}(?:(?:, and |, | and )${dayWord})*))(?: on the (\\d{1,2})(?:st|nd|rd|th)?)?(?= )`, 'i')
const months = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec']
const month = '(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)(?:uary|ruary|ch|il|e|y|ust|tember|ember|ober)?'
const monthDay = new RegExp(` (?:by |on |due )?${month} (\\d{1,2})(?:st|nd|rd|th)?(?= )`, 'i')
const dayMonth = new RegExp(` (?:by |on |due )?(?:the )?(\\d{1,2})(?:st|nd|rd|th)? (?:of )?${month}(?= )`, 'i')

/**
 * Reads what a person types into the add box: "Call mum tomorrow 5pm !2 30m #work".
 * Only words it is sure about are taken out; the rest is the title. now is HH:MM.
 * It has a twin in internal/domain/capture.go; the tests hold both to the same answers.
 */
export function capture(text: string, today: string, now?: string): Captured {
  const out: Captured = { title: '' }
  let t = ` ${text.trim().replace(/\s+/g, ' ')} `
  const take = (re: RegExp, fn: (m: RegExpMatchArray) => boolean | void) => {
    const m = t.match(re)
    if (m && fn(m) !== false) t = t.replace(m[0], ' ').replace(/\s+/g, ' ')
  }
  take(/^ (?:please )?remind me (?:to |about )?/i, () => {})
  take(/ !([123])(?= )/, (m) => { out.priority = +m[1] })
  take(/ #([\p{L}\d_-]+)(?= )/u, (m) => { out.within = m[1].toLowerCase().replace(/_/g, ' ') })
  take(every, (m) => {
    const unit = (m[2] ?? '').toLowerCase(), nth = +(m[4] ?? 0)
    if (m[4] && (unit !== 'month' || nth < 1 || nth > 31)) return false
    const n = m[1] ? +m[1] || 2 : 1
    const by = unit === 'weekday' ? DAYS.slice(0, 5) : unit ? [] : DAYS.filter((d) => m[3].match(new RegExp(`\\b${d}`, 'i')))
    const freq = unit === 'day' ? 'DAILY' : unit === 'month' ? 'MONTHLY' : unit === 'year' ? 'YEARLY' : 'WEEKLY'
    out.repeat = `FREQ=${freq}` + (n > 1 ? `;INTERVAL=${n}` : '') + (by.length ? `;BYDAY=${by.join(',')}` : '') + (nth ? `;BYMONTHDAY=${nth}` : '')
  })
  if (now) take(/ in (\d{1,3}) ?(minutes|minute|mins|min|m|hours|hour|hrs|hr|h)(?= )/i, (m) => {
    const n = +m[1] * (m[2][0].toLowerCase() === 'h' ? 60 : 1) + mins(now)
    out.due_on = addDays(today, Math.floor(n / 1440))
    out.due_time = hhmm(n % 1440)
    if (n < 1440) out.focus_on = today
  })
  take(/ (\d+(?:\.\d)?)(h|hr|m|min)(?= )/i, (m) => { out.estimate_minutes = Math.round(+m[1] * (m[2][0].toLowerCase() === 'h' ? 60 : 1)) })
  if (!out.due_on) take(/ (?:by |on |due )?(today|tonight|tomorrow|tmr)(?= )/i, (m) => {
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
  if (!out.due_on) take(/ (?:by |on |due )?(\d{4}-\d{2}-\d{2})(?= )/i, (m) => { if (isNaN(Date.parse(m[1] + 'T00:00Z'))) return false; out.due_on = m[1] })
  const onDate = (name: string, d: string) => {
    const at = (y: number) => `${y}-${String(months.indexOf(name.slice(0, 3).toLowerCase()) + 1).padStart(2, '0')}-${d.padStart(2, '0')}`
    const year = +today.slice(0, 4)
    const want = at(year) < today ? at(year + 1) : at(year)
    const real = new Date(want + 'T00:00Z')
    if (isNaN(+real) || real.toISOString().slice(0, 10) !== want) return false
    out.due_on = want
  }
  if (!out.due_on) take(monthDay, (m) => onDate(m[1], m[2]))
  if (!out.due_on) take(dayMonth, (m) => onDate(m[2], m[1]))
  if (!out.due_on) take(/ in (\d{1,3}) (day|week)s?(?= )/i, (m) => { out.due_on = addDays(today, +m[1] * (m[2].toLowerCase() === 'week' ? 7 : 1)) })
  let timed = !!out.due_time && out.due_time !== '20:00'
  if (!timed) take(/ (?:at )?(\d{1,2})(?::(\d{2}))? ?(am|pm)(?= )/i, (m) => {
    const h = (+m[1] % 12) + (m[3].toLowerCase() === 'pm' ? 12 : 0)
    if (+m[1] > 12 || +(m[2] ?? 0) > 59) return false
    out.due_time = hhmm(h * 60 + +(m[2] ?? 0))
    timed = true
  })
  if (!timed) take(/ (?:at )?([01]?\d|2[0-3]):([0-5]\d)(?= )/, (m) => { out.due_time = hhmm(+m[1] * 60 + +m[2]); timed = true })
  // "at 2" is the afternoon and "at 9" the morning, as people mean it.
  if (!timed) take(/ at (\d{1,2}) $/i, (m) => {
    const h = +m[1]
    if (h < 1 || h > 23) return false
    out.due_time = hhmm((h < 7 ? h + 12 : h) * 60)
  })
  if (out.repeat && !out.due_on) {
    const late = out.repeat.startsWith('FREQ=DAILY') && out.due_time && now && out.due_time <= now
    out.due_on = firstRepeat(out.repeat, late ? addDays(today, 1) : today)
  }
  if (out.due_time && !out.due_on) out.due_on = out.focus_on = today
  out.title = t.trim()
  return out
}
