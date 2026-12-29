// The addon's page «Загрузки по ссылке».
import { readFileSync } from 'node:fs'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Downloads } from '../Downloads'
import { strings } from '../strings'
import { fire, registerAddon, serve, signIn } from '../test/sdk'
import type { Job } from '../types'

const ALLOWED = { allowed: true }
const job = (id: string, title: string, over: Partial<Job> = {}): Job => ({
  id,
  title,
  channel: 'Канал',
  durationSec: 3723,
  height: 1080,
  state: 'downloading',
  fraction: 0.1,
  text: 'Скачано 10%',
  canCancel: true,
  canRetry: false,
  canRemove: false,
  createdAt: '2026-01-01T10:00:00Z',
  ...over,
})
const running = job('aaaaaaaaaaa', 'Идёт')
const queued = job('bbbbbbbbbbb', 'Ждёт', { state: 'queued', text: 'В очереди', canCancel: false })
const importing = job('ccccccccccc', 'Добавляется', { state: 'importing', text: 'Добавляем в медиатеку', canCancel: false })
const broken = job('ddddddddddd', 'Сломалось', {
  state: 'error',
  text: undefined,
  error: 'Мало места на диске',
  canCancel: false,
  canRetry: true,
  canRemove: true,
})
const ready = job('eeeeeeeeeee', 'Скачано целиком', { state: 'done', text: 'Готово', libraryItemId: 5, canCancel: false, canRemove: true })
const list = (...jobs: Job[]) => ({ jobs, active: jobs.filter((j) => j.state !== 'done' && j.state !== 'error').length })

const page = () =>
  render(
    <MemoryRouter initialEntries={['/addons/weblink/downloads']}>
      <Routes>
        <Route path="/" element={<p>главная</p>} />
        <Route path="/addons/weblink/downloads" element={<Downloads />} />
      </Routes>
    </MemoryRouter>,
  )
const row = (title: string) => within(screen.getByText(title).closest('li')!)
const group = (title: string) => within(screen.getByRole('heading', { name: title, level: 3 }).closest('section')!)
const settle = () => act(() => new Promise<void>((done) => setTimeout(done, 20)))

