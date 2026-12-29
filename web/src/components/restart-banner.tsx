import { LoaderCircle, TriangleAlert } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useT } from '@/lib/i18n'
import type { RestartFlow } from '@/lib/use-restart-flow'

// Restart-required banner shared by the Plugins list and detail screens. It
// also renders the "Restarting application…" state and the failure/retry box
// of the shared `useRestartFlow` hook (so an automatic restart triggered by
// enable/disable animation is shown in the same place as the manual one).
export function RestartBanner({
  restartRequired,
  flow,
}: {
  restartRequired: boolean
  flow: RestartFlow
}) {
  const t = useT()

  if (flow.state === 'restarting') {
    return (
      <div
        role="status"
        data-testid="restart-progress"
        className="mb-4 flex items-center gap-2 rounded-xl border border-border bg-card p-4 text-sm"
      >
        <LoaderCircle className="size-4 animate-spin" aria-hidden />
        <span>{t('plugins.restart.restarting')}</span>
      </div>
    )
  }

  if (flow.state === 'failed') {
    return (
      <div
        role="alert"
        data-testid="restart-failed"
        className="mb-4 flex flex-col gap-2 rounded-xl border border-destructive/40 bg-destructive/10 p-4 text-sm"
      >
        <div className="flex items-start gap-2">
          <TriangleAlert
            className="mt-0.5 size-4 shrink-0 text-destructive"
            aria-hidden
          />
          <div className="flex flex-col gap-1">
            <p className="font-medium text-destructive">
              {t('plugins.restart.failed')}
            </p>
            {flow.error instanceof Error ? (
              <p className="text-muted-foreground">{flow.error.message}</p>
            ) : null}
          </div>
        </div>
        <div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => void flow.restart()}
          >
            {t('plugins.restart.now')}
          </Button>
        </div>
      </div>
    )
  }

  if (!restartRequired) {
    return null
  }

  return (
    <div
      role="status"
      data-testid="restart-required-banner"
      className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 text-sm"
    >
      <div className="flex items-start gap-2">
        <TriangleAlert
          className="mt-0.5 size-4 shrink-0 text-amber-700 dark:text-amber-400"
          aria-hidden
        />
        <div className="flex flex-col gap-0.5">
          <p className="font-medium">{t('plugins.restart.title')}</p>
          <p className="text-muted-foreground">{t('plugins.restart.body')}</p>
        </div>
      </div>
      <Button type="button" onClick={() => void flow.restart()}>
        {t('plugins.restart.now')}
      </Button>
    </div>
  )
}
