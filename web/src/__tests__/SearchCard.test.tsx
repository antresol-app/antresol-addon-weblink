// The card «Поиск» shows for a pasted link (searchBlocks).
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { SearchCard } from '../SearchCard'
import { strings } from '../strings'
import { fire, later, registerAddon, serve, signIn } from '../test/sdk'
import type { Job, Video } from '../types'

const ID = 'abcdefghijk'
const LINK = `https://youtu.be/${ID}`
const lookupOf = (q: string) => `GET lookup?q=${encodeURIComponent(q)}`
const LOOKUP = lookupOf(LINK)
const JOB = `GET jobs/${ID}`
const EVENT = 'addon.weblink.progress'
const ALLOWED = { allowed: true }

const quality = (height: number, detail: string, chosen = false) => ({
  ref: `q:${ID}:${height}`,
  height,
  label: `${height}p`,
  detail,
  sizeBytes: 1,
  transcode: height > 1080,
  default: chosen,
})
const QUALITIES = [quality(2160, '≈ 1,4 ГБ · сервер может перекодировать при просмотре'), quality(1080, '≈ 300 МБ', true), quality(720, '≈ 150 МБ')]

const video = (over: Partial<Video> = {}): Video => ({
  id: ID,
  title: 'Большой ролик',
  channel: 'Канал',
  durationSec: 212,
  poster: '/api/images/p1',
  qualities: QUALITIES,
  ...over,
})
const job = (over: Partial<Job> = {}): Job => ({
  id: ID,
  title: 'Большой ролик',
  channel: 'Канал',
  durationSec: 212,
  height: 1080,
  state: 'downloading',
  fraction: 0.42,
  text: 'Скачано 42%',
  canCancel: true,
  canRetry: false,
  canRemove: false,
  createdAt: '2026-01-01T10:00:00Z',
  ...over,
})
const failed = (over: Partial<Job> = {}) =>
  job({ state: 'error', fraction: 0, text: undefined, error: 'Мало места на диске', errorCode: 'no_space', canCancel: false, canRetry: true, canRemove: true, ...over })

const card = (q: string) => (
  <MemoryRouter>
    <SearchCard q={q} />
  </MemoryRouter>
)
const button = (name: string | RegExp) => screen.getByRole('button', { name })
const noButton = (name: string | RegExp) => expect(screen.queryByRole('button', { name })).toBeNull()
// whatever is already on its way arrives
const settle = () => act(() => new Promise<void>((done) => setTimeout(done, 20)))
const tick = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))

