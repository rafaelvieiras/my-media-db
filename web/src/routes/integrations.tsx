import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { TriangleAlert } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { ListaScreen } from '@/components/query-states'
import { integrationsQueryOptions } from '@/lib/queries'
import { useT } from '@/lib/i18n'
import type { IntegrationSummary } from '@/lib/api'

// Route `/dashboard/integrations` (second half of the Integrations
// epic — ADR-0023): lists the LEGACY integrations registered in the Registry
// (TheTVDB, AcoustID; TMDB and fanart.tv migrated to Plugins — ADR-0062/0063) with the
// `Configured`/`Not configured` badge already computed by the backend — the
// front never reimplements that rule, each provider has its own.
export function IntegrationsListScreen() {
  const t = useT()
  const { data, isPending, isError, error } = useQuery(integrationsQueryOptions)

  return (
    <ListaScreen
      title={t('settings.integrations.title')}
      subtitle={t('settings.integrations.subtitle')}
      banner={<IntegrationLegacyBanner />}
      isPending={isPending}
      isError={isError}
      error={error}
      itens={data ?? []}
      textos={{
        loading: t('settings.integrations.loading'),
        loadError: t('settings.integrations.loadFailed'),
        emptyTitle: t('settings.integrations.emptyTitle'),
        emptyDescription: t('settings.integrations.emptyDescription'),
      }}
      listaClassName="grid gap-3 sm:grid-cols-2"
      renderItem={(integracao) => (
        <IntegrationCard key={integracao.slug} integracao={integracao} />
      )}
    />
  )
}

// Legacy banner (ADR-0062/0063): integrations are no longer the home for new
// providers; the remaining ones (TheTVDB, AcoustID) stay configurable here
// until they migrate to plugins.
function IntegrationLegacyBanner() {
  const t = useT()
  return (
    <div
      role="note"
      data-testid="legacy-integrations-banner"
      className="mb-4 flex flex-wrap items-start justify-between gap-3 rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 text-sm"
    >
      <div className="flex items-start gap-2">
        <TriangleAlert
          className="mt-0.5 size-4 shrink-0 text-amber-700 dark:text-amber-400"
          aria-hidden
        />
        <div className="flex flex-col gap-0.5">
          <p className="font-medium">{t('plugins.legacy.title')}</p>
          <p className="text-muted-foreground">{t('plugins.legacy.body')}</p>
        </div>
      </div>
      <Link
        to="/dashboard/plugins"
        className="inline-flex items-center gap-1 rounded-md border border-border bg-background px-3 py-1.5 text-sm font-medium hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        {t('plugins.legacy.link')}
      </Link>
    </div>
  )
}

function IntegrationCard({ integracao }: { integracao: IntegrationSummary }) {
  const t = useT()

  return (
    <li>
      <Link
        to="/dashboard/integrations/$slug"
        params={{ slug: integracao.slug }}
        className="flex h-full flex-col gap-2 rounded-xl border border-border bg-card p-4 ring-1 ring-transparent transition-colors hover:ring-foreground/10"
      >
        <div className="flex items-center justify-between gap-2">
          <span className="font-medium">{integracao.nome}</span>
          {integracao.configurada ? (
            <Badge className="border-transparent bg-emerald-700 text-white">
              {t('settings.integrations.configured')}
            </Badge>
          ) : (
            <Badge variant="secondary">
              {t('settings.integrations.notConfigured')}
            </Badge>
          )}
        </div>
        <p className="text-sm text-muted-foreground">{integracao.descricao}</p>
      </Link>
    </li>
  )
}
