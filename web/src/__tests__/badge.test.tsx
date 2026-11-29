// The count beside the navigation (navBadges).
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fire, serve, signIn } from '../test/sdk'
import { useActiveCount } from '../useJobs'

const ALLOWED = { allowed: true }
const jobs = (active: number) => ({ jobs: [], active })
const settle = () => act(() => new Promise<void>((done) => setTimeout(done, 20)))
const tick = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))

beforeEach(() => void signIn())
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('useActiveCount', () => {
  it('counts the active downloads', async () => {
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': jobs(3) })
    const { result } = renderHook(() => useActiveCount())
    await waitFor(() => expect(result.current).toBe(3))
    expect(s.calls.map((c) => c.path)).toEqual(['me', 'jobs'])
  })

  it('asks nothing more of a profile the addon refuses', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const s = serve({ 'GET me': [403, { error: 'Недоступно' }], 'GET jobs': jobs(3) })
    const { result } = renderHook(() => useActiveCount())
    await tick(1000)
    act(() => fire('addon.weblink.progress'))
    act(() => fire('addon.weblink.progress'))
    await tick(60000)
    expect(result.current).toBe(0)
    expect(s.calls.map((c) => c.path)).toEqual(['me'])
  })

  it('is 0, and stops asking on a timer, once the list is refused', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': jobs(2) })
    const { result } = renderHook(() => useActiveCount())
    await waitFor(() => expect(result.current).toBe(2))
    s.routes['GET jobs'] = [403, { error: 'Недоступно' }]
    await tick(15000)
    await waitFor(() => expect(result.current).toBe(0))
    await tick(60000)
    expect(s.made('GET jobs')).toHaveLength(2)
  })

  it('asks who may use it again on an event, when that failed', async () => {
    const s = serve({ 'GET me': [502, { error: 'нет связи' }], 'GET jobs': jobs(2) })
    const { result } = renderHook(() => useActiveCount())
    await settle()
    expect(s.calls.map((c) => c.path)).toEqual(['me'])
    s.routes['GET me'] = ALLOWED
    act(() => fire('addon.weblink.progress'))
    await waitFor(() => expect(result.current).toBe(2))
    expect(s.made('GET me')).toHaveLength(2)
  })

  it('asks again on the addon event, and only on it', async () => {
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': jobs(0) })
    const { result } = renderHook(() => useActiveCount())
    await settle()
    s.routes['GET jobs'] = jobs(2)
    act(() => fire('addon.other.progress'))
    await settle()
    expect(s.made('GET jobs')).toHaveLength(1)
    act(() => fire('addon.weblink.progress'))
    await waitFor(() => expect(result.current).toBe(2))
    expect(s.made('GET jobs')).toHaveLength(2)
  })

  it('asks every 15 s only while something is going on', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': jobs(1) })
    const { result } = renderHook(() => useActiveCount())
    await waitFor(() => expect(result.current).toBe(1))
    await tick(14000)
    expect(s.made('GET jobs')).toHaveLength(1)
    await tick(1500)
    expect(s.made('GET jobs')).toHaveLength(2)
    s.routes['GET jobs'] = jobs(0)
    await tick(15000)
    await waitFor(() => expect(result.current).toBe(0))
    expect(s.made('GET jobs')).toHaveLength(3)
    await tick(60000)
    expect(s.made('GET jobs')).toHaveLength(3)
  })

  it('keeps the count through a request that fails, and keeps asking', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': jobs(2) })
    const { result } = renderHook(() => useActiveCount())
    await waitFor(() => expect(result.current).toBe(2))
    s.routes['GET jobs'] = [502, { error: 'нет связи' }]
    await tick(15000)
    expect(s.made('GET jobs')).toHaveLength(2)
    expect(result.current).toBe(2)
    s.routes['GET jobs'] = jobs(1)
    await tick(15000)
    await waitFor(() => expect(result.current).toBe(1))
  })

  it('has one request out at a time, and asks once more for what came meanwhile', async () => {
    const waiting: ((reply: object) => void)[] = []
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': () => new Promise<object>((answer) => waiting.push(answer)) })
    const { result } = renderHook(() => useActiveCount())
    await waitFor(() => expect(waiting).toHaveLength(1))
    act(() => fire('addon.weblink.progress'))
    act(() => fire('addon.weblink.progress'))
    await settle()
    expect(s.made('GET jobs')).toHaveLength(1)
    waiting[0]!(jobs(1))
    await waitFor(() => expect(waiting).toHaveLength(2))
    waiting[1]!(jobs(4))
    await waitFor(() => expect(result.current).toBe(4))
    await settle()
    expect(s.made('GET jobs')).toHaveLength(2)
  })
})
