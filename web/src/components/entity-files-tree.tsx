import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import {
  Captions,
  ChevronRight,
  File,
  FileCode2,
  Film,
  Folder,
  FolderOpen,
  HardDrive,
  Image as ImageIcon,
  Music,
  TriangleAlert,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { entityFilesQueryOptions, libraryQueryOptions } from '@/lib/queries'
import type { MediaFile } from '@/lib/api'
import {
  agruparPorTipo,
  contarArquivos,
  fonteDa,
  montarArvore,
  nomeArquivo,
  pastaDe,
  raizComum,
  todasAsPastas,
  type FsNode,
  type TipoArquivo,
} from '@/lib/files-tree'
import {
  chipsDoArquivo,
  descreverAudio,
  descreverLegenda,
  formatarTamanho,
  linhaGeral,
} from '@/lib/mediainfo'
import { ErrorState, LoadingState } from '@/components/query-states'
import { useT } from '@/lib/i18n'

// EntityFilesTree is the "Files" panel of the entity: the folder TREE of the disk, one
// section per library root, with the files hanging off the folder that actually holds
// them.
//
// Why a tree and not a table: the catalog is a cache of the disk, and the same work can
// sit in more than one root (`Videos/Filmes` and `media/Videos/Filmes`, `Series` and
// `Series Infantis`). A table of basenames cannot tell those apart, and it grows to a
// page of repeated technical paragraphs. Here each file is ONE line (the technical facts
// the owner reads at a glance) and the rest of its metadata opens on demand, contained
// in the folder it belongs to.

const ICONE_DO_TIPO: Record<TipoArquivo, typeof Film> = {
  video: Film,
  legenda: Captions,
  nfo: FileCode2,
  arte: ImageIcon,
  audio: Music,
  outro: File,
}

// COR_DO_TIPO gives the icon a quiet hierarchy: the content stands out, the metadata
// behind it recedes. It never carries meaning alone (the name and the group do).
const COR_DO_TIPO: Record<TipoArquivo, string> = {
  video: 'text-foreground',
  legenda: 'text-sky-600 dark:text-sky-400',
  nfo: 'text-amber-600 dark:text-amber-400',
  arte: 'text-violet-600 dark:text-violet-400',
  audio: 'text-emerald-600 dark:text-emerald-400',
  outro: 'text-muted-foreground',
}

// padraoAberto decides, for a folder nobody touched, whether it starts open: the first
// level below the root opens (it is the folder the owner came to see), anything deeper
// starts closed. One rule for every entity — a size-based rule made two seasons of the same
// series open differently, which reads as a bug. "Expand all" of the root is one click away.
//
// `nivel` is the EFFECTIVE depth: a folder that is the only way down (no file of its own, one
// subfolder) does not count as a level, so `Filmes › Dune (2021)` shows its file instead of
// making the owner click through a corridor of folders.
function padraoAberto(nivel: number): boolean {
  return nivel <= 1
}

// eloDeCorredor says whether the folder is just a step in a single chain (see above).
function eloDeCorredor(no: FsNode): boolean {
  return no.arquivos.length === 0 && no.pastas.length === 1
}

export function EntityFilesTree({ entityId }: { entityId: string }) {
  const t = useT()
  const arquivos = useQuery(entityFilesQueryOptions(entityId))
  // As fontes são um extra: sem elas a árvore continua correta (só não diz a
  // biblioteca). Por isso a falha é silenciosa — `?? []`.
  const fontesQuery = useQuery(libraryQueryOptions)
  const fontes = fontesQuery.data?.items ?? []
  // A folder starts OPEN when it is one level below the root or when it is small
  // (PADRAO_ABERTO): the panel answers "where is this file", so a movie folder shows its
  // files without a click, while a series with 20 seasons of 30 episodes shows the seasons
  // and not a 6-thousand-pixel page. `escolhas` holds only what the owner decided, so the
  // rule above still applies to the folders nobody touched.
  const [escolhas, setEscolhas] = useState<Map<string, boolean>>(
    () => new Map(),
  )

  const secoes = useMemo(() => {
    const itens = arquivos.data?.items ?? []
    const porRaiz = new Map<string, MediaFile[]>()
    for (const arquivo of itens) {
      const raiz = (fonteDa(pastaDe(arquivo.path), fontes)?.path ?? '').replace(
        /\/+$/,
        '',
      )
      const atual = porRaiz.get(raiz)
      if (atual) {
        atual.push(arquivo)
      } else {
        porRaiz.set(raiz, [arquivo])
      }
    }
    return [...porRaiz.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([chave, lista]) => {
        // Sem biblioteca que cubra os arquivos, a raiz da árvore é a pasta que todos
        // compartilham: melhor um `Filmes/` do que quatro níveis de caminho absoluto.
        const raiz = chave || raizComum(lista.map((a) => a.path))
        return {
          raiz,
          semBiblioteca: chave === '',
          total: lista.length,
          arvore: montarArvore(lista, raiz),
        }
      })
  }, [arquivos.data, fontes])

  const alternar = (caminho: string, abertaAgora: boolean) => {
    setEscolhas((atual) => {
      const proximo = new Map(atual)
      proximo.set(caminho, !abertaAgora)
      return proximo
    })
  }

  // A árvore depende das raízes das bibliotecas: sem elas, mostrar a lista de arquivos
  // seria mostrar a árvore errada e trocá-la um instante depois.
  if (arquivos.isPending || fontesQuery.isPending) {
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
    <div className="flex flex-col gap-3">
      {secoes.map((secao) => {
        // O nó da raiz não é uma linha (as filhas são), então ele fica fora do "recolher
        // tudo": o botão fala das pastas que o dono vê.
        const pastas = todasAsPastas(secao.arvore).filter(
          (p) => p !== secao.raiz,
        )
        const tudoFechado = pastas.every((p) => escolhas.get(p) === false)
        const rotulo = secao.raiz || t('media.files.noLibrary')
        return (
          <section
            key={secao.raiz || '(sem-biblioteca)'}
            data-testid="files-root"
            className="overflow-hidden rounded-xl bg-card ring-1 ring-foreground/10"
          >
            <header className="flex items-center gap-2 border-b border-foreground/10 bg-muted/40 px-3 py-1.5">
              <HardDrive
                className="size-3.5 shrink-0 text-muted-foreground"
                aria-hidden
              />
              {/* No celular, só a última pasta da raiz: o caminho inteiro
                  (`/media/antigo/Videos/Filmes`) truncado em `…/Vi` não diz nada. O
                  caminho completo fica no title e no cabeçalho largo. */}
              <span
                className="min-w-0 flex-1 truncate font-mono text-xs sm:hidden"
                title={rotulo}
              >
                {nomeArquivo(rotulo) || rotulo}
              </span>
              <span
                className="hidden min-w-0 flex-1 truncate font-mono text-xs sm:inline"
                title={rotulo}
              >
                {rotulo}
              </span>
              {secao.semBiblioteca ? (
                <Badge variant="outline" className="shrink-0">
                  {t('media.files.noLibrary')}
                </Badge>
              ) : null}
              <Badge variant="secondary" className="shrink-0">
                {secao.total === 1
                  ? t('media.files.oneFileInFolder')
                  : t('media.files.filesInFolder', { n: secao.total })}
              </Badge>
              {pastas.length > 0 ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="h-6 shrink-0 px-1.5 text-xs"
                  onClick={() =>
                    setEscolhas((atual) => {
                      const proximo = new Map(atual)
                      for (const pasta of pastas) {
                        proximo.set(pasta, tudoFechado)
                      }
                      return proximo
                    })
                  }
                >
                  {tudoFechado
                    ? t('media.files.expandAll')
                    : t('media.files.collapseAll')}
                </Button>
              ) : null}
            </header>
            <ul className="px-1.5 py-1">
              <ArquivosDaPasta arquivos={secao.arvore.arquivos} />
              {secao.arvore.pastas.map((filho) => (
                <NoDaPasta
                  key={filho.caminho}
                  no={filho}
                  nivel={1}
                  escolhas={escolhas}
                  alternar={alternar}
                />
              ))}
            </ul>
          </section>
        )
      })}
    </div>
  )
}

