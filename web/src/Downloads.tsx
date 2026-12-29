// The addon's page «Загрузки по ссылке»: what runs, what failed and what is
// done (a profile's own; an admin sees everybody's). The app draws the page's
// frame.
import { Icon, ui } from '@antresol/addon-sdk'
import { useState } from 'react'
import { Navigate } from 'react-router'
import { errorText, isActive, removeJob, retryJob } from './api'
import styles from './Downloads.module.css'
import { byline, useT, type Key } from './strings'
import type { Job } from './types'
import { useAllowed } from './useAllowed'
import { useJobs } from './useJobs'

/** How often the page asks while something is active, in ms. */
const EVERY = 5_000

const GROUPS: { title: Key; holds: (j: Job) => boolean }[] = [
  { title: 'page.active', holds: isActive },
  { title: 'page.errors', holds: (j) => j.state === 'error' },
  { title: 'page.done', holds: (j) => j.state === 'done' },
]

export function Downloads() {
  const allowed = useAllowed()
  if (allowed === null) return null
  return allowed ? <List /> : <Navigate to="/" replace />
}

function List() {
  const t = useT()
  const { list, error, refresh } = useJobs(EVERY)
  /** The downloads an action is out for. */
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set())
  const [problem, setProblem] = useState<string>()

  const act = async (id: string, run: (id: string) => Promise<unknown>) => {
    setBusy((was) => new Set(was).add(id))
    setProblem(undefined)
    try {
      await run(id)
    } catch (e) {
      setProblem(errorText(e))
    }
    setBusy((was) => new Set([...was].filter((x) => x !== id)))
    refresh()
  }

  return (
    <div className={styles.page}>
      <h1 className={styles.title}>{t('downloads.title')}</h1>
      {problem && (
        <ui.Notice className={styles.notice} tone="destructive">
          {problem}
        </ui.Notice>
      )}
      {error && (
        <ui.Notice
          className={styles.notice}
          actions={
            <ui.Button variant="secondary" size="small" onClick={refresh}>
              {t('card.retry')}
            </ui.Button>
          }
        >
          {error}
        </ui.Notice>
      )}
      {!list ? (
        !error && (
          <div className={styles.waiting}>
            <ui.Spinner size="lg" />
          </div>
        )
      ) : list.jobs.length === 0 ? (
        <div className={styles.empty}>
          <Icon name="download" size={40} strokeWidth={1.4} />
          <h2>{t('page.empty')}</h2>
          <p>{t('page.emptyHint')}</p>
        </div>
      ) : (
        GROUPS.map((group) => {
          const jobs = list.jobs.filter(group.holds)
          return (
            jobs.length > 0 && (
              <ui.GroupedSection key={group.title} title={t(group.title)}>
                {jobs.map((job) => (
                  <Row key={job.id} job={job} busy={busy.has(job.id)} act={act} />
                ))}
              </ui.GroupedSection>
            )
          )
        })
      )}
    </div>
  )
}

function Row({ job, busy, act }: { job: Job; busy: boolean; act: (id: string, run: (id: string) => Promise<unknown>) => void }) {
  const t = useT()
  const open = job.state === 'done' && job.libraryItemId
  const failed = job.state === 'error'
  return (
    <ui.ListRow
      stack
      leading={
        <div className={styles.picture}>
          <ui.Artwork className={styles.image} src={job.poster} width={240} sizes="128px" />
        </div>
      }
      label={<span className={styles.name}>{job.title}</span>}
      hint={byline(job.channel, job.durationSec, job.owner)}
      status={failed ? job.error : job.text}
      statusTone={failed ? 'warning' : undefined}
    >
      {open || job.canCancel || job.canRetry || job.canRemove ? (
        <>
          {open && (
            <ui.ButtonLink variant="secondary" size="small" to={`/item/${job.libraryItemId}`}>
              {t('card.open')}
            </ui.ButtonLink>
          )}
          {job.canCancel && (
            <ui.Button variant="destructive" size="small" disabled={busy} onClick={() => act(job.id, removeJob)}>
              {t('card.cancel')}
            </ui.Button>
          )}
          {job.canRetry && (
            <ui.Button variant="secondary" size="small" disabled={busy} onClick={() => act(job.id, retryJob)}>
              {t('card.retry')}
            </ui.Button>
          )}
          {job.canRemove && (
            <ui.Button variant="plain" size="small" disabled={busy} onClick={() => act(job.id, removeJob)}>
              {t('page.remove')}
            </ui.Button>
          )}
        </>
      ) : null}
    </ui.ListRow>
  )
}
