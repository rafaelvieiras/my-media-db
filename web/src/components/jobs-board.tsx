import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Briefcase,
  Check,
  CircleCheck,
  CircleX,
  Clock,
  History,
  Library,
  LoaderCircle,
  Play,
  RefreshCw,
  SlidersHorizontal,
  TriangleAlert,
  X,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { jobExecutionsQueryOptions } from '@/lib/queries'
import {
  ApiError,
  patchJob,
  runJob,
  type JobDefinition,
  type JobExecution,
} from '@/lib/api'
import { formatarCarimbo, formatarDuracaoMS } from '@/lib/format'
import { useLocale, useT } from '@/lib/i18n'
import { cn } from '@/lib/utils'

type JobCategory = 'scans' | 'enrichment' | 'maintenance'
type JobFilter = 'all' | JobCategory

const CATEGORY_ORDER: JobCategory[] = ['scans', 'enrichment', 'maintenance']

// Stable job_definition slugs seeded by the migrations. An unknown job stays
// reachable under Maintenance instead of disappearing from the board.
const CATEGORY_BY_JOB_ID: Record<string, JobCategory> = {
  saude_biblioteca: 'scans',
  artwork_sweep: 'enrichment',
  midias_faltantes: 'enrichment',
  trailer_tema_faltantes: 'enrichment',
  sugerir_identidades: 'enrichment',
  backup_vacuum: 'maintenance',
}

function categoryOf(job: JobDefinition): JobCategory {
  return CATEGORY_BY_JOB_ID[job.id] ?? 'maintenance'
}

function isQueued(job: JobDefinition): boolean {
  return job.running && job.progress?.status === 'queued'
}

function isRunning(job: JobDefinition): boolean {
  return job.running && !isQueued(job)
}

function formatCount(value: number, locale: string): string {
  return new Intl.NumberFormat(locale).format(value)
}

function pluralKey(base: string, count: number): string {
  return `${base}_${count === 1 ? 'one' : 'other'}`
}

function invalidateJobs(qc: ReturnType<typeof useQueryClient>) {
  qc.invalidateQueries({ queryKey: ['jobs'] })
}

function briefFailure(message: string | null): string | null {
  const text = message?.trim()
  if (!text) {
    return null
  }
  const first = text.split(/[.;—]/)[0]?.trim()
  return first || text
}

function countsText(
  ok: number,
  failed: number,
  locale: string,
  t: ReturnType<typeof useT>,
): string | null {
  if (ok > 0) {
    return t('jobs.card.okFailedItems', {
      ok: formatCount(ok, locale),
      failed: formatCount(failed, locale),
    })
  }
  if (failed > 0) {
    return t('jobs.card.failedItems', {
      failed: formatCount(failed, locale),
    })
  }
  return null
}

function nextRunText(
  job: JobDefinition,
  locale: string,
  t: ReturnType<typeof useT>,
): string {
  if (!job.enabled || !job.schedule_cron || !job.next_run_at) {
    return t('jobs.card.nextRunNone')
  }
  return t('jobs.card.nextRun', {
    when: formatarCarimbo(job.next_run_at, locale),
  })
}

function CategoryIcon({
  category,
  className,
}: {
  category: JobCategory
  className?: string
}) {
  if (category === 'scans') {
    return <Library className={className} aria-hidden />
  }
  if (category === 'enrichment') {
    return <SlidersHorizontal className={className} aria-hidden />
  }
  return <Briefcase className={className} aria-hidden />
}

function categoryLabel(category: JobCategory): string {
  if (category === 'scans') return 'jobs.categories.scansLong'
  if (category === 'enrichment') return 'jobs.categories.enrichmentLong'
  return 'jobs.categories.maintenanceLong'
}

function categoryShortLabel(category: JobCategory): string {
  if (category === 'scans') return 'jobs.categories.scans'
  if (category === 'enrichment') return 'jobs.categories.enrichment'
  return 'jobs.categories.maintenance'
}

const MOBILE_QUERY = '(max-width: 767px)'

