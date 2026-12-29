import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { TriangleAlert } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { ListaScreen } from '@/components/query-states'
import { PluginStatusBadge } from '@/components/plugin-status-badge'
import { RestartBanner } from '@/components/restart-banner'
import { pluginsQueryOptions } from '@/lib/queries'
import { useT } from '@/lib/i18n'
import type { PluginSummary } from '@/lib/api'
import { useRestartFlow, type RestartFlowOptions } from '@/lib/use-restart-flow'

// Route `/dashboard/plugins` (ADR-0062): inventory of installed plugins plus
// discovered/invalid directories. The admin warning about trusting a plugin
// binary and the restart-required banner are part of the screen so a fresh
// visit can never miss them.
export interface PluginsScreenProps {
  restartFlowOptions?: RestartFlowOptions
}

export function PluginsScreen({ restartFlowOptions }: PluginsScreenProps = {}) {
  const t = useT()
  const { data, isPending, isError, error, refetch } =
    useQuery(pluginsQueryOptions)
  const restartFlow = useRestartFlow(restartFlowOptions)

  return (
    <ListaScreen
      title={t('plugins.list.title')}
      subtitle={t('plugins.list.subtitle')}
      actions={
        <Link
          to="/dashboard/integrations"
          className="inline-flex items-center gap-1 rounded-md border border-border px-3 py-1.5 text-sm text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {t('plugins.list.legacyLink')}
        </Link>
      }
      banner={
        <>
          <div
            role="note"
            data-testid="plugins-admin-warning"
            className="mb-4 flex items-start gap-3 rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 text-sm"
          >
            <TriangleAlert
              className="mt-0.5 size-4 shrink-0 text-amber-700 dark:text-amber-400"
              aria-hidden
            />
            <div className="flex flex-col gap-1">
              <p className="font-medium">{t('plugins.warnings.title')}</p>
              <p className="text-muted-foreground">
                {t('plugins.warnings.body')}
              </p>
            </div>
          </div>
          {data ? (
            <RestartBanner
              restartRequired={data.restart_required}
              flow={restartFlow}
            />
          ) : null}
          {data?.plugins_dir ? (
            <p className="mb-3 break-all text-xs text-muted-foreground">
              {t('plugins.list.pluginsDir', { dir: data.plugins_dir })}
            </p>
          ) : null}
        </>
      }
      isPending={isPending}
      isError={isError}
      error={error}
      itens={data?.plugins ?? []}
      textos={{
        loading: t('plugins.list.loading'),
        loadError: t('plugins.list.loadFailed'),
        emptyTitle: t('plugins.list.emptyTitle'),
        emptyDescription: t('plugins.list.emptyDescription'),
      }}
      listaClassName="grid gap-3 sm:grid-cols-2"
      onRetry={() => void refetch()}
      renderItem={(plugin) => <PluginCard key={plugin.id} plugin={plugin} />}
    />
  )
}

function PluginCard({ plugin }: { plugin: PluginSummary }) {
  const t = useT()

  return (
    <li>
      <Link
        to="/dashboard/plugins/$id"
        params={{ id: plugin.id }}
        className="flex h-full flex-col gap-2 rounded-xl border border-border bg-card p-4 ring-1 ring-transparent transition-colors hover:ring-foreground/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-medium">{plugin.name || plugin.id}</span>
          <span className="text-xs text-muted-foreground">
            {t('plugins.list.version', { version: plugin.version })}
          </span>
        </div>
        <p className="text-sm text-muted-foreground">{plugin.description}</p>
        <div className="mt-auto flex flex-wrap items-center gap-1.5">
          <PluginStatusBadge status={plugin.status} />
          {plugin.configured ? (
            <Badge className="border-transparent bg-emerald-700 text-white">
              {t('plugins.list.configured')}
            </Badge>
          ) : null}
          <Badge variant="outline">
            {plugin.builtin
              ? t('plugins.badge.builtin')
              : t('plugins.badge.external')}
          </Badge>
        </div>
        {plugin.error ? (
          <p className="text-xs text-destructive">{plugin.error}</p>
        ) : null}
      </Link>
    </li>
  )
}
