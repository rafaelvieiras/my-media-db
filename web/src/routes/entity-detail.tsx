import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router'
import { TriangleAlert } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { OwnerOrderEditor } from '@/components/owner-order-editor'
import { SuggestedMatchWarning } from '@/components/suggested-match-warning'
import type { OrderingsInfo } from '@/lib/api'
import {
  artworkQueryOptions,
  entityFieldsQueryOptions,
  entityQueryOptions,
  overrideBlobQueryOptions,
} from '@/lib/queries'
import { ehDraft, rotuloStatus } from '@/lib/entity-badges'
import {
  precisaAtencaoCatalogacao,
  rotuloItemFaltando,
  type CatalogCompleteness,
} from '@/lib/catalog-completeness-badges'
import { useLanguage } from '@/lib/language-context'
import { rotuloIdioma } from '@/lib/languages'
import { temOverrideEditado } from '@/lib/override-fields'
import { ArtGallery } from '@/components/art-gallery'
import { EntityFilesTree } from '@/components/entity-files-tree'
import { CollectionMembers } from '@/components/collection-members'
import { DiscografiaArtista } from '@/components/discografia-artista'
import { EntityManageMenu } from '@/components/entity-manage-menu'
import { ListaEpisodiosTemporada } from '@/components/lista-episodios-temporada'
import { MembrosSomenteLeitura } from '@/components/entity-members'
import {
  EpisodiosAgrupados,
  SeletorOrdenacao,
} from '@/components/episode-ordering'
import { TracklistAlbum } from '@/components/tracklist-album'
import { HistoricoSection } from '@/components/historico-section'
import { DetalheEstadoCarga } from '@/components/query-states'
import { Migalhas } from '@/components/migalhas'
import {
  ColecaoBand,
  ElencoGrid,
  EquipeGrupos,
  ExternalLinksRow,
  KeywordsSection,
  ProdutorasBand,
  RichDetailView,
  SimilaresRail,
  VideosRail,
} from '@/components/rich-detail-view'
import { tipoParaSlug } from '@/lib/library-slugs'
import { abasDoTipo, CHAVE_ABA, type AbaId } from '@/lib/entity-tabs'
import { rotuloTipoPlural } from '@/lib/entity-badges'
import { deResolvedEntity } from '@/lib/rich-detail'
import { useT } from '@/lib/i18n'

// Route `/entities/$id`: the detail of the IMPORTED entity. It uses the SAME RichDetailView as
// the external detail (hero, tagline, metadata, genres, keywords, videos, collection,
// similars, links) — the backend serves the rich fields in the ResolvedEntity (parity
// between external and entity). The entity-specific parts come in through SLOTS: the override badges (inherited ×
// edited × fallback language), the override button/editor, the artwork gallery
// and the file table with mediainfo. The reading language comes from the
// LanguageProvider and goes into the `?lang=` (re-fetch on change).

// idiomaFallback returns the effective language of a translatable field when it fell back
// (it reads only `resolved_languages`, ADR-0019): the code that served the value when
// it exists, is not the neutral base (`""`) and differs from the request — otherwise null (no badge).
function idiomaFallback(
  resolved: Record<string, string>,
  campo: string,
  lang: string,
): string | null {
  const efetivo = resolved[campo]
  if (efetivo && efetivo !== '' && efetivo !== lang) {
    return efetivo
  }
  return null
}

// SeloFallback shows "in {language}" when the field fell back to another language.
function SeloFallback({
  resolved,
  campo,
  lang,
}: {
  resolved: Record<string, string>
  campo: string
  lang: string
}) {
  const t = useT()
  const efetivo = idiomaFallback(resolved, campo, lang)
  return efetivo ? (
    <Badge variant="secondary" className="w-fit">
      {t('entity.detail.fallbackLanguage', { language: rotuloIdioma(efetivo) })}
    </Badge>
  ) : null
}

// SeloEditado marks an override of the owner IN THE CURRENT LANGUAGE for the field (read from the raw blob).
function SeloEditado({ ativo }: { ativo: boolean }) {
  const t = useT()
  return ativo ? (
    <Badge variant="default">{t('entity.detail.edited')}</Badge>
  ) : null
}

