import { useQuery } from '@tanstack/react-query'
import { Badge } from '@/components/ui/badge'
import { entityFilesQueryOptions } from '@/lib/queries'
import type { MediaFile } from '@/lib/api'
import {
  chipsDoArquivo,
  descreverAudio,
  descreverLegenda,
  linhaGeral,
} from '@/lib/mediainfo'
import { ErrorState, LoadingState } from '@/components/query-states'
import { useT } from '@/lib/i18n'

// File name from the full path (basename), tolerant of `/` and `\`.
function nomeArquivo(path: string): string {
  const partes = path.split(/[/\\]/)
  return partes[partes.length - 1] || path
}

// Lists the files of the entity with the mediainfo formatted readably
// (resolution · codec · HDR · channels, audio/subtitle tracks, duration, size),
// plus edition/part and state (present/missing).
export function MediaInfoTable({ entityId }: { entityId: string }) {
  const t = useT()
  const { data, isPending, isError, error } = useQuery(
    entityFilesQueryOptions(entityId),
  )

  // Number of versions (issue #152): the largest group the answer reports, so a
  // two-version movie says "2", not "2 files".
  const versoes = (data?.items ?? []).reduce(
    (maior, f) => Math.max(maior, f.version_total ?? 0),
    0,
  )

  if (isPending) {
    return <LoadingState label={t('media.files.loading')} />
  }
  if (isError) {
    return (
      <ErrorState
        title={t('media.files.loadError')}
        message={error instanceof Error ? error.message : undefined}
      />
    )
  }
  if (data.items.length === 0) {
    return (
      <p className="py-6 text-sm text-muted-foreground">
        {t('media.files.empty')}
      </p>
    )
  }

  return (
    <div className="flex flex-col gap-3">
      {/* A movie with versions is ONE movie (ADR-0050): say it above the list, so the
          N rows below read as alternatives instead of N unrelated files. */}
      {versoes > 1 ? (
        <p className="text-sm text-muted-foreground">
          {t('media.files.versionsCount', { n: versoes })}
        </p>
      ) : null}
      <ul className="flex flex-col gap-3">
        {data.items.map((file) => (
          <FileRow key={file.id} file={file} />
        ))}
      </ul>
    </div>
  )
}

function FileRow({ file }: { file: MediaFile }) {
  const t = useT()
  const chips = chipsDoArquivo(file.mediainfo)
  const geral = linhaGeral(file.mediainfo)
  const audios = file.mediainfo?.audio ?? []
  const legendas = file.mediainfo?.subtitle ?? []
  // A label only MEANS something when there is another version to tell it apart from
  // (#152, ADR-0050). A single file whose name carries a suffix ("… - 1080p 10.1 Mbps")
  // is not "version 1 of 1": it is one file, and a version badge there is noise.
  const temVersoes = (file.version_total ?? 0) > 1

  return (
    <li className="flex flex-col gap-2 rounded-xl bg-card p-4 ring-1 ring-foreground/10">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="min-w-0 truncate font-medium" title={file.path}>
          {nomeArquivo(file.path)}
        </span>
        <div className="flex shrink-0 gap-1">
          {temVersoes && file.version_label ? (
            <Badge variant="outline">{file.version_label}</Badge>
          ) : null}
          {temVersoes &&
          file.version_rank !== null &&
          file.version_total !== null ? (
            <Badge variant="secondary">
              {t('media.files.version', {
                rank: file.version_rank,
                total: file.version_total,
              })}
            </Badge>
          ) : null}
          {temVersoes && file.is_default_version ? (
            <Badge variant="secondary">{t('media.files.defaultVersion')}</Badge>
          ) : null}
          {file.edition ? (
            <Badge variant="outline">{file.edition}</Badge>
          ) : null}
          {file.part_no !== null ? (
            <Badge variant="outline">
              {t('media.files.part', { n: file.part_no })}
            </Badge>
          ) : null}
          {file.state === 'missing' ? (
            <Badge variant="destructive">{t('media.files.missing')}</Badge>
          ) : (
            <Badge variant="secondary">{t('media.files.present')}</Badge>
          )}
        </div>
      </div>

      {chips.length > 0 ? (
        <p className="text-sm">{chips.join(' · ')}</p>
      ) : (
        <p className="text-sm text-muted-foreground">
          {t('media.files.noTechnicalInfo')}
        </p>
      )}

      {geral.length > 0 ? (
        <p className="text-xs text-muted-foreground">{geral.join(' · ')}</p>
      ) : null}

      {audios.length > 0 ? (
        <p className="text-xs text-muted-foreground">
          <span className="font-medium">{t('media.files.audio')}</span>{' '}
          {audios.map((a) => descreverAudio(a)).join(' / ')}
        </p>
      ) : null}

      {legendas.length > 0 ? (
        <p className="text-xs text-muted-foreground">
          <span className="font-medium">{t('media.files.subtitles')}</span>{' '}
          {legendas.map((s) => descreverLegenda(s)).join(' / ')}
        </p>
      ) : null}
    </li>
  )
}
