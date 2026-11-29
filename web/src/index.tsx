// The addon's web part: it registers its page, its block under «Поиск», the
// count of downloads beside the navigation, the ways to the page, its event
// and its strings when the app loads it. React, the router and the SDK are the
// app's own (the Vite plugin maps the imports); the UI is the SDK's `ui`.
// Every title and label is a key of `strings`, resolved by the app. Kids and
// profiles with an age limit get nothing: the server says who (useAllowed).
import { registerAddon } from '@antresol/addon-sdk'
import { ID } from './api'
import { Downloads } from './Downloads'
import { SearchCard } from './SearchCard'
import { strings, type Key } from './strings'
import { useActiveCount } from './useJobs'

// a strings key, checked here; the app resolves it
const k = (key: Key): string => key

registerAddon(ID, {
  routes: [{ path: 'downloads', title: k('downloads.title'), element: () => <Downloads /> }],
  searchBlocks: [{ element: SearchCard }],
  // hidden at 0, so a profile the addon refuses never sees it
  navBadges: [{ to: 'downloads', icon: 'download', label: k('badge.label'), useCount: useActiveCount }],
  // the admins' way to the page («Настройки → Сервер → Загрузки и источники»)
  manageTiles: [{ label: k('downloads.title'), icon: 'arrowDownCircle', tint: 'red', group: 'downloads', to: 'downloads' }],
  // everyone else's who may use the addon
  profileMenu: [{ label: k('downloads.title'), icon: 'download', to: 'downloads', visible: (u) => !u.isAdmin && !u.isKid && !u.maxRating }],
  events: ['progress'],
  strings,
})