// SeloPosse shows the AGGREGATED ownership of a season/series: "has 12/13 episodes". Discreet
// (secondary). Null when there is no aggregation (the API only sends
// `ownership` for tv/season; movie/episode/collection use the simple ownership).
function SeloPosse({
  ownership,
}: {
  ownership: { owned_count: number; total_count: number } | null
}) {
  const t = useT()
  if (!ownership) {
    return null
  }
  return (
    <Badge variant="secondary" className="w-fit">
      {t('entity.detail.ownsEpisodes', {
        owned: ownership.owned_count,
        total: ownership.total_count,
      })}
    </Badge>
  )
}

// ItemFaltandoComAcao renders ONE item of `missing`. `media_file` (media file) is
// the only one that the generic button "Download missing information"
// (re-enrichment via provider) provably does NOT solve — it is only solved
// by linking a datasource/running a scan in Libraries, a different screen —
// so it gains a link next to the label. The other keys (field/
// artwork) stay text only, since the generic button already solves them.
function ItemFaltandoComAcao({ chave }: { chave: string }) {
  const t = useT()
  if (chave === 'media_file') {
    return (
      <li>
        <span>{rotuloItemFaltando(chave, t)}</span>
        {' — '}
        <Link
          to="/dashboard/library"
          className="underline underline-offset-2 hover:text-foreground"
        >
          {t('entity.action.seeLibraries')}
        </Link>
      </li>
    )
  }
  return <li>{rotuloItemFaltando(chave, t)}</li>
}

// MusicVideoMeta shows the artist/album metadata that a library type plugin
// stores in extension_data (ADR-0065) -- generic enough to read any namespace
// object with artist/album keys.
function MusicVideoMeta({
  extensionData,
}: {
  extensionData: Record<string, unknown> | undefined
}) {
  const t = useT()
  const fields: { label: string; value: string }[] = []
  const seen = new Set<string>()
  const add = (label: string, value: unknown) => {
    if (typeof value === 'string' && value.trim() !== '') {
      const trimmed = value.trim()
      if (!seen.has(label)) {
        seen.add(label)
        fields.push({ label, value: trimmed })
      }
    }
  }
  const entries = Object.entries(extensionData ?? {}).sort(([a], [b]) => {
    const pa = a.startsWith('plugin.') ? 0 : 1
    const pb = b.startsWith('plugin.') ? 0 : 1
    return pa - pb
  })
  for (const [, value] of entries) {
    if (!value || typeof value !== 'object') continue
    const obj = value as Record<string, unknown>
    add(t('common.entityType.artista'), obj.artist)
    add(t('common.entityType.album'), obj.album)
    add(t('entity.label.director'), obj.director)
    add(t('entity.label.recordLabel'), obj.label)
    add(t('entity.label.version'), obj.version)
    add(t('entity.label.productionStatus'), obj.production_status)
  }
  if (fields.length === 0) return null
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
      {fields.map((field, index) => (
        <div key={`${field.label}-${index}`} className="contents">
          <dt className="text-muted-foreground">{field.label}</dt>
          <dd>{field.value}</dd>
        </div>
      ))}
    </dl>
  )
}

// SecaoCompletudeIncompleta lists, in the interface language, what is still missing for the item
// to meet the CATALOGING completeness ruler — DIFFERENT from ownership
// (`SeloPosse` above). It stays near the top/metadata (not hidden at
// the bottom of the page), always visible (without depending on hover — useful on touch/mobile,
// unlike the card tooltip). It only renders when incomplete; an item that meets the
// ruler (or a type without a ruler, or a draft) shows nothing — no positive confirmation,
// the same principle of "signal only what needs attention".
function SecaoCompletudeIncompleta({ cc }: { cc: CatalogCompleteness }) {
  const t = useT()
  if (!precisaAtencaoCatalogacao(cc)) {
    return null
  }
  return (
    <section
      aria-label={t('entity.detail.incomplete')}
      className="flex flex-col gap-2 rounded-xl bg-amber-500/10 p-4 ring-1 ring-amber-500/30"
    >
      <h2 className="flex items-center gap-1.5 text-sm font-semibold text-amber-600 dark:text-amber-400">
        <TriangleAlert className="size-4" aria-hidden />
        {t('entity.detail.incomplete')}
      </h2>
      <ul className="list-inside list-disc text-sm text-muted-foreground">
        {cc?.missing.map((chave) => (
          <ItemFaltandoComAcao key={chave} chave={chave} />
        ))}
      </ul>
    </section>
  )
}