function useIsMobile(): boolean {
  const [matches, setMatches] = useState(
    () =>
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia(MOBILE_QUERY).matches,
  )
  useEffect(() => {
    if (
      typeof window === 'undefined' ||
      typeof window.matchMedia !== 'function'
    ) {
      return
    }
    const mq = window.matchMedia(MOBILE_QUERY)
    const onChange = () => setMatches(mq.matches)
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [])
  return matches
}

function ActiveRunBanner({
  job,
  onOpen,
}: {
  job: JobDefinition
  onOpen: (job: JobDefinition, opener?: HTMLElement | null) => void
}) {
  const t = useT()
  const locale = useLocale()
  const queued = isQueued(job)
  const progress = job.progress
  const total = progress?.total ?? 0
  const done = progress?.done ?? 0
  const pct = total > 0 ? Math.round((done / total) * 100) : 0
  const elapsed = formatarDuracaoMS(progress?.elapsed_ms)
  const progressMeta = [
    progress
      ? t('jobs.card.progressFiles', {
          done: formatCount(done, locale),
          total: formatCount(total, locale),
        })
      : null,
    progress && progress.failed > 0
      ? t('jobs.card.failedCount', {
          n: formatCount(progress.failed, locale),
        })
      : null,
    elapsed ? t('jobs.card.elapsedDuration', { duration: elapsed }) : null,
  ].filter(Boolean)
  const stepText =
    progress && progress.step_total > 0 && progress.step_label
      ? t('jobs.card.stepOf', {
          index: progress.step_index,
          total: progress.step_total,
          label: progress.step_label,
        })
      : null
  const openButton = (
    <Button
      type="button"
      variant="secondary"
      size="sm"
      className="shrink-0 border-transparent bg-primary-foreground text-primary hover:bg-primary-foreground/90 focus-visible:ring-primary-foreground sm:h-8"
      onClick={(event) => onOpen(job, event.currentTarget)}
      aria-label={t('jobs.banner.openDetails', { name: job.nome })}
    >
      {t('jobs.banner.open')}
    </Button>
  )

  return (
    <section
      aria-label={
        queued ? t('jobs.banner.queued') : t('jobs.banner.runningNow')
      }
      className="jobs-active-banner mt-3 overflow-hidden rounded-2xl p-4 text-primary-foreground shadow-lg"
    >
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs font-semibold tracking-[0.05em] text-primary-foreground/80 uppercase">
          {queued ? (
            <Clock className="size-3.5" aria-hidden />
          ) : (
            <span
              className="size-1.5 rounded-full bg-primary-foreground"
              aria-hidden
            />
          )}
          <span>
            {queued ? t('jobs.banner.queued') : t('jobs.banner.runningNow')}
          </span>
        </div>
        <h2 className="text-[17px] leading-tight font-semibold tracking-[-0.02em] break-words">
          {job.nome}
        </h2>
        {queued ? (
          <div className="flex items-center justify-between gap-2.5">
            <p className="text-xs leading-snug text-primary-foreground/85">
              {t('jobs.banner.queuedWaiting')}
            </p>
            {openButton}
          </div>
        ) : (
          <div className="mt-1 flex items-center gap-2.5">
            <div
              role="progressbar"
              aria-label={t('jobs.banner.progressLabel', { name: job.nome })}
              aria-valuemin={0}
              aria-valuemax={total > 0 ? total : 100}
              aria-valuenow={total > 0 ? done : 0}
              aria-valuetext={
                progress
                  ? t('jobs.card.progressFiles', {
                      done: formatCount(done, locale),
                      total: formatCount(total, locale),
                    })
                  : undefined
              }
              className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-primary-foreground/20"
            >
              <div
                className="h-full rounded-full bg-primary-foreground transition-[width] duration-500"
                style={{ width: `${pct}%` }}
              />
            </div>
            <span className="shrink-0 text-[13px] leading-none font-semibold tabular-nums">
              {pct}%
            </span>
            {openButton}
          </div>
        )}
        {!queued && stepText ? (
          <p className="text-xs leading-snug break-words text-primary-foreground/85">
            {stepText}
            {progressMeta.length > 0 ? ` · ${progressMeta.join(' · ')}` : ''}
          </p>
        ) : null}
      </div>
    </section>
  )
}

function QueueIdleBanner() {
  const t = useT()
  return (
    <section
      aria-label={t('jobs.banner.queueStatus')}
      className="mt-3 flex flex-wrap items-center gap-x-2 gap-y-1 rounded-xl bg-card px-3.5 py-2.5 text-xs leading-snug text-muted-foreground ring-1 ring-foreground/10"
    >
      <span
        className="size-[7px] rounded-full bg-muted-foreground/55"
        aria-hidden
      />
      <span>{t('jobs.banner.idle')}</span>
      <span aria-hidden>·</span>
      <span>{t('jobs.banner.idleNext')}</span>
    </section>
  )
}

function JobStatusBadge({ job }: { job: JobDefinition }) {
  const t = useT()
  if (isRunning(job)) {
    return (
      <Badge
        variant="secondary"
        className="h-[22px] shrink-0 gap-1 px-2 text-xs"
      >
        <LoaderCircle className="size-3 animate-spin" aria-hidden />
        {t('jobs.card.running')}
      </Badge>
    )
  }
  if (isQueued(job)) {
    return (
      <Badge
        variant="secondary"
        className="h-[22px] shrink-0 gap-1 px-2 text-xs"
      >
        <Clock className="size-3" aria-hidden />
        {t('jobs.card.queued')}
      </Badge>
    )
  }
  if (job.last_status === 'error') {
    return (
      <Badge
        variant="destructive"
        className="h-[22px] shrink-0 gap-1 px-2 text-xs"
      >
        <CircleX className="size-3" aria-hidden />
        {t('jobs.card.failed')}
      </Badge>
    )
  }
  if (!job.enabled) {
    return (
      <Badge variant="outline" className="h-[22px] shrink-0 px-2 text-xs">
        {t('jobs.card.paused')}
      </Badge>
    )
  }
  if (!job.schedule_cron) {
    return (
      <Badge variant="outline" className="h-[22px] shrink-0 px-2 text-xs">
        {t('jobs.card.manualOnly')}
      </Badge>
    )
  }
  return null
}

function JobCard({
  job,
  onOpen,
  onRun,
}: {
  job: JobDefinition
  onOpen: (job: JobDefinition, opener?: HTMLElement | null) => void
  onRun: (job: JobDefinition, opener?: HTMLElement | null) => void
}) {
  const t = useT()
  const locale = useLocale()
  const failed = job.last_status === 'error'
  const ok = job.last_status === 'success'
  const duration = formatarDuracaoMS(job.last_duration_ms)
  const brief = briefFailure(job.last_message)
  const runDisabled = job.running
  const runLabel = isQueued(job)
    ? t('jobs.card.queuedAction')
    : isRunning(job)
      ? t('jobs.card.runningAction')
      : t('jobs.card.run')

  return (
    <article
      aria-labelledby={`job-card-title-${job.id}`}
      className={cn(
        'relative flex min-w-0 flex-col gap-1.5 rounded-2xl bg-card px-3.5 py-3 text-card-foreground shadow-xs ring-1 transition-shadow hover:shadow-md',
        failed ? 'ring-destructive/30' : 'ring-foreground/10',
      )}
    >
      <div className="flex items-center justify-between gap-2.5 md:items-start">
        <h3
          id={`job-card-title-${job.id}`}
          className="min-w-0 text-[15px] leading-snug font-semibold tracking-[-0.012em] break-words"
        >
          <button
            type="button"
            className="inline-flex min-h-11 items-center text-left outline-none after:absolute after:inset-0 after:rounded-2xl focus-visible:after:outline-2 focus-visible:after:outline-offset-2 focus-visible:after:outline-ring md:min-h-8"
            onClick={(event) => onOpen(job, event.currentTarget)}
            aria-label={t('jobs.card.openDetails', { name: job.nome })}
          >
            {job.nome}
          </button>
        </h3>
        <JobStatusBadge job={job} />
      </div>

      {!job.last_run_at || !job.last_status ? (
        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs leading-[1.45] text-muted-foreground tabular-nums">
          <Clock className="size-[13px] shrink-0" aria-hidden />
          <span>{t('jobs.card.neverRan')}</span>
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs leading-[1.45] tabular-nums">
          {ok ? (
            <CircleCheck
              className="size-[13px] shrink-0 text-emerald-600 dark:text-emerald-400"
              aria-hidden
            />
          ) : (
            <CircleX
              className="size-[13px] shrink-0 text-destructive"
              aria-hidden
            />
          )}
          <span
            className={cn(
              'font-semibold',
              ok ? 'text-foreground' : 'text-destructive',
            )}
          >
            {ok ? t('jobs.card.succeeded') : t('jobs.card.failed')}
          </span>
          <span className="text-muted-foreground">
            {formatarCarimbo(job.last_run_at, locale)}
            {duration ? ` · ${duration}` : ''}
          </span>
        </div>
      )}

      {failed ? (
        <p
          className="flex min-w-0 items-start gap-1.5 text-xs leading-[1.4] text-destructive"
          title={job.last_message ?? undefined}
        >
          <TriangleAlert className="mt-px size-[13px] shrink-0" aria-hidden />
          <span className="min-w-0 truncate">
            {brief ?? t('jobs.card.lastRunFailed')}
          </span>
        </p>
      ) : null}

      <div className="relative z-10 mt-auto flex items-center justify-between gap-2 border-t border-border pt-1.5">
        <span className="min-w-0 truncate text-xs leading-[1.4] text-muted-foreground tabular-nums">
          {nextRunText(job, locale, t)}
        </span>
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-11 shrink-0 gap-1 px-2.5 text-xs sm:h-8"
          disabled={runDisabled}
          onClick={(event) => onRun(job, event.currentTarget)}
          aria-label={t('jobs.card.runJob', { name: job.nome })}
        >
          {runDisabled ? (
            <LoaderCircle
              className={cn('size-3.5', !isQueued(job) && 'animate-spin')}
              aria-hidden
            />
          ) : (
            <Play className="size-3.5" aria-hidden />
          )}
          {runLabel}
        </Button>
      </div>
    </article>
  )
}

function RunNowAction({
  job,
  onRun,
  className,
}: {
  job: JobDefinition
  onRun: (job: JobDefinition, opener?: HTMLElement | null) => void
  className?: string
}) {
  const t = useT()
  const disabled = job.running
  const label = isQueued(job)
    ? t('jobs.card.queuedAction')
    : isRunning(job)
      ? t('jobs.card.runningAction')
      : t('jobs.card.runNow')
  return (
    <Button
      type="button"
      className={className}
      disabled={disabled}
      onClick={(event) => onRun(job, event.currentTarget)}
    >
      {disabled ? (
        <LoaderCircle
          className={cn('size-4', !isQueued(job) && 'animate-spin')}
          aria-hidden
        />
      ) : (
        <Play className="size-4" aria-hidden />
      )}
      {label}
    </Button>
  )
}

function LastRunBlock({ job }: { job: JobDefinition }) {
  const t = useT()
  const locale = useLocale()
  if (job.running) {
    const queued = isQueued(job)
    const progress = job.progress
    const total = progress?.total ?? 0
    const done = progress?.done ?? 0
    const pct = total > 0 ? Math.round((done / total) * 100) : 0
    const elapsed = formatarDuracaoMS(progress?.elapsed_ms)
    const meta = [
      progress
        ? t('jobs.card.progressFiles', {
            done: formatCount(done, locale),
            total: formatCount(total, locale),
          })
        : null,
      progress && progress.failed > 0
        ? t('jobs.card.failedCount', {
            n: formatCount(progress.failed, locale),
          })
        : null,
      elapsed ? t('jobs.card.elapsedDuration', { duration: elapsed }) : null,
      progress ? `${pct}%` : null,
    ].filter(Boolean)
    const current = progress?.current_label ?? progress?.current_item
    return (
      <div className="flex min-w-0 flex-col gap-1.5 border-l-2 border-primary pl-2.5">
        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs leading-[1.45] tabular-nums">
          {queued ? (
            <Clock
              className="size-3.5 shrink-0 text-muted-foreground"
              aria-hidden
            />
          ) : (
            <LoaderCircle
              className="size-3.5 shrink-0 animate-spin text-primary"
              aria-hidden
            />
          )}
          <span className="font-semibold">
            {queued ? t('jobs.card.queued') : t('jobs.card.running')}
          </span>
          {progress && progress.step_total > 0 && progress.step_label ? (
            <span className="text-muted-foreground">
              {t('jobs.card.stepOf', {
                index: progress.step_index,
                total: progress.step_total,
                label: progress.step_label,
              })}
            </span>
          ) : queued ? (
            <span className="text-muted-foreground">
              {t('jobs.banner.queuedWaiting')}
            </span>
          ) : null}
        </div>
        {!queued && progress ? (
          <>
            <div
              className="h-1.5 overflow-hidden rounded-full bg-muted"
              aria-hidden
            >
              <div
                className="h-full rounded-full bg-primary transition-[width] duration-500"
                style={{ width: `${pct}%` }}
              />
            </div>
            <p className="text-xs leading-[1.45] break-words text-muted-foreground tabular-nums">
              {meta.join(' · ')}
              {current
                ? ` · ${t('jobs.card.currentItem', { item: current })}`
                : ''}
            </p>
          </>
        ) : null}
      </div>
    )
  }

  if (!job.last_run_at || !job.last_status) {
    return (
      <p className="flex items-center gap-1.5 text-xs leading-[1.4] text-muted-foreground">
        <Clock className="size-3.5 shrink-0" aria-hidden />
        <span>{t('jobs.card.neverRan')}</span>
      </p>
    )
  }

  const ok = job.last_status === 'success'
  const duration = formatarDuracaoMS(job.last_duration_ms)
  const finishedProgress = job.progress
  const counts =
    finishedProgress &&
    finishedProgress.status !== 'running' &&
    finishedProgress.status !== 'queued'
      ? countsText(finishedProgress.ok, finishedProgress.failed, locale, t)
      : null
  const meta = [
    formatarCarimbo(job.last_run_at, locale),
    duration,
    counts,
  ].filter(Boolean)

  return (
    <div
      className={cn(
        'flex min-w-0 flex-col gap-1.5 border-l-2 pl-2.5',
        ok ? 'border-border' : 'border-destructive',
      )}
    >
      <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs leading-[1.45] tabular-nums">
        {ok ? (
          <CircleCheck
            className="size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400"
            aria-hidden
          />
        ) : (
          <CircleX className="size-3.5 shrink-0 text-destructive" aria-hidden />
        )}
        <span
          className={cn(
            'font-semibold',
            ok ? 'text-foreground' : 'text-destructive',
          )}
        >
          {ok ? t('jobs.card.succeeded') : t('jobs.card.failed')}
        </span>
        <span className="text-muted-foreground">{meta.join(' · ')}</span>
      </div>
      {job.last_message ? (
        <p
          className={cn(
            'text-xs leading-relaxed break-words',
            ok ? 'text-muted-foreground' : 'text-destructive',
          )}
        >
          {job.last_message}
        </p>
      ) : null}
    </div>
  )
}

function HistoryStatusBadge({ execution }: { execution: JobExecution }) {
  const t = useT()
  if (execution.status === 'running') {
    return (
      <Badge
        variant="secondary"
        className="h-[22px] shrink-0 gap-1 px-1.5 text-xs"
      >
        <LoaderCircle className="size-3 animate-spin" aria-hidden />
        {t('jobs.history.status.running')}
      </Badge>
    )
  }
  if (execution.status === 'success') {
    return (
      <Badge
        variant="outline"
        className="h-[22px] shrink-0 gap-1 border-transparent bg-emerald-600/10 px-1.5 text-xs text-emerald-700 dark:bg-emerald-400/10 dark:text-emerald-400"
      >
        <CircleCheck className="size-3" aria-hidden />
        {t('jobs.history.status.success')}
      </Badge>
    )
  }
  return (
    <Badge
      variant="destructive"
      className="h-[22px] shrink-0 gap-1 px-1.5 text-xs"
    >
      <CircleX className="size-3" aria-hidden />
      {t('jobs.history.status.error')}
    </Badge>
  )
}

function HistorySkeleton() {
  const t = useT()
  return (
    <div role="status" className="flex flex-col gap-1.5">
      <span className="sr-only">{t('jobs.history.loading')}</span>
      <div className="flex flex-col gap-1.5" aria-hidden>
        <span className="block h-3.5 w-[68%] rounded-md bg-muted" />
        <span className="block h-3.5 w-[92%] rounded-md bg-muted" />
      </div>
    </div>
  )
}

function JobHistorySection({ jobId }: { jobId: string }) {
  const t = useT()
  const locale = useLocale()
  const [open, setOpen] = useState(true)
  const history = useQuery({
    ...jobExecutionsQueryOptions(jobId, { limit: 20 }),
    enabled: open,
  })
  const panelId = `job-history-${jobId}`
  const count =
    open && history.isSuccess && history.data && history.data.length > 0
      ? t(pluralKey('jobs.history.count', history.data.length), {
          n: history.data.length,
        })
      : null

  return (
    <section
      aria-label={t('jobs.sheet.history')}
      className="flex min-w-0 flex-col gap-2"
    >
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-xs font-semibold tracking-[0.045em] text-muted-foreground uppercase">
          {t('jobs.sheet.history')}
        </h3>
        <div className="flex items-center gap-2">
          {count ? (
            <span className="text-xs text-muted-foreground tabular-nums">
              {count}
            </span>
          ) : null}
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="h-11 gap-1 px-2 text-xs text-muted-foreground sm:h-8"
            aria-expanded={open}
            aria-controls={panelId}
            onClick={() => setOpen((value) => !value)}
          >
            <History className="size-3.5" aria-hidden />
            {open ? t('jobs.card.hideHistory') : t('jobs.card.showHistory')}
          </Button>
        </div>
      </div>

      <div id={panelId}>
        {open ? (
          history.isPending ? (
            <HistorySkeleton />
          ) : history.isError ? (
            <div
              role="alert"
              className="flex flex-col items-start gap-1.5 py-1"
            >
              <p className="text-xs font-semibold text-destructive">
                {t('jobs.history.loadError')}
              </p>
              <p className="text-xs leading-relaxed text-muted-foreground">
                {t('jobs.sheet.historyLoadErrorDescription')}
              </p>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="mt-1 h-11 gap-1 px-2.5 text-xs sm:h-8"
                disabled={history.isFetching}
                onClick={() => void history.refetch()}
              >
                <RefreshCw
                  className={cn(
                    'size-3.5',
                    history.isFetching && 'animate-spin',
                  )}
                  aria-hidden
                />
                {t('jobs.history.retry')}
              </Button>
            </div>
          ) : history.data && history.data.length > 0 ? (
            <ul className="flex flex-col divide-y divide-border">
              {history.data.map((execution) => {
                const duration = formatarDuracaoMS(execution.duration_ms)
                const counts = countsText(
                  execution.ok,
                  execution.failed,
                  locale,
                  t,
                )
                return (
                  <li
                    key={execution.id}
                    className="flex min-w-0 flex-col gap-1 py-2"
                  >
                    <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs leading-[1.45] text-muted-foreground tabular-nums">
                      <span>
                        {formatarCarimbo(execution.started_at, locale)}
                      </span>
                      <Badge
                        variant="outline"
                        className="h-[22px] shrink-0 px-1.5 text-xs"
                      >
                        {execution.trigger === 'schedule'
                          ? t('jobs.history.trigger.schedule')
                          : t('jobs.history.trigger.manual')}
                      </Badge>
                      <HistoryStatusBadge execution={execution} />
                      {duration ? <span>{duration}</span> : null}
                      {counts ? <span>{counts}</span> : null}
                    </div>
                    {execution.message ? (
                      <p className="text-xs leading-[1.45] break-words text-muted-foreground">
                        {execution.message}
                      </p>
                    ) : null}
                  </li>
                )
              })}
            </ul>
          ) : (
            <p className="py-1 text-xs text-muted-foreground">
              {t('jobs.history.empty')}
            </p>
          )
        ) : null}
      </div>
    </section>
  )
}

function JobScheduleSection({ job }: { job: JobDefinition }) {
  const t = useT()
  const locale = useLocale()
  const qc = useQueryClient()
  const [cron, setCron] = useState(job.schedule_cron ?? '')
  const toggleSchedule = useMutation({
    mutationFn: (enabled: boolean) => patchJob(job.id, { enabled }),
    onSuccess: () => invalidateJobs(qc),
  })
  const saveCron = useMutation({
    mutationFn: (value: string | null) =>
      patchJob(job.id, { schedule_cron: value }),
    onSuccess: () => invalidateJobs(qc),
  })
  const cronError =
    saveCron.error instanceof ApiError ? saveCron.error.message : null
  const toggleError =
    toggleSchedule.error instanceof ApiError
      ? toggleSchedule.error.message
      : null
  const cronInputId = `job-cron-${job.id}`
  const cronHintId = `job-cron-hint-${job.id}`
  const switchLabelId = `job-switch-label-${job.id}`

  return (
    <section
      aria-label={t('jobs.sheet.schedule')}
      className="flex min-w-0 flex-col gap-2"
    >
      <div className="flex items-center justify-between gap-3">
        <span
          id={switchLabelId}
          className="text-[13px] leading-snug font-medium"
        >
          {t('jobs.card.autoSchedule')}
        </span>
        <Switch
          checked={job.enabled}
          onCheckedChange={(checked) => {
            toggleSchedule.reset()
            toggleSchedule.mutate(checked)
          }}
          disabled={toggleSchedule.isPending}
          aria-labelledby={switchLabelId}
          className="after:-inset-y-[13px]"
        />
      </div>
      {toggleError ? (
        <p role="alert" className="text-xs font-medium text-destructive">
          {toggleError}
        </p>
      ) : null}

      <form
        className="flex min-w-0 flex-col gap-1.5"
        onSubmit={(event) => {
          event.preventDefault()
          const value = cron.trim() === '' ? null : cron
          saveCron.mutate(value)
        }}
      >
        <label
          htmlFor={cronInputId}
          className="text-xs leading-snug text-muted-foreground"
        >
          {t('jobs.card.cron')}
        </label>
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <Input
            id={cronInputId}
            value={cron}
            onChange={(event) => {
              setCron(event.target.value)
              saveCron.reset()
            }}
            placeholder={t('jobs.card.cronPlaceholder')}
            aria-label={t('jobs.card.cronSchedule', { name: job.nome })}
            aria-describedby={cronHintId}
            aria-invalid={cronError ? true : undefined}
            className="w-full sm:flex-1 sm:h-[34px]"
          />
          <Button
            type="submit"
            variant="outline"
            size="sm"
            className="w-full sm:h-[34px] sm:w-auto"
            disabled={saveCron.isPending}
          >
            {saveCron.isPending
              ? t('common.action.saving')
              : t('jobs.card.saveSchedule')}
          </Button>
        </div>
        <p
          id={cronHintId}
          className="text-xs leading-snug text-muted-foreground"
        >
          {t('jobs.card.cronHint')}
        </p>
        {cronError ? (
          <p
            role="alert"
            className="flex items-start gap-1.5 text-xs leading-snug font-medium text-destructive"
          >
            <TriangleAlert className="mt-px size-[13px] shrink-0" aria-hidden />
            <span>{cronError}</span>
          </p>
        ) : null}
        {saveCron.isSuccess ? (
          <p role="status" className="text-xs text-muted-foreground">
            {t('jobs.card.scheduleSaved')}
          </p>
        ) : null}
      </form>

      <p className="text-xs leading-[1.4] text-muted-foreground tabular-nums">
        {nextRunText(job, locale, t)}
      </p>
    </section>
  )
}

function JobDetailsContent({
  job,
  onRun,
  isMobile,
}: {
  job: JobDefinition
  onRun: (job: JobDefinition, opener?: HTMLElement | null) => void
  isMobile: boolean
}) {
  const t = useT()
  const category = categoryOf(job)
  const lastLabel = job.running
    ? isQueued(job)
      ? t('jobs.sheet.queued')
      : t('jobs.sheet.runningNow')
    : t('jobs.sheet.lastRun')

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-start justify-between gap-3 border-b border-border px-4 pt-3.5 pb-2.5">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs font-semibold tracking-[0.04em] text-muted-foreground uppercase">
            <CategoryIcon category={category} className="size-3.5 shrink-0" />
            <span>{t(categoryLabel(category))}</span>
            <span aria-hidden>·</span>
            <code className="font-sans text-xs font-normal tracking-normal normal-case">
              {job.id}
            </code>
          </div>
          <SheetTitle className="mt-1 font-heading text-[17px] leading-snug font-semibold tracking-[-0.01em] break-words">
            {job.nome}
          </SheetTitle>
          <SheetDescription className="sr-only">
            {t('jobs.sheet.description', { name: job.nome })}
          </SheetDescription>
        </div>
        <SheetClose asChild>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="size-11 shrink-0 sm:size-8"
            aria-label={t('jobs.sheet.close')}
          >
            <X className="size-4" aria-hidden />
          </Button>
        </SheetClose>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="flex flex-col gap-3 px-4 pt-3 pb-5">
          {job.descricao ? (
            <p className="text-[13px] leading-relaxed break-words text-muted-foreground">
              {job.descricao}
            </p>
          ) : null}

          <section
            aria-label={lastLabel}
            className="flex min-w-0 flex-col gap-2"
          >
            <h3 className="text-xs font-semibold tracking-[0.045em] text-muted-foreground uppercase">
              {lastLabel}
            </h3>
            <LastRunBlock job={job} />
          </section>

          {!isMobile ? (
            <RunNowAction job={job} onRun={onRun} className="w-full" />
          ) : null}

          <hr className="border-border" />

          <JobScheduleSection key={job.id} job={job} />

          <hr className="border-border" />

          <JobHistorySection jobId={job.id} />
        </div>
      </div>

      {isMobile ? (
        <div className="border-t border-border bg-card px-3.5 pt-2.5 pb-[calc(10px+env(safe-area-inset-bottom))]">
          <RunNowAction job={job} onRun={onRun} className="w-full" />
        </div>
      ) : null}
    </div>
  )
}