beforeEach(() => {
  registerAddon('weblink', { strings })
  signIn()
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('SearchCard', () => {
  it('draws nothing and asks nothing for a plain search', async () => {
    const s = serve({})
    const { container } = render(card('interstellar'))
    await settle()
    expect(container.innerHTML).toBe('')
    expect(s.calls).toEqual([])
  })

  it('draws nothing for a profile the addon refuses, and looks nothing up', async () => {
    const s = serve({ 'GET me': [403, { error: 'Недоступно в детском профиле', code: 'forbidden.kid' }] })
    const { container } = render(card(LINK))
    await settle()
    expect(container.innerHTML).toBe('')
    expect(s.calls.map((c) => c.path)).toEqual(['me'])
  })

  it('draws nothing when the link names no video', async () => {
    const answer = later()
    serve({ 'GET me': ALLOWED, [LOOKUP]: () => answer.reply })
    const { container } = render(card(LINK))
    expect(await screen.findByText('Смотрим ролик…')).toBeTruthy()
    answer.answer({ video: null })
    await waitFor(() => expect(container.innerHTML).toBe(''))
  })

  it('shows the video with its qualities, the default chosen, and downloads the chosen one', async () => {
    const answer = later()
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: () => answer.reply, 'POST download': { job: job(), message: 'Загрузка началась' }, [JOB]: { job: job() } })
    render(card(LINK))
    expect(await screen.findByText('Смотрим ролик…')).toBeTruthy()
    expect(screen.getByTestId('spinner')).toBeTruthy()
    answer.answer({ video: video() })
    expect(await screen.findByRole('heading', { name: 'Большой ролик' })).toBeTruthy()
    expect(screen.queryByTestId('spinner')).toBeNull()
    expect(screen.getByText('Канал · 3:32')).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'Качество' })).toBeTruthy()
    const rows = screen.getAllByRole('button').filter((b) => b.hasAttribute('aria-pressed'))
    expect(rows.map((r) => r.getAttribute('aria-pressed'))).toEqual(['false', 'true', 'false'])
    expect(rows[1]!.textContent).toBe('1080p≈ 300 МБ')
    expect(rows[0]!.textContent).toContain('сервер может перекодировать при просмотре')
    fireEvent.click(button(/720p/))
    expect(button(/720p/).getAttribute('aria-pressed')).toBe('true')
    expect(button(/1080p/).getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(button('Скачать'))
    expect(await screen.findByRole('progressbar')).toBeTruthy()
    expect(s.made('POST download').map((c) => c.body)).toEqual([{ ref: `q:${ID}:720` }])
    expect(screen.getByText('Скачано 42%')).toBeTruthy()
    noButton('Скачать')
    noButton(/720p/)
  })

  it('chooses the first quality when none is marked', async () => {
    serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [quality(480, ''), quality(360, '')] }) } })
    render(card(LINK))
    expect((await screen.findByRole('button', { name: /480p/ })).getAttribute('aria-pressed')).toBe('true')
  })

  it('offers to cancel a running download only to who may', async () => {
    serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], job: job({ canCancel: false }) }) }, [JOB]: { job: job({ canCancel: false }) } })
    render(card(LINK))
    const bar = await screen.findByRole('progressbar', { name: 'Большой ролик' })
    expect(bar.getAttribute('aria-valuenow')).toBe('42')
    expect(screen.getByText('Скачано 42%')).toBeTruthy()
    noButton('Отменить')
    noButton('Скачать')
  })

  it('cancels, and looks the video up again for its qualities', async () => {
    const s = serve({
      'GET me': ALLOWED,
      [LOOKUP]: { video: video({ qualities: [], job: job() }) },
      [JOB]: { job: job() },
      [`DELETE jobs/${ID}`]: () => {
        s.routes[LOOKUP] = { video: video() }
        s.routes[JOB] = { job: null }
        return { done: 'Загрузка отменена' }
      },
    })
    render(card(LINK))
    fireEvent.click(await screen.findByRole('button', { name: 'Отменить' }))
    expect(await screen.findByRole('button', { name: 'Скачать' })).toBeTruthy()
    expect(screen.queryByRole('progressbar')).toBeNull()
    expect(s.made(`DELETE jobs/${ID}`)).toHaveLength(1)
    expect(s.made(LOOKUP)).toHaveLength(2)
  })

  it('asks about the job on an event and every 5 s, until it is in the library', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], job: job() }) }, [JOB]: { job: job({ fraction: 0.5, text: 'Скачано 50%' }) } })
    render(card(LINK))
    await screen.findByText('Скачано 42%')
    expect(s.made(JOB)).toHaveLength(0)
    act(() => fire(EVENT))
    expect(await screen.findByText('Скачано 50%')).toBeTruthy()
    expect(s.made(JOB)).toHaveLength(1)
    s.routes[JOB] = { job: job({ fraction: 0.6, text: 'Скачано 60%' }) }
    await tick(5000)
    expect(await screen.findByText('Скачано 60%')).toBeTruthy()
    expect(s.made(JOB)).toHaveLength(2)
    s.routes[JOB] = { job: job({ state: 'done', fraction: 1, text: 'Готово', libraryItemId: 7, canCancel: false }), libraryItemId: 7 }
    await tick(5000)
    expect(await screen.findByText('Уже в медиатеке')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Открыть' }).getAttribute('href')).toBe('/item/7')
    expect(screen.queryByRole('progressbar')).toBeNull()
    noButton('Скачать')
    await tick(20000)
    expect(s.made(JOB)).toHaveLength(3)
    expect(s.made(LOOKUP)).toHaveLength(1)
  })

  it('sends a video the library has to its page', async () => {
    serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], libraryItemId: 12 }) } })
    render(card(LINK))
    expect(await screen.findByText('Уже в медиатеке')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Открыть' }).getAttribute('href')).toBe('/item/12')
    expect(screen.queryAllByRole('button')).toEqual([])
  })

  it('says why a download failed, retries it, and still offers the qualities', async () => {
    const queued = job({ state: 'queued', fraction: 0, text: 'В очереди' })
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ job: failed() }) }, [`POST jobs/${ID}/retry`]: { job: queued }, [JOB]: { job: queued } })
    render(card(LINK))
    expect(await screen.findByText('Мало места на диске')).toBeTruthy()
    expect(button('Скачать')).toBeTruthy()
    expect(button(/1080p/)).toBeTruthy()
    fireEvent.click(button('Повторить'))
    expect(await screen.findByText('В очереди')).toBeTruthy()
    expect(screen.getByRole('progressbar')).toBeTruthy()
    expect(screen.queryByText('Мало места на диске')).toBeNull()
    expect(s.made(`POST jobs/${ID}/retry`)).toHaveLength(1)
  })

  it('offers no retry to who may not', async () => {
    serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ job: failed({ canRetry: false }) }) } })
    render(card(LINK))
    await screen.findByText('Мало места на диске')
    noButton('Повторить')
    expect(button('Скачать')).toBeTruthy()
  })

  it('looks the video up once more when a followed download fails without qualities', async () => {
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], job: job() }) }, [JOB]: { job: failed() } })
    render(card(LINK))
    await screen.findByText('Скачано 42%')
    // the second lookup has no qualities either (the site did not answer): that is the end of it
    s.routes[LOOKUP] = { video: video({ qualities: [], job: failed() }) }
    act(() => fire(EVENT))
    expect(await screen.findByText('Мало места на диске')).toBeTruthy()
    await waitFor(() => expect(s.made(LOOKUP)).toHaveLength(2))
    await settle()
    expect(s.made(LOOKUP)).toHaveLength(2)
    expect(button('Повторить')).toBeTruthy()
  })

  it('looks the video up again when a failed download leaves the list and there are no qualities', async () => {
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], job: failed() }) }, [JOB]: { job: null } })
    render(card(LINK))
    await screen.findByText('Мало места на диске')
    s.routes[LOOKUP] = { video: video() }
    act(() => fire(EVENT))
    expect(await screen.findByRole('button', { name: 'Скачать' })).toBeTruthy()
    expect(screen.queryByText('Мало места на диске')).toBeNull()
    expect(s.made(LOOKUP)).toHaveLength(2)
  })

  it('keeps a retry made while the video is looked up again', async () => {
    const late = later()
    const queued = job({ state: 'queued', fraction: 0, text: 'В очереди' })
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], job: job() }) }, [JOB]: { job: failed() }, [`POST jobs/${ID}/retry`]: { job: queued } })
    render(card(LINK))
    await screen.findByText('Скачано 42%')
    s.routes[LOOKUP] = () => late.reply
    act(() => fire(EVENT))
    await screen.findByText('Мало места на диске')
    await waitFor(() => expect(s.made(LOOKUP)).toHaveLength(2))
    s.routes[JOB] = { job: queued }
    fireEvent.click(button('Повторить'))
    await screen.findByText('В очереди')
    // the server read the download before the retry, and answers after it
    late.answer({ video: video({ job: failed() }) })
    await settle()
    expect(screen.getByText('В очереди')).toBeTruthy()
    expect(screen.getByRole('progressbar')).toBeTruthy()
    expect(screen.queryByText('Мало места на диске')).toBeNull()
    // its qualities were taken: they are there when this download fails too
    s.routes[JOB] = { job: failed() }
    act(() => fire(EVENT))
    expect(await screen.findByRole('button', { name: 'Скачать' })).toBeTruthy()
    expect(button(/1080p/).getAttribute('aria-pressed')).toBe('true')
    expect(s.made(LOOKUP)).toHaveLength(2)
  })

  it('takes the library item a second lookup tells of', async () => {
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], job: job() }) }, [JOB]: { job: null } })
    render(card(LINK))
    await screen.findByText('Скачано 42%')
    s.routes[LOOKUP] = { video: video({ qualities: [], libraryItemId: 9 }) }
    act(() => fire(EVENT))
    expect((await screen.findByRole('link', { name: 'Открыть' })).getAttribute('href')).toBe('/item/9')
  })

  it('says why the second lookup failed, keeps the card, and asks again', async () => {
    const s = serve({
      'GET me': ALLOWED,
      [LOOKUP]: { video: video({ qualities: [], job: job() }) },
      [JOB]: { job: null },
      [`DELETE jobs/${ID}`]: () => {
        s.routes[LOOKUP] = [502, { error: 'Поиск видео занимает слишком долго' }]
        return { done: 'Загрузка отменена' }
      },
    })
    render(card(LINK))
    fireEvent.click(await screen.findByRole('button', { name: 'Отменить' }))
    expect((await screen.findByRole('alert')).textContent).toContain('слишком долго')
    expect(screen.getByRole('heading', { name: 'Большой ролик' })).toBeTruthy()
    s.routes[LOOKUP] = { video: video() }
    fireEvent.click(button('Повторить'))
    expect(await screen.findByRole('button', { name: 'Скачать' })).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(s.made(LOOKUP)).toHaveLength(3)
  })

  it('draws nothing when the lookup is refused', async () => {
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: [403, { error: 'Недоступно для профиля с ограничением по возрасту', code: 'forbidden.limit' }] })
    const { container } = render(card(LINK))
    await waitFor(() => expect(s.made(LOOKUP)).toHaveLength(1))
    await settle()
    expect(container.innerHTML).toBe('')
  })

  it('goes away when a second lookup is refused', async () => {
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ qualities: [], job: job() }) }, [JOB]: { job: null } })
    const { container } = render(card(LINK))
    await screen.findByText('Скачано 42%')
    s.routes[LOOKUP] = [403, { error: 'Недоступно', code: 'forbidden.limit' }]
    act(() => fire(EVENT))
    await waitFor(() => expect(container.innerHTML).toBe(''))
  })

  it('drops an answer asked for before a retry', async () => {
    const old = later()
    const queued = job({ state: 'queued', fraction: 0, text: 'В очереди' })
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video({ job: failed() }) }, [`POST jobs/${ID}/retry`]: { job: queued }, [JOB]: () => old.reply })
    render(card(LINK))
    await screen.findByText('Мало места на диске')
    act(() => fire(EVENT))
    await waitFor(() => expect(s.made(JOB)).toHaveLength(1))
    fireEvent.click(button('Повторить'))
    await screen.findByText('В очереди')
    s.routes[JOB] = { job: queued }
    old.answer({ job: failed() })
    await settle()
    expect(screen.getByText('В очереди')).toBeTruthy()
    expect(screen.queryByText('Мало места на диске')).toBeNull()
  })

  it('says why a download could not start, and stays', async () => {
    serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video() }, 'POST download': [502, { error: 'Мало ли что' }] })
    render(card(LINK))
    fireEvent.click(await screen.findByRole('button', { name: 'Скачать' }))
    expect((await screen.findByRole('alert')).textContent).toContain('Мало ли что')
    expect((button('Скачать') as HTMLButtonElement).disabled).toBe(false)
  })

  it('sends one download for a double press', async () => {
    const answer = later()
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: { video: video() }, 'POST download': () => answer.reply })
    render(card(LINK))
    fireEvent.click(await screen.findByRole('button', { name: 'Скачать' }))
    fireEvent.click(button('Скачать'))
    answer.answer({ libraryItemId: 3, message: 'Уже в медиатеке' })
    expect(await screen.findByRole('link', { name: 'Открыть' })).toBeTruthy()
    expect(s.made('POST download')).toHaveLength(1)
  })

  it('shows why the lookup failed and tries again', async () => {
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: [503, { error: 'Сайт просит проверку «не робот». Попробуйте позже', code: 'bot_check' }] })
    render(card(LINK))
    expect((await screen.findByRole('alert')).textContent).toContain('не робот')
    s.routes[LOOKUP] = { video: video() }
    fireEvent.click(button('Повторить'))
    expect(await screen.findByRole('heading', { name: 'Большой ролик' })).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(s.made(LOOKUP)).toHaveLength(2)
  })

  it('stops the old lookup for a new query and ignores its late answer', async () => {
    const next = `https://youtu.be/ZYXWVUTSRQP`
    const first = later()
    const second = later()
    const s = serve({ 'GET me': ALLOWED, [LOOKUP]: () => first.reply, [lookupOf(next)]: () => second.reply })
    const view = render(card(LINK))
    await waitFor(() => expect(s.made(LOOKUP)).toHaveLength(1))
    view.rerender(card(next))
    await waitFor(() => expect(s.made(lookupOf(next))).toHaveLength(1))
    expect(s.made(LOOKUP)[0]!.signal!.aborted).toBe(true)
    second.answer({ video: video({ id: 'ZYXWVUTSRQP', title: 'Второй' }) })
    expect(await screen.findByRole('heading', { name: 'Второй' })).toBeTruthy()
    first.answer({ video: video({ title: 'Первый' }) })
    await settle()
    expect(screen.queryByText('Первый')).toBeNull()
    expect(screen.getByText('Второй')).toBeTruthy()
    expect(s.made('GET me')).toHaveLength(1)
  })

  it('asks again who may use it after a failure that was no answer', async () => {
    const s = serve({ 'GET me': [502, { error: 'нет связи' }], [LOOKUP]: { video: video() } })
    const first = render(card(LINK))
    await settle()
    expect(first.container.innerHTML).toBe('')
    first.unmount()
    s.routes['GET me'] = ALLOWED
    render(card(LINK))
    expect(await screen.findByRole('heading', { name: 'Большой ролик' })).toBeTruthy()
    expect(s.made('GET me')).toHaveLength(2)
  })
})
