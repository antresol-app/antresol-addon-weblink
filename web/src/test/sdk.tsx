// A stand-in for @antresol/addon-sdk in the tests (vitest.config.ts aliases
// it here): the names the bundle uses, addonApi over fetch and plain elements
// for `ui`. The tests also take from here what the app would do: sign a
// profile in, send an event, and answer the addon's requests.
import { useEffect, useLayoutEffect, useMemo, useRef, type ButtonHTMLAttributes, type HTMLAttributes, type ReactNode } from 'react'
import { Link, type LinkProps } from 'react-router'
import { vi } from 'vitest'

// --- registration and strings ---

type Strings = { ru: Record<string, string>; en: Record<string, string> }
export const registered = new Map<string, any>()
export const registerAddon = (id: string, contributions: { strings?: Strings; [slot: string]: unknown }) => void registered.set(id, contributions)

export function useAddonT(id: string) {
  return useMemo(
    () => (key: string, vars?: Record<string, string | number>) => {
      const text: string = registered.get(id)?.strings?.ru[key] ?? key
      return vars ? text.replace(/\{(\w+)\}/g, (m, name: string) => (name in vars ? String(vars[name]) : m)) : text
    },
    [id],
  )
}

// --- who is signed in ---

export type Person = { id: number; name: string; isAdmin: boolean; isKid: boolean; lang: 'ru' | 'en'; remote: boolean }
let person: Person | null = null
let people = 0
/** Signs a new profile in (an id nobody had, so nothing is remembered of it). */
export function signIn(over: Partial<Person> = {}): Person {
  person = { id: ++people, name: 'Tester', isAdmin: false, isKid: false, lang: 'ru', remote: false, ...over }
  return person
}
export const useUser = () => person

// --- events ---

type ServerEvent = { type: string; data: unknown }
const listeners = new Set<(e: ServerEvent) => void>()
export function useEvents(handler: (e: ServerEvent) => void, types?: readonly string[]) {
  const ref = useRef(handler)
  useLayoutEffect(() => {
    ref.current = handler
  })
  const key = types?.join(',') ?? ''
  useEffect(() => {
    const h = (e: ServerEvent) => {
      if (!key || key.split(',').includes(e.type)) ref.current(e)
    }
    listeners.add(h)
    return () => void listeners.delete(h)
  }, [key])
}
/** The app delivers an event. */
export const fire = (type: string, data: unknown = {}) => listeners.forEach((h) => h({ type, data }))

// --- the addon's API ---