// NoDaPasta is one folder row plus, when open, its children indented behind a guide line
// — the shape every file manager uses, so the depth of a path is readable at a glance.
function NoDaPasta({
  no,
  nivel,
  escolhas,
  alternar,
}: {
  no: FsNode
  nivel: number
  escolhas: Map<string, boolean>
  alternar: (caminho: string, abertaAgora: boolean) => void
}) {
  const total = contarArquivos(no)
  const aberta = escolhas.get(no.caminho) ?? padraoAberto(nivel)
  const idLista = `pasta-${no.caminho.replace(/[^a-zA-Z0-9]+/g, '-')}`
  const Icone = aberta ? FolderOpen : Folder

  return (
    <li data-testid="files-folder">
      <button
        type="button"
        aria-expanded={aberta}
        aria-controls={idLista}
        onClick={() => alternar(no.caminho, aberta)}
        title={no.caminho}
        className="group flex w-full items-center gap-1.5 rounded-md px-1.5 py-0.5 text-left text-sm hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      >
        <ChevronRight
          className={cn(
            'size-3.5 shrink-0 text-muted-foreground transition-transform',
            aberta && 'rotate-90',
          )}
          aria-hidden
        />
        <Icone
          className="size-4 shrink-0 text-amber-500 dark:text-amber-400"
          aria-hidden
        />
        <span className="min-w-0 flex-1 truncate font-medium">{no.nome}</span>
        <span className="shrink-0 text-[11px] tabular-nums text-muted-foreground">
          {total}
        </span>
      </button>
      {aberta ? (
        <ul
          id={idLista}
          className="ml-[13px] flex flex-col border-l border-foreground/10 pl-1"
        >
          <ArquivosDaPasta arquivos={no.arquivos} />
          {no.pastas.map((filho) => (
            <NoDaPasta
              key={filho.caminho}
              no={filho}
              nivel={eloDeCorredor(no) ? nivel : nivel + 1}
              escolhas={escolhas}
              alternar={alternar}
            />
          ))}
        </ul>
      ) : null}
    </li>
  )
}

