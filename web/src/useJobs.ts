// Asking the server how the downloads are doing: at once, again on the
// addon's event, and on a timer while something is going on.
import { useEvents } from '@antresol/addon-sdk'
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { errorText, EVENTS, getJobs, refused } from './api'
import type { JobList } from './types'
import { useAllowed } from './useAllowed'

/** How often the badge asks while something downloads, in ms. */
const BADGE_EVERY = 15_000

/**
 * Runs `load` one call at a time: asked for while one is out, it runs once
 * more after it. (A download tells of itself faster than a slow connection
 * answers: aborting each request for the next would leave no answer at all.)
 * Leaving aborts the one that is out.
 */
export function useSingleFlight(load: (signal: AbortSignal) => Promise<void>): () => void {
  const latest = useRef(load)
  useLayoutEffect(() => {
    latest.current = load
  })
  const flight = useRef<{ abort: AbortController; again: boolean }>(null)
  useEffect(
    () => () => {
      flight.current?.abort.abort()
      flight.current = null
    },
    [],
  )
  return useCallback(() => {
    if (flight.current) {
      flight.current.again = true
      return
    }
    const own = { abort: new AbortController(), again: false }
    flight.current = own
    void (async () => {
      try {
        do {
          own.again = false
          await latest.current(own.abort.signal)
        } while (own.again && !own.abort.signal.aborted)
      } finally {
        if (flight.current === own) flight.current = null
      }
    })()
  }, [])
}

/** Calls `run` every `ms` while `on`. */
export function useEvery(run: () => void, ms: number, on: boolean) {
  useEffect(() => {
    if (!on) return
    const timer = setInterval(run, ms)
    return () => clearInterval(timer)
  }, [run, ms, on])
}

/**
 * The downloads the profile sees; `every`: how often to ask, in ms, while one
 * is active; nothing is asked unless `on`. A refusal empties the list, any
 * other failure leaves it as it was.
 */
export function useJobs(every: number, on = true) {
  const [state, setState] = useState<{ list?: JobList; error?: string }>({})
  const refresh = useSingleFlight(async (signal) => {
    if (!on) return
    try {
      const list = await getJobs(signal)
      if (!signal.aborted) setState({ list })
    } catch (e) {
      if (!signal.aborted) setState((was) => ({ list: refused(e) ? undefined : was.list, error: errorText(e) }))
    }
  })
  useEffect(refresh, [refresh, on])
  useEvents(refresh, EVENTS)
  useEvery(refresh, every, on && (state.list?.active ?? 0) > 0)
  return { ...state, refresh }
}

/**
 * The badge beside the navigation (navBadges): the downloads that are active,
 * 0 for a profile the addon is not for.
 */
export function useActiveCount(): number {
  const allowed = useAllowed() === true
  const { list } = useJobs(BADGE_EVERY, allowed)
  return (allowed && list?.active) || 0
}