function JobDetailsSheet({
  job,
  open,
  onOpenChange,
  onRun,
  onCloseAutoFocus,
}: {
  job: JobDefinition | null
  open: boolean
  onOpenChange: (open: boolean) => void
  onRun: (job: JobDefinition, opener?: HTMLElement | null) => void
  onCloseAutoFocus: (event: Event) => void
}) {
  const isMobile = useIsMobile()
  if (!job) {
    return null
  }
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side={isMobile ? 'bottom' : 'right'}
        showCloseButton={false}
        className={cn(
          'flex w-full flex-col gap-0 overflow-hidden border-border bg-card p-0 sm:max-w-[460px]!',
          isMobile && 'max-h-[92dvh] rounded-t-2xl',
        )}
        onCloseAutoFocus={onCloseAutoFocus}
      >
        <JobDetailsContent job={job} onRun={onRun} isMobile={isMobile} />
      </SheetContent>
    </Sheet>
  )
}

function StatsSummary({ scope }: { scope: JobDefinition[] }) {
  const t = useT()
  const counts = {
    running: 0,
    queued: 0,
    failed: 0,
    paused: 0,
    scheduled: 0,
  }
  for (const job of scope) {
    if (isRunning(job)) {
      counts.running += 1
    } else if (isQueued(job)) {
      counts.queued += 1
    } else if (job.last_status === 'error') {
      counts.failed += 1
    } else if (!job.enabled) {
      counts.paused += 1
    } else {
      counts.scheduled += 1
    }
  }
  const parts = (
    ['running', 'queued', 'failed', 'scheduled', 'paused'] as const
  )
    .filter((key) => counts[key] > 0)
    .map((key) =>
      t(pluralKey(`jobs.summary.${key}`, counts[key]), { n: counts[key] }),
    )
  return (
    <span
      role="status"
      aria-live="polite"
      className="text-xs leading-[1.4] text-muted-foreground tabular-nums"
    >
      {parts.join(' · ')}
    </span>
  )
}

