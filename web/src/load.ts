import { lazy, type ComponentType } from 'react'

const KEY = 'navi.reloaded'
const isStale = (e: unknown) => /dynamically imported module|importing a module|module script|Failed to fetch/i.test(String((e as Error)?.message ?? e))

/**
 * A part of the app fetched when first needed. After a new version is put up,
 * the file an open page asks for is gone; loading the page again gets the new
 * one. It is tried once, so a real outage ends in a message and not a loop.
 */
export function part<T extends ComponentType<any>>(get: () => Promise<{ default: T }>) {
  return lazy(() => get().then((m) => { sessionStorage.removeItem(KEY); return m }, (e) => {
    if (!isStale(e) || !navigator.onLine || Date.now() - +(sessionStorage.getItem(KEY) ?? 0) < 60_000) throw e
    sessionStorage.setItem(KEY, String(Date.now()))
    location.reload()
    return new Promise<never>(() => {})
  }))
}

export const explain = (e: Error) => (isStale(e) ? (navigator.onLine ? 'This part could not be loaded. Navi may have just been updated, and loading the page again gets the new version.' : 'This part has not been opened on this device before, so it needs a connection.') : e.message)