export class ApiError extends Error {
  readonly status: number
  readonly code?: string
  constructor(status: number, message: string, code?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export function addonApi(id: string) {
  const call = async <T,>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> => {
    const res = await fetch(`/api/addons/${id}/x/${path}`, { method, signal, body: body === undefined ? undefined : JSON.stringify(body) })
    const data = await res.json()
    if (!res.ok) throw new ApiError(res.status, data.error, data.code)
    return data as T
  }
  return {
    get: <T,>(p: string, signal?: AbortSignal) => call<T>('GET', p, undefined, signal),
    post: <T,>(p: string, body?: unknown, signal?: AbortSignal) => call<T>('POST', p, body ?? {}, signal),
    del: <T,>(p: string, signal?: AbortSignal) => call<T>('DELETE', p, {}, signal),
  }
}

export type Call = { method: string; path: string; body: any; signal?: AbortSignal | null }
/** What a request is answered with: the JSON of a 200, or [status, JSON]; a promise answers later. */
type Reply = object | [number, object]
type Route = Reply | ((call: Call) => Reply | Promise<Reply>)

/**
 * Answers the addon's requests: `routes` by «METHOD path» (the path after x/,
 * with its query). Returns the requests made and the table, which a test may
 * change while it runs. An unknown request answers 404.
 */
export function serve(routes: Record<string, Route>) {
  const calls: Call[] = []
  const fetch = vi.fn(async (url: string, init: RequestInit = {}) => {
    const call: Call = {
      method: init.method ?? 'GET',
      path: url.replace('/api/addons/weblink/x/', ''),
      body: init.body ? JSON.parse(init.body as string) : undefined,
      signal: init.signal,
    }
    calls.push(call)
    const route = routes[`${call.method} ${call.path}`]
    const reply: Reply = route === undefined ? [404, { error: `no route ${call.method} ${call.path}` }] : await (typeof route === 'function' ? route(call) : route)
    const [status, body] = Array.isArray(reply) ? reply : [200, reply]
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetch)
  /** The requests of «METHOD path» so far. */
  const made = (route: string) => calls.filter((c) => `${c.method} ${c.path}` === route)
  return { calls, routes, made }
}

/** A reply the test gives when it likes. */
export function later() {
  let answer!: (reply: Reply) => void
  const reply = new Promise<Reply>((resolve) => (answer = resolve))
  return { reply, answer }
}

// --- the helpers and the design system ---

export function clock(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const ss = String(s % 60).padStart(2, '0')
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}

type ButtonLook = { variant?: string; size?: string; icon?: string; loading?: boolean }

export const ui = {
  Card: ({ as: Tag = 'div', padding: _, children, ...rest }: HTMLAttributes<HTMLElement> & { as?: 'div' | 'section'; padding?: string }) => (
    <Tag {...rest}>{children}</Tag>
  ),
  Artwork: ({ src, alt = '', fallback = null }: { src?: string | null; width: number; sizes?: string; alt?: string; fallback?: ReactNode; className?: string }) =>
    src ? <img src={src} alt={alt} /> : <>{fallback}</>,
  Button: ({ variant, size, icon, loading, children, disabled, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & ButtonLook) => (
    <button type="button" data-variant={variant ?? 'primary'} disabled={disabled || loading} aria-busy={loading || undefined} {...rest}>
      {children}
    </button>
  ),
  ButtonLink: ({ variant, size, icon, children, ...rest }: LinkProps & ButtonLook) => <Link {...rest}>{children}</Link>,
  GroupedSection: ({ title, children }: { title?: ReactNode; children: ReactNode }) => (
    <section>
      {title && <h3>{title}</h3>}
      <ul>{children}</ul>
    </section>
  ),
  ListRow: ({ label, hint, status, leading, children }: { label: ReactNode; hint?: ReactNode; status?: ReactNode; leading?: ReactNode; children?: ReactNode; stack?: boolean; statusTone?: 'warning'; className?: string }) => (
    <li>
      {leading}
      <div>{label}</div>
      {hint && <p>{hint}</p>}
      {status && <p role="status">{status}</p>}
      {children}
    </li>
  ),
  ListSelectRow: ({ label, hint, selected, disabled, onSelect }: { label: ReactNode; hint?: ReactNode; selected?: boolean; disabled?: boolean; onSelect: () => void }) => (
    <li>
      <button type="button" aria-pressed={selected} disabled={disabled} onClick={onSelect}>
        <span>{label}</span>
        {hint && <span>{hint}</span>}
      </button>
    </li>
  ),
  ProgressBar: ({ value, label }: { value: number; label?: string; tone?: string; className?: string }) => (
    <div role="progressbar" aria-label={label} aria-valuenow={Math.floor(value * 100)} />
  ),
  Notice: ({ title, children, actions }: { tone?: string; title?: ReactNode; children?: ReactNode; actions?: ReactNode; className?: string }) => (
    <div role="alert">
      {title}
      <div>{children}</div>
      {actions}
    </div>
  ),
  EmptyState: ({ title, hint, actions }: { title: ReactNode; hint?: ReactNode; actions?: ReactNode }) => (
    <div>
      <h2>{title}</h2>
      {hint && <p>{hint}</p>}
      {actions}
    </div>
  ),
  Spinner: ({ label }: { label?: string; size?: string }) => <span data-testid="spinner" aria-label={label} />,
  Badge: ({ children }: { children: ReactNode; tone?: string; round?: boolean; size?: string }) => <span>{children}</span>,
}