// ArquivosDaPasta lists the files a folder holds DIRECTLY, grouped by kind (video first,
// then the subtitles and the metadata that travel with it, the artwork and the rest). The
// group label only appears when the folder mixes kinds — a folder of one video and one
// subtitle does not need a taxonomy, it needs the two names.
function ArquivosDaPasta({ arquivos }: { arquivos: MediaFile[] }) {
  const t = useT()
  const grupos = agruparPorTipo(arquivos)
  if (grupos.length === 0) {
    return null
  }
  const mostrarRotulo = grupos.length > 1
  return (
    <>
      {grupos.map((grupo) => (
        <li key={grupo.tipo} className="flex flex-col">
          {mostrarRotulo ? (
            <p className="px-1.5 pt-1 pb-0.5 text-[10px] font-medium tracking-wide text-muted-foreground uppercase">
              {t(`media.files.fileType.${grupo.tipo}`)}
            </p>
          ) : null}
          <ul className="flex flex-col">
            {grupo.arquivos.map((file) => (
              <ArquivoLinha key={file.id} file={file} tipo={grupo.tipo} />
            ))}
          </ul>
        </li>
      ))}
    </>
  )
}

// ArquivoLinha is ONE line per file: icon, name, and the technical facts the owner reads
// without asking. Everything else (the full path, the tracks) opens below it, contained
// in a muted block — the panel stays short even when the folder holds a dozen files.
function ArquivoLinha({ file, tipo }: { file: MediaFile; tipo: TipoArquivo }) {
  const t = useT()
  const [aberto, setAberto] = useState(false)
  const Icone = ICONE_DO_TIPO[tipo]
  const nome = nomeArquivo(file.path)
  const tamanho = formatarTamanho(file.size)
  const chips = chipsDoArquivo(file.mediainfo)
  const geral = linhaGeral(file.mediainfo)
  const audios = file.mediainfo?.audio ?? []
  const legendas = file.mediainfo?.subtitle ?? []
  // Todo arquivo tem detalhe: o CAMINHO. Ele é o dado que responde "onde este arquivo
  // está", então não pode depender de o ffprobe ter preenchido a ficha técnica.
  const temDetalhe = file.path !== ''
  const idDetalhe = `arquivo-${file.id.replace(/[^a-zA-Z0-9]+/g, '-')}`

  return (
    <li data-testid="files-file" className="flex flex-col">
      <button
        type="button"
        aria-expanded={temDetalhe ? aberto : undefined}
        aria-controls={temDetalhe ? idDetalhe : undefined}
        onClick={() => (temDetalhe ? setAberto((v) => !v) : undefined)}
        title={file.path}
        className="flex w-full items-center gap-1.5 rounded-md px-1.5 py-0.5 text-left text-sm hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      >
        <Icone
          className={cn('size-4 shrink-0', COR_DO_TIPO[tipo])}
          aria-hidden
        />
        <span className="min-w-0 flex-1 truncate">{nome}</span>
        {chips.length > 0 ? (
          <span className="hidden shrink-0 text-[11px] text-muted-foreground sm:inline">
            {chips.slice(0, 4).join(' · ')}
          </span>
        ) : null}
        {file.state === 'missing' ? (
          <Badge variant="destructive" className="shrink-0 gap-1 text-[10px]">
            <TriangleAlert className="size-3" aria-hidden />
            {t('media.files.missing')}
          </Badge>
        ) : null}
        {tamanho ? (
          <span className="shrink-0 text-[11px] tabular-nums text-muted-foreground">
            {tamanho}
          </span>
        ) : null}
        {temDetalhe ? (
          <ChevronRight
            className={cn(
              'size-3 shrink-0 text-muted-foreground transition-transform',
              aberto && 'rotate-90',
            )}
            aria-hidden
          />
        ) : null}
      </button>
      {aberto && temDetalhe ? (
        <div
          id={idDetalhe}
          className="mt-0.5 mb-1 ml-5 flex flex-col gap-0.5 rounded-lg bg-muted/50 px-2 py-1.5 text-[11px] text-muted-foreground"
        >
          <p className="font-mono break-all">{file.path}</p>
          {geral.length > 0 ? <p>{geral.join(' · ')}</p> : null}
          {audios.length > 0 ? (
            <p>
              <span className="font-medium">{t('media.files.audio')}</span>{' '}
              {audios.map((a) => descreverAudio(a)).join(' / ')}
            </p>
          ) : null}
          {legendas.length > 0 ? (
            <p>
              <span className="font-medium">{t('media.files.subtitles')}</span>{' '}
              {legendas.map((s) => descreverLegenda(s)).join(' / ')}
            </p>
          ) : null}
          {!file.mediainfo ? <p>{t('media.files.noTechnicalInfo')}</p> : null}
        </div>
      ) : null}
    </li>
  )
}
