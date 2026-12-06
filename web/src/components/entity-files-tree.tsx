import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Folder, TriangleAlert } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { entityFilesQueryOptions, libraryQueryOptions } from '@/lib/queries'
import type { MediaFile } from '@/lib/api'
import { agruparPorPasta, fonteDa, nomeArquivo } from '@/lib/files-tree'
import {
  chipsDoArquivo,
  descreverAudio,
  descreverLegenda,
  formatarTamanho,
  linhaGeral,
} from '@/lib/mediainfo'
import { ErrorState, LoadingState } from '@/components/query-states'
import { useT } from '@/lib/i18n'

// EntityFilesTree is the "Files" panel of the entity: instead of a list of bare file
// names, it shows the FOLDER TREE the files actually live in.
//
// Why: the catalog is a cache of the disk, and the same work can sit in more than one
// root (`Videos/Filmes` and `media/Videos/Filmes`, `Series` and `Series Infantis`). A
// table that shows only the basename cannot tell those apart, and the owner cannot
// answer the two questions that matter when something is wrong: WHERE is this file, and
// which library does that folder belong to. Every row therefore carries the full path,
// and every folder carries the library source that contains it.

export function EntityFilesTree({ entityId }: { entityId: string }) {
  const t = useT()
  const arquivos = useQuery(entityFilesQueryOptions(entityId))
  // As fontes são um extra: sem elas a árvore continua correta (só não diz a
  // biblioteca). Por isso a falha é silenciosa — `?? []`.
  const fontes = useQuery(libraryQueryOptions).data?.items ?? []

  const grupos = useMemo(
    () => (arquivos.data ? agruparPorPasta(arquivos.data.items) : []),
    [arquivos.data],
  )

  if (arquivos.isPending) {
    return <LoadingState label={t('media.files.loading')} />
  }
  if (arquivos.isError) {
    return (
      <ErrorState
        title={t('media.files.loadError')}
        message={
          arquivos.error instanceof Error ? arquivos.error.message : undefined
        }
      />
    )
  }
  if (arquivos.data.items.length === 0) {
    return (
      <p className="py-6 text-sm text-muted-foreground">
        {t('media.files.empty')}
      </p>
    )
  }

  return (
    <div className="flex flex-col gap-4">
      {grupos.map((grupo) => {
        const fonte = grupo.pasta ? fonteDa(grupo.pasta, fontes) : null
        return (
          <section
            key={grupo.pasta || '(root)'}
            data-testid="files-folder"
            className="flex flex-col gap-2 rounded-xl bg-card ring-1 ring-foreground/10"
          >
            <header className="flex flex-wrap items-baseline gap-2 border-b border-foreground/10 p-3">
              <Folder
                className="size-4 shrink-0 text-muted-foreground"
                aria-hidden
              />
              {/* O caminho inteiro, quebrando linha em vez de truncar: é o dado que
                  diferencia pastas quase idênticas. */}
              <span className="min-w-0 flex-1 font-mono text-xs break-all">
                {grupo.pasta || t('media.files.otherFiles')}
              </span>
              {fonte ? (
                <Badge variant="outline" className="shrink-0">
                  {fonte.path}
                </Badge>
              ) : null}
              <Badge variant="secondary" className="shrink-0">
                {grupo.arquivos.length === 1
                  ? t('media.files.oneFileInFolder')
                  : t('media.files.filesInFolder', {
                      n: grupo.arquivos.length,
                    })}
              </Badge>
            </header>
            <ul className="flex flex-col gap-3 p-3 pt-0">
              {grupo.arquivos.map((file) => (
                <ArquivoLinha key={file.id} file={file} />
              ))}
            </ul>
          </section>
        )
      })}
    </div>
  )
}

function ArquivoLinha({ file }: { file: MediaFile }) {
  const t = useT()
  const chips = chipsDoArquivo(file.mediainfo)
  const geral = linhaGeral(file.mediainfo)
  const audios = file.mediainfo?.audio ?? []
  const legendas = file.mediainfo?.subtitle ?? []
  const nome = nomeArquivo(file.path)
  const tamanho = formatarTamanho(file.size)

  return (
    <li className="flex min-w-0 flex-col gap-1.5">
      <div className="flex flex-wrap items-center gap-2">
        <span className="min-w-0 flex-1 truncate font-medium" title={nome}>
          {nome}
        </span>
        {file.state === 'missing' ? (
          <Badge variant="destructive" className="shrink-0 gap-1">
            <TriangleAlert className="size-3" aria-hidden />
            {t('media.files.missing')}
          </Badge>
        ) : null}
        {tamanho ? (
          <span className="shrink-0 text-xs text-muted-foreground">
            {tamanho}
          </span>
        ) : null}
      </div>
      <p className="font-mono text-xs break-all text-muted-foreground">
        {file.path}
      </p>
      {chips.length > 0 ? <p className="text-sm">{chips.join(' · ')}</p> : null}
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