function JobFilters({
  filter,
  onChange,
  scope,
}: {
  filter: JobFilter
  onChange: (filter: JobFilter) => void
  scope: JobDefinition[]
}) {
  const t = useT()
  const chips: { id: JobFilter; label: string }[] = [
    { id: 'all', label: t('jobs.categories.all') },
    ...CATEGORY_ORDER.map((category) => ({
      id: category as JobFilter,
      label: t(categoryShortLabel(category)),
    })),
  ]

  return (
    <div className="mt-3 flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
      <div
        role="group"
        aria-label={t('jobs.categories.label')}
        className="flex w-full flex-nowrap items-center gap-1.5 overflow-x-auto pb-0.5 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden md:w-auto md:flex-wrap"
      >
        {chips.map((chip) => {
          const active = filter === chip.id
          return (
            <button
              key={chip.id}
              type="button"
              aria-pressed={active}
              onClick={() => onChange(chip.id)}
              className={cn(
                'inline-flex h-11 shrink-0 items-center gap-1 rounded-full border px-2.5 text-xs leading-none font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-3 focus-visible:ring-ring sm:h-8',
                active
                  ? 'border-primary bg-primary font-semibold text-primary-foreground'
                  : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
              )}
            >
              {active ? <Check className="size-3" aria-hidden /> : null}
              {chip.label}
            </button>
          )
        })}
      </div>
      <StatsSummary scope={scope} />
    </div>
  )
}

