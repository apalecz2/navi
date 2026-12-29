import { describe, expect, test } from 'vitest'
import { capture } from './capture'
import { addDays, dur, index, logicalDay, pathOf, toUTC, wall, weekOf, within } from './lib'
import type { Obj, State } from './types'

const tz = 'America/Toronto'

describe('dates', () => {
  test('cross a clock change both ways', () => {
    expect(wall('2026-03-08T06:59:00Z', tz)).toBe('2026-03-08T01:59')
    expect(wall('2026-03-08T07:00:00Z', tz)).toBe('2026-03-08T03:00')
    for (const w of ['2026-03-07T23:30', '2026-03-08T03:00', '2026-07-01T12:00', '2026-11-01T03:15']) expect(wall(toUTC(w, tz), tz)).toBe(w)
  })
  test('weeks start where the owner says', () => {
    expect(weekOf('2026-12-29', 1)).toBe('2026-12-28')
    expect(weekOf('2026-12-29', 0)).toBe('2026-12-27')
    expect(weekOf('2026-12-28', 1)).toBe('2026-12-28')
    expect(addDays('2026-12-31', 1)).toBe('2027-01-01')
  })
  test('after midnight still belongs to the evening before', () => {
    const s = { tz, settings: { day_start_hour: 4 } } as State
    expect(logicalDay('2026-12-29T06:00:00Z', s)).toBe('2026-12-28')
    expect(logicalDay('2026-12-29T09:30:00Z', s)).toBe('2026-12-29')
  })
  test('durations', () => expect([dur(5), dur(60), dur(95)]).toEqual(['5m', '1h', '1h 35m']))
})

test('tree', () => {
  const o = (id: string, parent_id: string | null) => ({ id, parent_id, type: 'area', title: id }) as Obj
  const ix = index([o('a', null), o('b', 'a'), o('c', 'b'), o('d', null)])
  expect(pathOf(ix, 'c').map((x) => x.id)).toEqual(['a', 'b', 'c'])
  expect([...within(ix, 'a')!]).toEqual(['a', 'b', 'c'])
  expect(within(ix, null)).toBeNull()
})

describe('capture', () => {
  const today = '2026-12-29' // a Tuesday
  test.each([
    ['Buy milk', { title: 'Buy milk' }],
    ['Call mum tomorrow 5pm !2', { title: 'Call mum', due_on: '2026-12-30', due_time: '17:00', priority: 2 }],
    ['Submit report by friday #work 90m', { title: 'Submit report', due_on: '2027-01-01', within: 'work', estimate_minutes: 90 }],
    ['Tidy desk today', { title: 'Tidy desk', due_on: today, focus_on: today }],
    ['Gym bag at 7:30', { title: 'Gym bag', due_on: today, focus_on: today, due_time: '07:30' }],
    ['Renew passport in 2 weeks', { title: 'Renew passport', due_on: '2027-01-12' }],
    ['Watch tuesday', { title: 'Watch', due_on: '2027-01-05' }],
    ['Read 1984', { title: 'Read 1984' }],
    ['Monitor the build', { title: 'Monitor the build' }],
    ['Meet Sunil', { title: 'Meet Sunil' }],
    ['File taxes 2027-04-30', { title: 'File taxes', due_on: '2027-04-30' }],
  ])('%s', (text, want) => expect(capture(text, today)).toEqual(want))
})
