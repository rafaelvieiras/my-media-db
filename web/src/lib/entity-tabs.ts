// Sub-pages of the entity detail. A pure module (no React): the entity screen imports
// the list and the label of each panel.

// AbaId identifies a sub-page of the entity detail. The set is closed: the URL carries
// the id (`?tab=`), so an unknown value falls back to the main panel instead of opening
// a blank page.
export type AbaId = 'main' | 'cast' | 'seasons' | 'artwork' | 'files'

// abasDoTipo lists the panels a type actually has, in reading order. A movie has no
// seasons; an album has no cast; a collection has no file of its own (its members do).
// The list is data, not branches in the JSX: each entry names a key of the catalog.
export function abasDoTipo(tipo: string): AbaId[] {
  const abas: AbaId[] = ['main']
  if (tipo !== 'collection' && tipo !== 'album' && tipo !== 'artista') {
    abas.push('cast')
  }
  if (tipo === 'tv' || tipo === 'season') {
    abas.push('seasons')
  }
  if (tipo !== 'season' && tipo !== 'episode') {
    abas.push('artwork')
  }
  if (
    tipo === 'movie' ||
    tipo === 'episode' ||
    tipo === 'tv' ||
    tipo === 'season'
  ) {
    abas.push('files')
  }
  return abas
}

export const CHAVE_ABA: Record<AbaId, string> = {
  main: 'entity.section.tabMain',
  cast: 'entity.section.tabCast',
  seasons: 'entity.section.tabSeasons',
  artwork: 'entity.section.tabArtwork',
  files: 'entity.section.tabFiles',
}
