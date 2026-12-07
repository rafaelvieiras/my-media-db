import type { MediaFile, Source } from '@/lib/api'

// Pure helpers of the "Files" panel of the entity (no React): they are here, and not in
// the component file, so the component file only exports components (fast refresh) and
// so they can be tested on their own.
//
// The panel shows the REAL shape of the disk: a folder tree per library root, with the
// files hanging off the folder that holds them. The catalog is a cache of the disk, and
// the same work can sit in more than one root (`Videos/Filmes` and `media/Videos/Filmes`,
// `Series` and `Series Infantis`) — a flat table of basenames cannot say which folder a
// file belongs to, and the folder is what the owner has to look at when something is
// wrong.

// pastaDe returns the directory of a file (without the trailing name), tolerant of `/`
// and `\`.
export function pastaDe(path: string): string {
  const i = Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\'))
  return i > 0 ? path.slice(0, i) : ''
}

// nomeArquivo returns the last segment of a path.
export function nomeArquivo(path: string): string {
  const i = Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\'))
  return i >= 0 ? path.slice(i + 1) : path
}

// extensao returns the lowercase extension of a file (without the dot), or ''.
export function extensao(path: string): string {
  const nome = nomeArquivo(path)
  const i = nome.lastIndexOf('.')
  return i > 0 ? nome.slice(i + 1).toLowerCase() : ''
}

// fonteDa returns the library source that contains `pasta`, if any. The LONGEST root
// wins: a source nested inside another (rare, but possible) must beat its parent.
export function fonteDa(pasta: string, fontes: Source[]): Source | null {
  let melhor: Source | null = null
  for (const f of fontes) {
    const raiz = f.path.replace(/\/+$/, '')
    if (pasta === raiz || pasta.startsWith(`${raiz}/`)) {
      if (!melhor || raiz.length > melhor.path.length) {
        melhor = f
      }
    }
  }
  return melhor
}

// The kind of a file, decided by its extension. It is what the icon and the type
// grouping of the panel use: the extension is the only thing a catalog of an arbitrary
// library can trust (there is no mime type stored).
export type TipoArquivo =
  'video' | 'legenda' | 'nfo' | 'arte' | 'audio' | 'outro'

const TIPO_POR_EXTENSAO: Record<string, TipoArquivo> = {
  mkv: 'video',
  mp4: 'video',
  m4v: 'video',
  avi: 'video',
  wmv: 'video',
  mov: 'video',
  mpg: 'video',
  mpeg: 'video',
  ts: 'video',
  m2ts: 'video',
  webm: 'video',
  vob: 'video',
  iso: 'video',
  srt: 'legenda',
  ass: 'legenda',
  ssa: 'legenda',
  vtt: 'legenda',
  sub: 'legenda',
  idx: 'legenda',
  sup: 'legenda',
  nfo: 'nfo',
  jpg: 'arte',
  jpeg: 'arte',
  png: 'arte',
  webp: 'arte',
  gif: 'arte',
  bmp: 'arte',
  tbn: 'arte',
  mp3: 'audio',
  flac: 'audio',
  m4a: 'audio',
  ogg: 'audio',
  opus: 'audio',
  wav: 'audio',
  ape: 'audio',
}

export function tipoDoArquivo(path: string): TipoArquivo {
  return TIPO_POR_EXTENSAO[extensao(path)] ?? 'outro'
}

// ORDEM_DOS_TIPOS is the order the groups are listed in: the content first, the
// metadata after it, and the leftovers last. Never alphabetical — "arte" before "video"
// would put the poster above the film.
export const ORDEM_DOS_TIPOS: TipoArquivo[] = [
  'video',
  'legenda',
  'nfo',
  'arte',
  'audio',
  'outro',
]

// FsNode is one folder of the tree. `nome` is the last segment (what the row shows) and
// `caminho` is the full path (what the tooltip and the "where is this" question need).
export type FsNode = {
  nome: string
  caminho: string
  pastas: FsNode[]
  arquivos: MediaFile[]
}

// ordenarArquivos sorts a folder's files by type group and then by name, so the video
// sits on top and the subtitles of that video follow it.
export function ordenarArquivos(itens: MediaFile[]): MediaFile[] {
  return [...itens].sort((a, b) => {
    const ta = ORDEM_DOS_TIPOS.indexOf(tipoDoArquivo(a.path))
    const tb = ORDEM_DOS_TIPOS.indexOf(tipoDoArquivo(b.path))
    if (ta !== tb) {
      return ta - tb
    }
    return nomeArquivo(a.path).localeCompare(nomeArquivo(b.path))
  })
}

