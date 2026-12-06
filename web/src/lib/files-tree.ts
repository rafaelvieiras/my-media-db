import type { MediaFile, Source } from '@/lib/api'

// Pure helpers of the "Files" panel of the entity (no React): they are here, and not in
// the component file, so the component file only exports components (fast refresh) and
// so they can be tested on their own.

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

// agruparPorPasta returns the folders in alphabetical order, each with its files
// ordered by name. A folder that holds no file does not exist: the key is the real
// directory of each file.
export function agruparPorPasta(
  itens: MediaFile[],
): { pasta: string; arquivos: MediaFile[] }[] {
  const porPasta = new Map<string, MediaFile[]>()
  for (const f of itens) {
    const p = pastaDe(f.path)
    const atual = porPasta.get(p)
    if (atual) {
      atual.push(f)
    } else {
      porPasta.set(p, [f])
    }
  }
  return [...porPasta.entries()]
    .map(([pasta, arquivos]) => ({
      pasta,
      arquivos: [...arquivos].sort((a, b) =>
        nomeArquivo(a.path).localeCompare(nomeArquivo(b.path)),
      ),
    }))
    .sort((a, b) => a.pasta.localeCompare(b.pasta))
}