// SecaoSerie decides the tree view of a SERIES according to the chosen order:
// the selector appears only when there is more than one order; the default order (or absent)
// shows the navigable season cards (the usual view); an alternative order
// shows the sections of regrouped episodes. Switching the order navigates the search param
// (going back to the default REMOVES the param — clean URL, without persistence).
//
// The OWNER order (ADR-0033) is always a grouped view, even when it is the default: its
// seasons are not materialized, and its units may hold several episodes under one number.
function SecaoSerie({
  id,
  orderings,
  ordering,
}: {
  id: string
  orderings: OrderingsInfo | null
  ordering: string | undefined
}) {
  const navigate = useNavigate()
  const t = useT()
  const def = orderings?.default
  const mostrarSeletor = (orderings?.available.length ?? 0) > 1
  // "Alternative" order = chosen and != default. Only it fires the grouped view; the
  // default (or absent) falls into the seasons view — except the owner order, which is
  // always grouped (its seasons are a projection, not entities).
  const efetiva = ordering ?? def
  const alternativa =
    efetiva && (efetiva === 'owner' || efetiva !== def) ? efetiva : null
  const [editorAberto, setEditorAberto] = useState(false)

  const trocar = (novo: string) => {
    navigate({
      to: '/entities/$id',
      params: { id },
      search: def && novo === def ? {} : { ordering: novo },
    })
  }

  // The row of the order selector + "Ordem dos episódios" must survive a 390 px screen:
  // `min-w-0` lets it shrink inside the section header and `flex-wrap` drops the button to
  // a second line instead of pushing the page 51 px to the side (the whole row used to end
  // at x=440 in a 390 px viewport).
  const seletor = (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      {mostrarSeletor && def && orderings ? (
        <SeletorOrdenacao
          value={ordering ?? def}
          options={orderings.available}
          onChange={trocar}
        />
      ) : null}
      <Button
        type="button"
        size="sm"
        variant="outline"
        onClick={() => setEditorAberto(true)}
      >
        {t('entity.edit.ownerOrder.trigger')}
      </Button>
      <OwnerOrderEditor
        id={id}
        base={def ?? 'official'}
        open={editorAberto}
        onOpenChange={setEditorAberto}
      />
    </div>
  )

  if (alternativa) {
    return (
      <EpisodiosAgrupados id={id} ordering={alternativa} seletor={seletor} />
    )
  }
  return (
    <MembrosSomenteLeitura
      id={id}
      titulo={t('entity.detail.seasons')}
      carregando={t('entity.detail.seasonsLoading')}
      erro={t('entity.detail.seasonsError')}
      vazio={t('entity.detail.seasonsEmpty')}
      acao={seletor}
    />
  )
}