beforeEach(() => {
  registerAddon('weblink', { strings })
  signIn()
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('Downloads', () => {
  it('sends a profile the addon refuses home, and asks for no list', async () => {
    const s = serve({ 'GET me': [403, { error: 'Недоступно' }] })
    page()
    expect(await screen.findByText('главная')).toBeTruthy()
    expect(s.calls.map((c) => c.path)).toEqual(['me'])
  })

  it('says so when there is nothing', async () => {
    serve({ 'GET me': ALLOWED, 'GET jobs': list() })
    page()
    expect(await screen.findByRole('heading', { name: 'Загрузок пока нет' })).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'Загрузки по ссылке', level: 1 })).toBeTruthy()
    expect(screen.getByText('Вставьте ссылку в «Поиск»')).toBeTruthy()
    expect(screen.queryByRole('heading', { level: 3 })).toBeNull()
  })

  // as the downloads pages beside it: a card with the page's glyph
  it('shows the empty page as a card with the download glyph', async () => {
    serve({ 'GET me': ALLOWED, 'GET jobs': list() })
    page()
    const card = (await screen.findByRole('heading', { name: 'Загрузок пока нет' })).parentElement!
    expect(card.className).toBe('empty')
    expect(card.querySelector('svg[data-icon="download"]')).toBeTruthy()
    const css = readFileSync('src/Downloads.module.css', 'utf8')
    expect(css).toMatch(/\.empty \{[^}]*border: 1px solid var\(--glass-border\)/)
  })

  // as the pages beside it: a title on a desktop, the large title on a phone
  it('has the page title of its sibling pages', () => {
    const css = readFileSync('src/Downloads.module.css', 'utf8')
    const [desktop = '', phone = ''] = css.split('@media (max-width: 699px)')
    expect(desktop).toMatch(/\.title \{[^}]*font: var\(--t-title-1\);\s*letter-spacing: var\(--track-display\);/)
    expect(phone).toMatch(/\.title \{\s*font: var\(--t-large-title\);\s*letter-spacing: var\(--track-tight\);/)
  })

  it('groups what runs, what failed and what is done', async () => {
    serve({ 'GET me': ALLOWED, 'GET jobs': list(ready, broken, importing, queued, running) })
    page()
    await screen.findByText('Идёт')
    expect(screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Сейчас', 'Не получилось', 'Готово'])
    expect(group('Сейчас').getAllByRole('listitem')).toHaveLength(3)
    expect(group('Не получилось').getByText('Сломалось')).toBeTruthy()
    expect(group('Готово').getByText('Скачано целиком')).toBeTruthy()
    expect(row('Идёт').getByText('Канал · 1:02:03')).toBeTruthy()
    expect(row('Идёт').getByRole('status').textContent).toBe('Скачано 10%')
    expect(row('Сломалось').getByRole('status').textContent).toBe('Мало места на диске')
    // each row has what its job allows, and no more
    expect(row('Идёт').getAllByRole('button').map((b) => b.textContent)).toEqual(['Отменить'])
    expect(row('Ждёт').queryByRole('button')).toBeNull()
    expect(row('Сломалось').getAllByRole('button').map((b) => b.textContent)).toEqual(['Повторить', 'Убрать из списка'])
    expect(row('Скачано целиком').getByRole('link', { name: 'Открыть' }).getAttribute('href')).toBe('/item/5')
    expect(row('Скачано целиком').getAllByRole('button').map((b) => b.textContent)).toEqual(['Убрать из списка'])
  })

  it('leaves an empty group out', async () => {
    serve({ 'GET me': ALLOWED, 'GET jobs': list(ready) })
    page()
    await screen.findByText('Скачано целиком')
    expect(screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Готово'])
  })

  it('shows an admin whose download it is', async () => {
    signIn({ isAdmin: true })
    serve({ 'GET me': ALLOWED, 'GET jobs': list({ ...running, owner: 'Маша' }) })
    page()
    expect(await screen.findByText('Канал · 1:02:03 · Маша')).toBeTruthy()
  })

  it('retries, cancels and removes, asking for the list anew', async () => {
    const s = serve({
      'GET me': ALLOWED,
      'GET jobs': list(ready, broken, running),
      'DELETE jobs/aaaaaaaaaaa': () => {
        s.routes['GET jobs'] = list(ready, broken)
        return { done: 'Загрузка отменена' }
      },
      'POST jobs/ddddddddddd/retry': () => {
        s.routes['GET jobs'] = list(ready, { ...queued, id: broken.id, title: broken.title })
        return { job: queued }
      },
      'DELETE jobs/eeeeeeeeeee': () => {
        s.routes['GET jobs'] = list()
        return { done: 'Убрано из списка' }
      },
    })
    page()
    await screen.findByText('Идёт')
    fireEvent.click(row('Идёт').getByRole('button', { name: 'Отменить' }))
    await waitFor(() => expect(screen.queryByText('Идёт')).toBeNull())
    fireEvent.click(row('Сломалось').getByRole('button', { name: 'Повторить' }))
    expect(await screen.findByRole('heading', { name: 'Сейчас' })).toBeTruthy()
    fireEvent.click(row('Скачано целиком').getByRole('button', { name: 'Убрать из списка' }))
    expect(await screen.findByRole('heading', { name: 'Загрузок пока нет' })).toBeTruthy()
    expect(s.calls.filter((c) => c.method !== 'GET').map((c) => `${c.method} ${c.path}`)).toEqual([
      'DELETE jobs/aaaaaaaaaaa',
      'POST jobs/ddddddddddd/retry',
      'DELETE jobs/eeeeeeeeeee',
    ])
  })

  it('says why an action failed', async () => {
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': list(running), 'DELETE jobs/aaaaaaaaaaa': [409, { error: 'Видео уже добавляется в медиатеку' }] })
    page()
    fireEvent.click(await screen.findByRole('button', { name: 'Отменить' }))
    expect((await screen.findByRole('alert')).textContent).toContain('Видео уже добавляется в медиатеку')
    await waitFor(() => expect(s.made('GET jobs')).toHaveLength(2))
    expect(screen.getByText('Идёт')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Отменить' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('asks for the list again on an event', async () => {
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': list(running) })
    page()
    await screen.findByText('Скачано 10%')
    s.routes['GET jobs'] = list({ ...running, text: 'Скачано 90%' })
    act(() => fire('addon.weblink.progress'))
    expect(await screen.findByText('Скачано 90%')).toBeTruthy()
  })

  it('shows why the list did not come and tries again', async () => {
    const s = serve({ 'GET me': ALLOWED, 'GET jobs': [502, { error: 'Расширение не отвечает' }] })
    page()
    expect((await screen.findByRole('alert')).textContent).toContain('Расширение не отвечает')
    await settle()
    expect(screen.queryByText('Загрузок пока нет')).toBeNull()
    s.routes['GET jobs'] = list(running)
    fireEvent.click(screen.getByRole('button', { name: 'Повторить' }))
    expect(await screen.findByText('Идёт')).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
  })
})
