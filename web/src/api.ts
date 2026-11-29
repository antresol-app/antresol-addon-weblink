// The addon's own server API, through the app's proxy
// (/api/addons/weblink/x/…). A failed call throws ApiError with the server's
// words as its message.
import { addonApi, ApiError } from '@antresol/addon-sdk'
import type { Job, JobList, Video } from './types'

export const ID = 'weblink'
/** «A download has changed» (addon.weblink.progress): no data, ask again. */
export const EVENTS = [`addon.${ID}.progress`]

const api = addonApi(ID)
const job = (id: string) => `jobs/${encodeURIComponent(id)}`

export const getMe = () => api.get<{ allowed: boolean }>('me')
export const lookupVideo = (q: string, signal: AbortSignal) => api.get<{ video: Video | null }>(`lookup?q=${encodeURIComponent(q)}`, signal)
export const startDownload = (ref: string) => api.post<{ job?: Job; libraryItemId?: number; message: string }>('download', { ref })
export const getJobs = (signal: AbortSignal) => api.get<JobList>('jobs', signal)
export const getJob = (id: string, signal: AbortSignal) => api.get<{ job: Job | null; libraryItemId?: number }>(job(id), signal)
/** Cancels a download that has yet to end, or takes an ended one off the list. */
export const removeJob = (id: string) => api.del<{ done: string }>(job(id))
export const retryJob = (id: string) => api.post<{ job: Job }>(`${job(id)}/retry`)

/** The addon is not for this profile. */
export const refused = (e: unknown) => e instanceof ApiError && e.status === 403
export const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e))

/** A download that has yet to end. */
export const isActive = (j: Job | null | undefined) => Boolean(j) && j!.state !== 'done' && j!.state !== 'error'
