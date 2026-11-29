// What the bundle registers with the app.
import { describe, expect, it } from 'vitest'
import '../index'
import { SearchCard } from '../SearchCard'
import { registered, type Person } from '../test/sdk'
import { useActiveCount } from '../useJobs'

const c = registered.get('weblink')!

describe('registerAddon', () => {
  it('registers the page, the search block, the badge, the tile and the menu entry', () => {
    expect(c.routes.map((r: any) => [r.path, r.title])).toEqual([['downloads', 'downloads.title']])
    expect(typeof c.routes[0].element).toBe('function')
    expect(c.searchBlocks).toEqual([{ element: SearchCard }])
    expect(c.navBadges).toEqual([{ to: 'downloads', icon: 'download', label: 'badge.label', useCount: useActiveCount }])
    expect(c.manageTiles).toEqual([{ label: 'downloads.title', icon: 'arrowDownCircle', tint: 'red', group: 'downloads', to: 'downloads' }])
    expect(c.profileMenu).toHaveLength(1)
    expect(c.profileMenu[0]).toMatchObject({ label: 'downloads.title', icon: 'download', to: 'downloads' })
    expect(c.events).toEqual(['progress'])
  })

  it('has every string in both languages', () => {
    const { ru, en } = c.strings
    expect(Object.keys(en).sort()).toEqual(Object.keys(ru).sort())
    for (const catalog of [ru, en]) for (const [key, text] of Object.entries(catalog)) expect(text, key).toBeTruthy()
    for (const key of ['downloads.title', 'badge.label']) expect(ru[key], key).toBeTruthy()
    expect(ru['badge.label']).toContain('{count}')
    expect(en['badge.label']).toContain('{count}')
  })

  it('puts the page in the profile menu of an adult who is no admin and has no age limit', () => {
    const visible = c.profileMenu[0].visible as (u: Partial<Person> & { maxRating: string | null }) => boolean
    const adult = { isAdmin: false, isKid: false, maxRating: null }
    expect(visible(adult)).toBe(true)
    expect(visible({ ...adult, isAdmin: true })).toBe(false)
    expect(visible({ ...adult, isKid: true })).toBe(false)
    expect(visible({ ...adult, maxRating: '16+' })).toBe(false)
  })
})
