// The shapes of the addon's web API (internal/api in this repository). Every
// title and text in them is already in the profile's language.

export type JobState = 'queued' | 'downloading' | 'processing' | 'importing' | 'done' | 'error'

/** A download, as the signed-in profile sees it; `id` is the video's. */
export type Job = {
  id: string
  title: string
  channel: string
  durationSec: number
  poster?: string
  height: number
  state: JobState
  /** 0..1 */
  fraction?: number
  /** Where it is; a failed one has `error` instead. */
  text?: string
  error?: string
  errorCode?: string
  libraryItemId?: number
  /** Who asked for it (told to admins only). */
  owner?: string
  canCancel: boolean
  canRetry: boolean
  canRemove: boolean
  createdAt: string
}

export type Quality = {
  /** What POST download takes. */
  ref: string
  height: number
  label: string
  detail?: string
  sizeBytes: number
  transcode: boolean
  default: boolean
}

export type Video = {
  id: string
  title: string
  channel: string
  durationSec: number
  poster?: string
  /** Empty when the library has the video or it is being downloaded. */
  qualities: Quality[]
  job?: Job
  libraryItemId?: number
}

export type JobList = { jobs: Job[]; active: number }
