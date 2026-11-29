// The addon's own strings, passed to registerAddon: the app resolves the
// titles and labels of the slots, useT the rest. Download states, qualities
// and errors come from the server in its own words.
import { clock, useAddonT } from '@antresol/addon-sdk'
import { ID } from './api'

const ru = {
  'downloads.title': 'Загрузки по ссылке',
  'badge.label': 'Загрузки видео: {count}',
  'card.looking': 'Смотрим ролик…',
  'card.quality': 'Качество',
  'card.download': 'Скачать',
  'card.cancel': 'Отменить',
  'card.open': 'Открыть',
  'card.inLibrary': 'Уже в медиатеке',
  'card.retry': 'Повторить',
  'page.active': 'Сейчас',
  'page.errors': 'Не получилось',
  'page.done': 'Готово',
  'page.empty': 'Загрузок пока нет',
  'page.emptyHint': 'Вставьте ссылку в «Поиск»',
  'page.remove': 'Убрать из списка',
}

export type Key = keyof typeof ru

const en: Record<Key, string> = {
  'downloads.title': 'Downloads from links',
  'badge.label': 'Video downloads: {count}',
  'card.looking': 'Looking up the video…',
  'card.quality': 'Quality',
  'card.download': 'Download',
  'card.cancel': 'Cancel',
  'card.open': 'Open',
  'card.inLibrary': 'Already in the library',
  'card.retry': 'Try again',
  'page.active': 'In progress',
  'page.errors': 'Failed',
  'page.done': 'Done',
  'page.empty': 'No downloads yet',
  'page.emptyHint': 'Paste a link into Search',
  'page.remove': 'Remove from the list',
}

export const strings = { ru, en }

/** The addon's strings in the interface language. */
export const useT = (): ((key: Key) => string) => useAddonT(ID)

/** «Channel · 3:32», then what else there is to say; an unknown part is left out. */
export const byline = (channel: string, durationSec: number, ...more: (string | undefined)[]) =>
  [channel, durationSec > 0 ? clock(durationSec) : '', ...more].filter(Boolean).join(' · ')