// agruparPorTipo breaks a folder's files into the type groups it actually has, in
// `ORDEM_DOS_TIPOS` order. Empty groups do not exist.
export function agruparPorTipo(
  itens: MediaFile[],
): { tipo: TipoArquivo; arquivos: MediaFile[] }[] {
  const ordenados = ordenarArquivos(itens)
  const grupos: { tipo: TipoArquivo; arquivos: MediaFile[] }[] = []
  for (const arquivo of ordenados) {
    const tipo = tipoDoArquivo(arquivo.path)
    const ultimo = grupos[grupos.length - 1]
    if (ultimo && ultimo.tipo === tipo) {
      ultimo.arquivos.push(arquivo)
    } else {
      grupos.push({ tipo, arquivos: [arquivo] })
    }
  }
  return grupos
}

// raizComum returns the deepest folder every path shares — the root to hang the tree from
// when no configured library covers the files (a library removed from the settings, a file
// scanned from a root the owner no longer has). Without it the tree would start at `/` and
// show `/media/antigo/Videos/Filmes/...` as four nested folders, which is noise, not a path.
export function raizComum(caminhos: string[]): string {
  if (caminhos.length === 0) {
    return ''
  }
  const pastas = caminhos.map((c) => pastaDe(c).replace(/\\/g, '/'))
  const primeira = pastas[0].split('/').filter(Boolean)
  let comum = primeira
  for (const pasta of pastas.slice(1)) {
    const partes = pasta.split('/').filter(Boolean)
    const ate = Math.min(comum.length, partes.length)
    let i = 0
    while (i < ate && comum[i] === partes[i]) {
      i++
    }
    comum = comum.slice(0, i)
  }
  if (comum.length === 0) {
    return ''
  }
  return `/${comum.join('/')}`
}

// montarArvore builds the folder tree of ONE library root. `raiz` is the root path
// (a library source, or '' for files whose library is unknown): the tree below it is
// the real hierarchy of the disk, and a file that sits directly in the root hangs off
// the root node itself.
//
// A folder that holds no file does not exist — the tree is built from the paths, never
// from a listing of the disk, because the catalog only knows what it scanned.
export function montarArvore(itens: MediaFile[], raiz: string): FsNode {
  const prefixo = raiz.replace(/\/+$/, '')
  const no: FsNode = {
    nome: prefixo ? nomeArquivo(prefixo) : '',
    caminho: prefixo,
    pastas: [],
    arquivos: [],
  }
  // Index of the folders already created, by full path — building 600 files of a season
  // must not walk the tree from the root for every one of them.
  const indice = new Map<string, FsNode>([[prefixo, no]])

  for (const arquivo of itens) {
    const pasta = pastaDe(arquivo.path)
    const relativo =
      prefixo && pasta.startsWith(prefixo) ? pasta.slice(prefixo.length) : pasta
    const partes = relativo.split(/[\\/]/).filter(Boolean)
    let atual = no
    for (const parte of partes) {
      const caminho = atual.caminho ? `${atual.caminho}/${parte}` : parte
      let filho = indice.get(caminho)
      if (!filho) {
        filho = { nome: parte, caminho, pastas: [], arquivos: [] }
        indice.set(caminho, filho)
        atual.pastas.push(filho)
      }
      atual = filho
    }
    atual.arquivos.push(arquivo)
  }

  ordenarArvore(no)
  return no
}

// ordenarArvore sorts every level: folders alphabetically (case-insensitive, so
// "temporada 10" does not land before "temporada 2" for being lowercase) and files by
// type group. Locale-aware on purpose: the library is not ASCII.
function ordenarArvore(no: FsNode): void {
  no.pastas.sort((a, b) =>
    a.nome.localeCompare(b.nome, 'pt-BR', {
      numeric: true,
      sensitivity: 'base',
    }),
  )
  no.arquivos = ordenarArquivos(no.arquivos)
  for (const filho of no.pastas) {
    ordenarArvore(filho)
  }
}

// contarArquivos returns how many files hang below a node, including its subfolders.
// It is the number the folder row shows — the owner wants to know the size of the
// folder, not of its immediate children.
export function contarArquivos(no: FsNode): number {
  return (
    no.arquivos.length +
    no.pastas.reduce((total, filho) => total + contarArquivos(filho), 0)
  )
}

// todasAsPastas lists every folder below a node (including the node itself) — the set
// the "collapse all" control of a root fills, since the panel starts with every folder
// open.
export function todasAsPastas(no: FsNode): string[] {
  return [no.caminho, ...no.pastas.flatMap((filho) => todasAsPastas(filho))]
}