function RunJobDialog({
  job,
  open,
  onOpenChange,
  onRun,
  pending,
  error,
  onCloseAutoFocus,
}: {
  job: JobDefinition | null
  open: boolean
  onOpenChange: (open: boolean) => void
  onRun: () => void
  pending: boolean
  error: string | null
  onCloseAutoFocus: (event: Event) => void
}) {
  const t = useT()
  const duration = job ? formatarDuracaoMS(job.last_duration_ms) : null
  return (
    <AlertDialog
      open={open && Boolean(job)}
      onOpenChange={(next) => {
        if (!pending) {
          onOpenChange(next)
        }
      }}
    >
      <AlertDialogContent onCloseAutoFocus={onCloseAutoFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {job ? t('jobs.card.runNowConfirmTitle', { name: job.nome }) : ''}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {duration
              ? t('jobs.card.runNowConfirmDescription', { duration })
              : t('jobs.card.runNowConfirmDescriptionUnknown')}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {error ? (
          <p
            role="alert"
            className="flex items-start gap-1.5 text-sm font-medium text-destructive"
          >
            <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
            <span>{error}</span>
          </p>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>
            {t('common.action.cancel')}
          </AlertDialogCancel>
          <Button
            type="button"
            disabled={pending}
            onClick={(event) => {
              event.preventDefault()
              onRun()
            }}
          >
            {pending ? (
              <LoaderCircle className="animate-spin" aria-hidden />
            ) : (
              <Play aria-hidden />
            )}
            {pending ? t('jobs.card.starting') : t('jobs.card.runNowConfirm')}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export function JobsBoard({ jobs }: { jobs: JobDefinition[] }) {
  const t = useT()
  const qc = useQueryClient()
  const [filter, setFilter] = useState<JobFilter>('all')
  const [sheetJobId, setSheetJobId] = useState<string | null>(null)
  const [sheetOpen, setSheetOpen] = useState(false)
  const sheetOpenerRef = useRef<HTMLElement | null>(null)
  const runOpenerRef = useRef<HTMLElement | null>(null)
  const [runTarget, setRunTarget] = useState<JobDefinition | null>(null)
  const runMutation = useMutation({
    mutationFn: (jobId: string) => runJob(jobId),
    onSuccess: (_data, jobId) => {
      invalidateJobs(qc)
      qc.invalidateQueries({ queryKey: ['job', jobId, 'executions'] })
      setRunTarget(null)
      runMutation.reset()
    },
  })

  const activeJob =
    jobs.find((job) => isRunning(job)) ??
    jobs.find((job) => job.running) ??
    null
  const scope =
    filter === 'all' ? jobs : jobs.filter((job) => categoryOf(job) === filter)
  const cards = scope.filter((job) => job.id !== activeJob?.id)
  const activeInScope =
    activeJob !== null && (filter === 'all' || categoryOf(activeJob) === filter)
  const selectedJob = sheetJobId
    ? (jobs.find((job) => job.id === sheetJobId) ?? null)
    : null
  const runError =
    runMutation.error instanceof ApiError
      ? runMutation.error.message
      : runMutation.error instanceof Error
        ? runMutation.error.message
        : null

  const openSheet = (job: JobDefinition, opener?: HTMLElement | null) => {
    sheetOpenerRef.current =
      opener ??
      (document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null)
    setSheetJobId(job.id)
    setSheetOpen(true)
  }
  const requestRun = (job: JobDefinition, opener?: HTMLElement | null) => {
    runOpenerRef.current =
      opener ??
      (document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null)
    runMutation.reset()
    setRunTarget(job)
  }

  return (
    <>
      {activeJob ? (
        <ActiveRunBanner job={activeJob} onOpen={openSheet} />
      ) : (
        <QueueIdleBanner />
      )}

      <JobFilters filter={filter} onChange={setFilter} scope={scope} />

      {cards.length > 0 ? (
        <div className="mt-3 grid grid-cols-1 items-stretch gap-3 md:grid-cols-2">
          {cards.map((job) => (
            <JobCard
              key={job.id}
              job={job}
              onOpen={openSheet}
              onRun={requestRun}
            />
          ))}
        </div>
      ) : (
        <div
          role="status"
          className="mt-3 flex min-h-56 flex-col items-center justify-center gap-1 rounded-xl border border-dashed border-border p-7 text-center"
        >
          <p className="text-sm font-medium">
            {activeInScope
              ? t('jobs.board.emptyTitleOther')
              : t('jobs.board.emptyTitle')}
          </p>
          <p className="text-xs text-muted-foreground">
            {activeInScope
              ? t('jobs.board.emptyDescriptionOther')
              : t('jobs.board.emptyDescription')}
          </p>
        </div>
      )}

      <JobDetailsSheet
        job={selectedJob}
        open={sheetOpen}
        onOpenChange={(open) => {
          setSheetOpen(open)
          if (!open) {
            setSheetJobId(null)
          }
        }}
        onRun={requestRun}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          sheetOpenerRef.current?.focus({ preventScroll: true })
          sheetOpenerRef.current = null
        }}
      />

      <RunJobDialog
        job={runTarget}
        open={runTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setRunTarget(null)
            runMutation.reset()
          }
        }}
        pending={runMutation.isPending}
        error={runError}
        onRun={() => {
          if (runTarget) {
            runMutation.mutate(runTarget.id)
          }
        }}
        onCloseAutoFocus={(event) => {
          const opener = runOpenerRef.current
          runOpenerRef.current = null
          if (
            opener &&
            opener.isConnected &&
            !(opener instanceof HTMLButtonElement && opener.disabled)
          ) {
            event.preventDefault()
            opener.focus({ preventScroll: true })
          }
        }}
      />
    </>
  )
}
