import { readFileSync } from 'node:fs'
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
  const f = JSON.parse(readFileSync('../internal/domain/testdata/capture.json', 'utf8'))
  test.each(f.cases as [string, object][])('%s', (text, want) => expect(capture(text, f.today, f.now)).toEqual(want))
})