export function EntityDetailScreen() {
  const t = useT()
  const { id } = useParams({ from: '/entities/$id' })
  const { ordering, tab } = useSearch({ from: '/entities/$id' })
  const navigate = useNavigate()
  // Selected sub-page. The URL only SEEDS it (`?tab=`), and the switch itself is local
  // state: changing tabs is immediate (no navigation round trip, no re-fetch of the
  // entity) while the URL stays in sync for links and the back button. Declared BEFORE
  // the loading guard so the hook order does not change between renders.
  const [abaAtual, setAbaAtual] = useState<AbaId>((tab ?? 'main') as AbaId)
  const { lang } = useLanguage()
  const { data, isPending, isError, error } = useQuery(
    entityQueryOptions(id, lang),
  )
  // RAW blob of the override + descriptors: they feed the "edited" badges (the badge reads the
  // blob and finds out whether the field is translatable from the descriptors).
  const overrideQuery = useQuery(overrideBlobQueryOptions(id))
  const blob = overrideQuery.data
  const fields = useQuery(entityFieldsQueryOptions).data
  // Artwork inventory: it feeds the ROW of badges of the hero. The "Artwork"
  // panel reads the SAME query (TanStack dedupes it into a single round trip).
  const artwork = useQuery(artworkQueryOptions(id)).data

  if (isPending || isError) {
    return (
      <DetalheEstadoCarga
        carregando={isPending}
        textoCarregando={t('entity.detail.loading')}
        erro={{
          title: t('entity.detail.error'),
          message: error instanceof Error ? error.message : undefined,
        }}
      />
    )
  }

  // Trail INSIDE the hero, above the name: the library listing the top-level type
  // (`/library/series`) and then the series tree. It replaced the "Back to the library"
  // link that used to sit over the hero — one line does both jobs (where am I, how do I
  // go up). The current item is NOT repeated here: the `<h1>` two lines below states it.
  const tipoRaiz = data.ancestors[0]?.type ?? data.type
  const slugRaiz = tipoParaSlug(tipoRaiz)
  const trilha = (
    <Migalhas
      raiz={
        slugRaiz
          ? { label: rotuloTipoPlural(tipoRaiz, t), entitySlug: slugRaiz }
          : null
      }
      ancestors={data.ancestors}
    />
  )

  // `data.owned` (ADR-0027) includes ownership via the TREE for artist/album — only the
  // TRACK links directly to a media_file, so an "owned" artist/album never has a real folder
  // OF ITS OWN (resolverDestino does not know how to choose among the several
  // directories of the tracks). "Salvar informações (NFO)"/"Salvar na pasta" hit a
  // 404 (no destination folder) if enabled with the raw `owned` — which is why
  // they are disabled for these two verticals even with `owned: true`.
  const podeGravarNaPastaReal =
    data.owned && data.type !== 'album' && data.type !== 'artista'

  // Sub-pages. The selected tab lives in the URL (`?tab=`), the same rule as the series
  // `ordering`: a link to "the files of this item" opens on the files. An id outside the
  // type's list (a stale link, a type that changed) falls back to the main panel.
  const abas = abasDoTipo(data.type)
  // An id outside the type's list (a stale link, a type that changed) falls back to main.
  const abaEfetiva: AbaId = abas.includes(abaAtual) ? abaAtual : 'main'
  const trocarAba = (nova: string) => {
    setAbaAtual(nova as AbaId)
    navigate({
      to: '/entities/$id',
      params: { id },
      search: {
        ordering,
        tab: nova === 'main' ? undefined : nova,
      },
      replace: true,
    })
  }

  const detail = deResolvedEntity(data)

  return (
    <main className="w-full">
      <RichDetailView
        detail={detail}
        source="tmdb"
        aboveTitle={trilha}
        entityId={id}
        availableArtwork={artwork?.available}
        titleBadges={
          <>
            {ehDraft(data.status) ? (
              <Badge variant="secondary">
                {t('entity.detail.unidentified')}
              </Badge>
            ) : (
              <Badge variant="outline">{rotuloStatus(data.status, t)}</Badge>
            )}
            <SeloEditado
              ativo={temOverrideEditado(blob, 'title', lang, fields)}
            />
            <SeloPosse ownership={data.ownership} />
          </>
        }
        actions={
          <EntityManageMenu
            id={id}
            type={data.type}
            status={data.status}
            catalogCompleteness={data.catalog_completeness}
            titulo={data.title}
            owned={podeGravarNaPastaReal}
            isCollection={data.type === 'collection'}
          />
        }
        descriptionExtra={
          <>
            <div className="flex flex-wrap items-center gap-1.5">
              <SeloFallback
                resolved={data.resolved_languages}
                campo="description"
                lang={lang}
              />
              <SeloEditado
                ativo={temOverrideEditado(blob, 'description', lang, fields)}
              />
            </div>
            {/* "Did you mean this?" — the scanner could not resolve the name on disk, but a
                cheaper variant of it found a candidate. It sits in the hero, under the
                synopsis, because it is the first thing the owner needs to know about the
                item; nothing was applied. */}
            {data.match_suggestion ? (
              <SuggestedMatchWarning
                entityId={id}
                suggestion={data.match_suggestion}
              />
            ) : null}
          </>
        }
        genresExtra={
          <>
            <SeloFallback
              resolved={data.resolved_languages}
              campo="tags"
              lang={lang}
            />
            <SeloEditado
              ativo={temOverrideEditado(blob, 'tags', lang, fields)}
            />
          </>
        }
        body={
          <>
            <SecaoCompletudeIncompleta cc={data.catalog_completeness} />
            <Tabs value={abaEfetiva} onValueChange={trocarAba}>
              <TabsList>
                {abas.map((aba) => (
                  <TabsTrigger key={aba} value={aba}>
                    {t(CHAVE_ABA[aba])}
                    {aba === 'files' ? (
                      <span className="text-xs text-muted-foreground">
                        {data.file_count}
                      </span>
                    ) : null}
                  </TabsTrigger>
                ))}
              </TabsList>

              {/* Main: what identifies the work at a glance — where it comes from
                  (production companies), its subjects (keywords) and the provider links.
                  The tree of a series/album/artist comes FIRST because it is the content
                  the owner came for; the rest of the panel is context. */}
              <TabsContent value="main">
                {data.type === 'collection' ? (
                  <CollectionMembers id={id} editable />
                ) : null}
                {data.type === 'album' ? (
                  <TracklistAlbum id={id} mbid={data.external_ids.mbid} />
                ) : null}
                {data.type === 'artista' ? (
                  <DiscografiaArtista id={id} />
                ) : null}
                {/* A series/season with the "Temporadas" panel keeps the tree there; a
                    type without that panel (none today) would still see it here. */}
                {data.type === 'music_video' ? (
                  <MusicVideoMeta extensionData={data.extension_data} />
                ) : null}
                <ProdutorasBand companies={detail.companies} />
                <KeywordsSection keywords={detail.keywords} />
                <ExternalLinksRow links={detail.externalLinks} />
                <VideosRail videos={detail.videos} />
                {detail.collection ? (
                  <ColecaoBand source="tmdb" colecao={detail.collection} />
                ) : null}
                <SimilaresRail source="tmdb" similares={detail.similar} />
              </TabsContent>

              <TabsContent value="cast">
                <ElencoGrid cast={detail.cast} />
                <EquipeGrupos crew={detail.crew} />
              </TabsContent>

              {abas.includes('seasons') ? (
                <TabsContent value="seasons">
                  {data.type === 'tv' ? (
                    <SecaoSerie
                      id={id}
                      orderings={data.orderings ?? null}
                      ordering={ordering}
                    />
                  ) : null}
                  {data.type === 'season' ? (
                    <ListaEpisodiosTemporada id={id} />
                  ) : null}
                </TabsContent>
              ) : null}

              {abas.includes('artwork') ? (
                <TabsContent value="artwork">
                  <ArtGallery
                    entityId={id}
                    type={data.type}
                    stillUrl={data.still_url ?? null}
                    owned={podeGravarNaPastaReal}
                  />
                </TabsContent>
              ) : null}

              {abas.includes('files') ? (
                <TabsContent value="files">
                  <EntityFilesTree entityId={id} />
                </TabsContent>
              ) : null}
            </Tabs>
          </>
        }
      >
        {/* Consumption history: timeline of "assistir" events (webhook
            Jellyfin webhook or manual action of the "Gerenciar" dropdown above). It disappears
            entirely without any event — the same pattern as SimilaresRail. It stays BELOW
            the tabs because it belongs to the item, not to one of its panels. */}
        <HistoricoSection entityId={id} />
      </RichDetailView>
    </main>
  )
}
