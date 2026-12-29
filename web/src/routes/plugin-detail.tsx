import { useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ErrorState, LoadingState } from '@/components/query-states'
import { PluginConfigForm } from '@/components/plugin-config-form'
import { PluginStatusBadge } from '@/components/plugin-status-badge'
import { RestartBanner } from '@/components/restart-banner'
import { ScreenHeader } from '@/components/screen-header'
import {
  ApiError,
  installPlugin,
  setPluginEnabled,
  uninstallPlugin,
} from '@/lib/api'
import { pluginDetailQueryOptions } from '@/lib/queries'
import { useT } from '@/lib/i18n'
import { useRestartFlow } from '@/lib/use-restart-flow'

// Route `/dashboard/plugins/$id` (ADR-0062): metadata, checksum, declared
// permissions, runtime state, schema-driven config form and lifecycle actions.
// Enable/disable changes need a restart: if the response carries
// `restart_required`, the in-app restart flow starts automatically. Install and
// uninstall leave the explicit "Restart now" banner instead.
export function PluginDetailScreen() {
  const t = useT()
  const queryClient = useQueryClient()
  const { id } = useParams({ from: '/dashboard/plugins/$id' })
  const { data, isPending, isError, error, refetch } = useQuery(
    pluginDetailQueryOptions(id),
  )
  const restart = useRestartFlow()
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [actionError, setActionError] = useState<unknown>(null)

  const installMutation = useMutation({
    mutationFn: () => installPlugin(id),
    onSuccess: (detail) => {
      setActionError(null)
      queryClient.setQueryData(['plugins', id], detail)
      void queryClient.invalidateQueries({ queryKey: ['plugins'] })
    },
    onError: (err) => setActionError(err),
  })

  const enableMutation = useMutation({
    mutationFn: (enabled: boolean) => setPluginEnabled(id, enabled),
    onSuccess: (detail) => {
      setActionError(null)
      queryClient.setQueryData(['plugins', id], detail)
      if (detail.restart_required) {
        // Lifecycle change: restart automatically and wait for health.
        void restart.restart()
      } else {
        void queryClient.invalidateQueries({ queryKey: ['plugins'] })
      }
    },
    onError: (err) => setActionError(err),
  })

  const uninstallMutation = useMutation({
    mutationFn: () => uninstallPlugin(id),
    onSuccess: () => {
      setActionError(null)
      setConfirmOpen(false)
      void queryClient.invalidateQueries({ queryKey: ['plugins'] })
    },
    onError: (err) => {
      setActionError(err)
      setConfirmOpen(false)
    },
  })

  const naoEncontrado = error instanceof ApiError && error.status === 404
  const ocupado =
    installMutation.isPending ||
    enableMutation.isPending ||
    uninstallMutation.isPending ||
    restart.state === 'restarting'
  const mensagemErroAcao =
    actionError instanceof Error
      ? actionError.message
      : actionError
        ? t('plugins.action.actionFailed')
        : null

  return (
    <main className="mx-auto max-w-3xl px-4 py-6">
      <Link
        to="/dashboard/plugins"
        className="mb-4 inline-flex items-center gap-1 rounded-sm text-sm text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <ArrowLeft className="size-4" aria-hidden />
        {t('plugins.detail.backToList')}
      </Link>

      {isPending ? (
        <LoadingState label={t('plugins.detail.loading')} />
      ) : isError || !data ? (
        <ErrorState
          title={
            naoEncontrado
              ? t('plugins.detail.notFoundTitle')
              : t('plugins.detail.loadFailed')
          }
          message={error instanceof Error ? error.message : undefined}
          onRetry={() => void refetch()}
        />
      ) : (
        <>
          <ScreenHeader
            title={data.name || data.id}
            subtitle={data.description}
          />

          <div className="mb-4 flex flex-wrap items-center gap-1.5">
            <PluginStatusBadge status={data.status} />
            {data.configured ? (
              <Badge className="border-transparent bg-emerald-700 text-white">
                {t('plugins.list.configured')}
              </Badge>
            ) : null}
            <Badge variant="outline">
              {data.builtin
                ? t('plugins.badge.builtin')
                : t('plugins.badge.external')}
            </Badge>
          </div>

          <div className="mb-4 flex flex-wrap items-center gap-2">
            {data.status === 'discovered' ? (
              <Button
                type="button"
                onClick={() => {
                  setActionError(null)
                  installMutation.mutate()
                }}
                disabled={ocupado}
              >
                {installMutation.isPending
                  ? t('plugins.action.installing')
                  : t('plugins.action.install')}
              </Button>
            ) : null}
            {data.installed && !data.builtin ? (
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  setActionError(null)
                  installMutation.mutate()
                }}
                disabled={ocupado}
              >
                {installMutation.isPending
                  ? t('plugins.action.installing')
                  : t('plugins.action.reinstall')}
              </Button>
            ) : null}
            {data.installed ? (
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  setActionError(null)
                  enableMutation.mutate(!data.enabled)
                }}
                disabled={ocupado}
              >
                {enableMutation.isPending
                  ? data.enabled
                    ? t('plugins.action.disabling')
                    : t('plugins.action.enabling')
                  : data.enabled
                    ? t('plugins.action.disable')
                    : t('plugins.action.enable')}
              </Button>
            ) : null}
            {data.installed && !data.builtin ? (
              <Button
                type="button"
                variant="destructive"
                onClick={() => {
                  setActionError(null)
                  setConfirmOpen(true)
                }}
                disabled={ocupado}
              >
                {t('plugins.action.uninstall')}
              </Button>
            ) : null}
          </div>

          {mensagemErroAcao ? (
            <p role="alert" className="mb-4 text-sm text-destructive">
              {mensagemErroAcao}
            </p>
          ) : null}

          <RestartBanner
            restartRequired={data.restart_required}
            flow={restart}
          />

          <section aria-labelledby="plugin-metadata-title" className="mb-6">
            <h2
              id="plugin-metadata-title"
              className="mb-2 font-heading text-lg font-semibold"
            >
              {t('plugins.detail.metadataTitle')}
            </h2>
            <dl className="grid grid-cols-1 gap-x-4 gap-y-2 text-sm sm:grid-cols-2">
              <CampoDetalhe label={t('plugins.detail.fields.version')}>
                {data.version}
              </CampoDetalhe>
              <CampoDetalhe label={t('plugins.detail.fields.protocol')}>
                {data.protocol}
              </CampoDetalhe>
              <CampoDetalhe label={t('plugins.detail.fields.type')}>
                {data.builtin
                  ? t('plugins.badge.builtin')
                  : t('plugins.badge.external')}
              </CampoDetalhe>
              <CampoDetalhe label={t('plugins.detail.fields.id')}>
                <span className="font-mono text-xs">{data.id}</span>
              </CampoDetalhe>
              <CampoDetalhe label={t('plugins.detail.fields.checksum')}>
                <span className="break-all font-mono text-xs">
                  {data.checksum || t('plugins.detail.fields.none')}
                </span>
              </CampoDetalhe>
              <CampoDetalhe label={t('plugins.detail.fields.capabilities')}>
                {data.capabilities.length > 0 ? (
                  <span className="flex flex-wrap gap-1">
                    {data.capabilities.map((cap) => (
                      <Badge key={cap} variant="outline">
                        {cap}
                      </Badge>
                    ))}
                  </span>
                ) : (
                  t('plugins.detail.fields.capabilitiesEmpty')
                )}
              </CampoDetalhe>
              {data.installed_at ? (
                <CampoDetalhe label={t('plugins.detail.fields.installedAt')}>
                  {data.installed_at}
                </CampoDetalhe>
              ) : null}
              {data.updated_at ? (
                <CampoDetalhe label={t('plugins.detail.fields.updatedAt')}>
                  {data.updated_at}
                </CampoDetalhe>
              ) : null}
            </dl>
          </section>

          <section aria-labelledby="plugin-runtime-title" className="mb-6">
            <h2
              id="plugin-runtime-title"
              className="mb-2 font-heading text-lg font-semibold"
            >
              {t('plugins.detail.runtimeTitle')}
            </h2>
            <dl className="grid grid-cols-1 gap-x-4 gap-y-2 text-sm sm:grid-cols-2">
              <CampoDetalhe label={t('plugins.detail.fields.status')}>
                <PluginStatusBadge status={data.status} />
              </CampoDetalhe>
              <CampoDetalhe label={t('plugins.detail.fields.restarts')}>
                {data.restarts}
              </CampoDetalhe>
              {data.started_at ? (
                <CampoDetalhe label={t('plugins.detail.fields.startedAt')}>
                  {data.started_at}
                </CampoDetalhe>
              ) : null}
              {data.error ? (
                <CampoDetalhe label={t('plugins.detail.fields.error')}>
                  <span className="text-destructive">{data.error}</span>
                </CampoDetalhe>
              ) : null}
              {data.last_error ? (
                <CampoDetalhe label={t('plugins.detail.fields.lastError')}>
                  <span className="text-destructive">{data.last_error}</span>
                </CampoDetalhe>
              ) : null}
            </dl>
          </section>

          <section aria-labelledby="plugin-permissions-title" className="mb-6">
            <h2
              id="plugin-permissions-title"
              className="mb-2 font-heading text-lg font-semibold"
            >
              {t('plugins.detail.permissionsTitle')}
            </h2>
            {data.permissions.length === 0 ? (
              <p className="text-sm text-muted-foreground">
                {t('plugins.detail.permissionsEmpty')}
              </p>
            ) : (
              <ul className="flex flex-col gap-2">
                {data.permissions.map((perm) => (
                  <li
                    key={perm.name}
                    className="rounded-lg border border-border p-3"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-mono text-sm font-medium">
                        {perm.name}
                      </span>
                      <Badge
                        variant={perm.granted ? 'default' : 'secondary'}
                        className={
                          perm.granted
                            ? 'border-transparent bg-emerald-700 text-white'
                            : undefined
                        }
                      >
                        {perm.granted
                          ? t('plugins.detail.permissionGranted')
                          : t('plugins.detail.permissionDeclared')}
                      </Badge>
                    </div>
                    {perm.description ? (
                      <p className="mt-1 text-sm text-muted-foreground">
                        {perm.description}
                      </p>
                    ) : null}
                  </li>
                ))}
              </ul>
            )}
            <p className="mt-2 text-xs text-muted-foreground">
              {t('plugins.detail.permissionsNote')}
            </p>
          </section>

          {data.installed ? (
            <section aria-labelledby="plugin-config-title">
              <h2
                id="plugin-config-title"
                className="mb-3 font-heading text-lg font-semibold"
              >
                {t('plugins.detail.configTitle')}
              </h2>
              {data.config_fields.length > 0 ? (
                <PluginConfigForm
                  key={`${data.id}:${data.checksum ?? ''}`}
                  id={data.id}
                  fields={data.config_fields}
                />
              ) : (
                <p className="text-sm text-muted-foreground">
                  {t('plugins.detail.configEmpty')}
                </p>
              )}
            </section>
          ) : null}

          <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>
                  {t('plugins.action.confirmUninstallTitle', {
                    name: data.name || data.id,
                  })}
                </AlertDialogTitle>
                <AlertDialogDescription>
                  {t('plugins.action.confirmUninstallDescription')}
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel disabled={uninstallMutation.isPending}>
                  {t('common.action.cancel')}
                </AlertDialogCancel>
                <AlertDialogAction
                  onClick={(e) => {
                    e.preventDefault()
                    uninstallMutation.mutate()
                  }}
                  disabled={uninstallMutation.isPending}
                >
                  {uninstallMutation.isPending
                    ? t('plugins.action.uninstalling')
                    : t('plugins.action.confirmUninstallAction')}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </>
      )}
    </main>
  )
}

function CampoDetalhe({
  label,
  children,
}: {
  label: string
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="break-words">{children}</dd>
    </div>
  )
}
