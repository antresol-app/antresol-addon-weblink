// «Поиск»'s block (searchBlocks): a pasted link becomes a card with the
// video, its qualities and the download's progress. Any other text draws
// nothing and asks nothing.
import { ui, useEvents } from '@antresol/addon-sdk'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { errorText, EVENTS, getJob, isActive, lookupVideo, refused, removeJob, retryJob, startDownload } from './api'
import { looksLikeLink } from './link'
import styles from './SearchCard.module.css'
import { byline, useT } from './strings'
import type { Job, Video } from './types'
import { useAllowed } from './useAllowed'
import { useEvery, useSingleFlight } from './useJobs'

/** How often the card asks about its download while it is active, in ms. */
const EVERY = 5_000

export function SearchCard({ q }: { q: string }) {
  return looksLikeLink(q) ? <Allowed q={q} /> : null
}

function Allowed({ q }: { q: string }) {
  // another text is another lookup: the old one is aborted with its component
  return useAllowed() ? <Lookup key={q} q={q} /> : null
}

type Answer = { status: 'asking' } | { status: 'failed'; message: string } | { status: 'known'; video: Video | null }

/** The answer for a profile the addon is not for: nothing is drawn. */
const NOTHING: Answer = { status: 'known', video: null }

function Lookup({ q }: { q: string }) {
  const t = useT()
  const [attempt, setAttempt] = useState(0)
  const [answer, setAnswer] = useState<Answer>({ status: 'asking' })
  useEffect(() => {
    const abort = new AbortController()
    lookupVideo(q, abort.signal).then(
      ({ video }) => !abort.signal.aborted && setAnswer({ status: 'known', video }),
      (e: unknown) => !abort.signal.aborted && setAnswer(refused(e) ? NOTHING : { status: 'failed', message: errorText(e) }),
    )
    return () => abort.abort()
  }, [q, attempt])

  if (answer.status === 'asking')
    return (
      <Block>
        <ui.Card>
          <p className={styles.looking} role="status">
            <ui.Spinner />
            {t('card.looking')}
          </p>
        </ui.Card>
      </Block>
    )
  if (answer.status === 'failed') {
    const retry = () => {
      setAnswer({ status: 'asking' })
      setAttempt((n) => n + 1)
    }
    return (
      <Block>
        <ui.Notice actions={<Retry onClick={retry} />}>{answer.message}</ui.Notice>
      </Block>
    )
  }
  if (!answer.video) return null
  return (
    <Block>
      <VideoCard q={q} video={answer.video} onRefused={() => setAnswer(NOTHING)} />
    </Block>
  )
}

const Block = ({ children }: { children: ReactNode }) => <div className={styles.block}>{children}</div>

function Retry({ loading, disabled, onClick }: { loading?: boolean; disabled?: boolean; onClick: () => void }) {
  const t = useT()
  return (
    <ui.Button variant="secondary" size="small" loading={loading} disabled={disabled} onClick={onClick}>
      {t('card.retry')}
    </ui.Button>
  )
}

type Press = 'download' | 'cancel' | 'retry'

/**
 * The video's download as it goes on, what may be done with it, and the
 * qualities on offer. The server sends none while a download is active: when
 * one fails or goes away without the video and the card has none, the video is
 * looked up again.
 */
