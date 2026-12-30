import { addDays, clock, dow, monthDay, weekday } from './lib'

// Repeat rules and reminders as the server stores them, and in words.

export const DAYS = ['MO', 'TU', 'WE', 'TH', 'FR', 'SA', 'SU']
export const DAY_NAMES: Record<string, string> = { MO: 'Monday', TU: 'Tuesday', WE: 'Wednesday', TH: 'Thursday', FR: 'Friday', SA: 'Saturday', SU: 'Sunday' }
export const dayCode = (date: string) => DAYS[(dow(date) + 6) % 7]

export const parts = (rule: string): Record<string, string> => Object.fromEntries(rule.split(';').map((p) => p.split('=')))

/** The first date on or after from that a rule names. A rule that names no day starts on from. */
export function firstRepeat(rule: string, from: string): string {
  const p = parts(rule)
  for (let i = 0, d = from; i < 366; i++, d = addDays(d, 1)) {
    if (p.BYDAY && !p.BYDAY.split(',').includes(dayCode(d))) continue
    if (p.BYMONTHDAY && +d.slice(8) !== Math.min(+p.BYMONTHDAY, daysIn(d))) continue
    if (p.BYMONTH && +d.slice(5, 7) !== +p.BYMONTH) continue
    return d
  }
  return from
}
const daysIn = (d: string) => new Date(Date.UTC(+d.slice(0, 4), +d.slice(5, 7), 0)).getUTCDate()

const nth = (n: number) => n + (n % 100 > 10 && n % 100 < 14 ? 'th' : ['th', 'st', 'nd', 'rd'][n % 10] ?? 'th')
const list = (w: string[]) => (w.length < 2 ? w.join('') : `${w.slice(0, -1).join(', ')} and ${w.at(-1)}`)

/** "every Friday", "every 2 weeks on Monday". due fills in what the rule leaves to it. */
export function sayRepeat(rule: string, due?: string | null): string {
  if (!rule) return ''
  const p = parts(rule), n = +(p.INTERVAL ?? 1)
  const every = (unit: string) => (n > 1 ? `every ${n} ${unit}s` : `every ${unit}`)
  switch (p.FREQ) {
    case 'DAILY': return every('day')
    case 'WEEKLY': {
      const by = p.BYDAY ?? (due ? dayCode(due) : '')
      if (by === 'MO,TU,WE,TH,FR' && n === 1) return 'every weekday'
      const days = list(by.split(',').filter(Boolean).map((d) => DAY_NAMES[d] ?? d))
      return n > 1 ? every('week') + (days && ` on ${days}`) : days ? `every ${days}` : 'every week'
    }
    case 'MONTHLY': { const d = +(p.BYMONTHDAY ?? (due ? due.slice(8) : 0)); return every('month') + (d ? ` on the ${nth(d)}` : '') }
    case 'YEARLY': return every('year') + (due ? ` on ${monthDay(due)}` : '')
  }
  return 'on a custom rule'
}

/** A reminder rule in words: "30 min before", "that day at 9:00am". */
export function sayReminder(rule: string): string {
  let m = rule.match(/^m:(\d+)$/)
  if (m) {
    const n = +m[1]
    if (!n) return 'At the time'
    if (n % 1440 === 0) return n === 1440 ? '1 day before' : `${n / 1440} days before`
    return n % 60 === 0 ? (n === 60 ? '1 hour before' : `${n / 60} hours before`) : `${n} min before`
  }
  m = rule.match(/^d:(\d+):(\d\d:\d\d)$/)
  if (m) return `${+m[1] === 0 ? 'That day' : +m[1] === 1 ? 'The day before' : `${m[1]} days before`} at ${clock(m[2])}`
  m = rule.match(/^at:(\d{4}-\d\d-\d\d)T(\d\d:\d\d)$/)
  return m ? `${weekday(m[1]).slice(0, 3)}, ${monthDay(m[1])} at ${clock(m[2])}` : rule
}