function useDownload(q: string, video: Video, onRefused: () => void) {
  const [now, setNow] = useState<{ job?: Job; item?: number }>({ job: video.job, item: video.libraryItemId })
  const latest = useRef(now)
  const [qualities, setQualities] = useState(video.qualities)
  const offered = useRef(video.qualities.length > 0)
  /** Why the second lookup brought nothing. */
  const [lookProblem, setLookProblem] = useState<string>()
  const [busy, setBusy] = useState<Press>()
  const [problem, setProblem] = useState<string>()
  const pressed = useRef(false)
  // counts the presses begun and ended: an answer asked for before one is out of date
  const turn = useRef(0)

  const put = (job?: Job | null, item?: number) => {
    const was = latest.current.job
    latest.current = { job: job ?? undefined, item: item || job?.libraryItemId }
    setNow(latest.current)
    const over = was && (!job || (isActive(was) && !isActive(job)))
    if (over && !latest.current.item && !offered.current) lookAgain()
  }

  const ask = useSingleFlight(async (signal) => {
    const asked = turn.current
    try {
      const answer = await getJob(video.id, signal)
      if (!signal.aborted && !pressed.current && asked === turn.current) put(answer.job, answer.libraryItemId)
    } catch {
      // the next event or tick asks again
    }
  })

  // It takes a while, and its download may be older than what the card has by
  // then: only the qualities and the library item are taken from it.
  const lookAgain = useSingleFlight(async (signal) => {
    setLookProblem(undefined)
    try {
      const { video: seen } = await lookupVideo(q, signal)
      if (signal.aborted || !seen) return
      if (seen.qualities.length > 0) {
        offered.current = true
        setQualities(seen.qualities)
      }
      if (seen.libraryItemId) put(latest.current.job, seen.libraryItemId)
      else ask()
    } catch (e) {
      if (signal.aborted) return
      if (refused(e)) onRefused()
      else setLookProblem(errorText(e))
    }
  })

  useEvents(() => {
    if (latest.current.job) ask()
  }, EVENTS)
  useEvery(ask, EVERY, isActive(now.job))

  const press = async (what: Press, run: () => Promise<void>) => {
    pressed.current = true
    turn.current++
    setBusy(what)
    setProblem(undefined)
    let failed = false
    try {
      await run()
    } catch (e) {
      failed = true
      setProblem(errorText(e))
    }
    pressed.current = false
    turn.current++
    setBusy(undefined)
    // what the server has now may be why it did not do it
    if (failed && latest.current.job) ask()
  }

  return {
    ...now,
    qualities,
    lookProblem,
    lookAgain,
    busy,
    problem,
    start: (ref: string) =>
      press('download', async () => {
        const answer = await startDownload(ref)
        put(answer.job, answer.libraryItemId)
      }),
    cancel: () =>
      press('cancel', async () => {
        await removeJob(video.id)
        put()
      }),
    retry: () => press('retry', async () => put((await retryJob(video.id)).job)),
  }
}

function VideoCard({ q, video, onRefused }: { q: string; video: Video; onRefused: () => void }) {
  const t = useT()
  const { job, item, qualities, lookProblem, lookAgain, busy, problem, start, cancel, retry } = useDownload(q, video, onRefused)
  const [picked, setPicked] = useState<string>()
  // the one picked, else the one the server marks, else the first
  const chosen = (qualities.find((x) => x.ref === picked) ?? qualities.find((x) => x.default) ?? qualities[0])?.ref

  let body: ReactNode
  if (item) {
    body = (
      <div className={styles.line}>
        <p className={styles.status} role="status">
          {t('card.inLibrary')}
        </p>
        <ui.ButtonLink className={styles.action} to={`/item/${item}`}>
          {t('card.open')}
        </ui.ButtonLink>
      </div>
    )
  } else if (job && isActive(job)) {
    body = (
      <div className={styles.progress}>
        <ui.ProgressBar value={job.fraction ?? 0} tone={job.state === 'queued' ? 'paused' : 'accent'} label={video.title} />
        <div className={styles.line}>
          <p className={styles.status} role="status">
            {job.text}
          </p>
          {job.canCancel && (
            <ui.Button variant="destructive" size="small" loading={busy === 'cancel'} onClick={cancel}>
              {t('card.cancel')}
            </ui.Button>
          )}
        </div>
      </div>
    )
  } else {
    body = (
      <>
        {job?.state === 'error' && (
          <ui.Notice actions={job.canRetry && <Retry loading={busy === 'retry'} disabled={Boolean(busy)} onClick={retry} />}>{job.error}</ui.Notice>
        )}
        {/* with a download to retry there is something to do already */}
        {lookProblem && qualities.length === 0 && !job?.canRetry && <ui.Notice actions={<Retry onClick={lookAgain} />}>{lookProblem}</ui.Notice>}
        {chosen !== undefined && (
          <>
            {/* alone in its box, a section has no space of its own above it: the card's gap is the space */}
            <div>
              <ui.GroupedSection title={t('card.quality')}>
                {qualities.map((x) => (
                  <ui.ListSelectRow
                    key={x.ref}
                    label={x.label}
                    hint={x.detail}
                    selected={x.ref === chosen}
                    disabled={Boolean(busy)}
                    onSelect={() => setPicked(x.ref)}
                  />
                ))}
              </ui.GroupedSection>
            </div>
            <ui.Button className={styles.action} loading={busy === 'download'} disabled={Boolean(busy)} onClick={() => start(chosen)}>
              {t('card.download')}
            </ui.Button>
          </>
        )}
      </>
    )
  }

  return (
    <ui.Card as="section" className={styles.card}>
      <div className={styles.head}>
        <div className={styles.picture}>
          <ui.Artwork className={styles.image} src={video.poster} width={640} sizes="(max-width: 699px) 100vw, 260px" />
        </div>
        <div className={styles.about}>
          <h2 className={styles.title}>{video.title}</h2>
          <p className={styles.byline}>{byline(video.channel, video.durationSec)}</p>
        </div>
      </div>
      {problem && <ui.Notice tone="destructive">{problem}</ui.Notice>}
      {body}
    </ui.Card>
  )
}
