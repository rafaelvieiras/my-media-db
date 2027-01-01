package enrich

// artes.go is the enrich branch that populates the ARTWORK INVENTORY: after the
// primary import/enrich, it iterates the providers that implement provider.ArteProvider
// (fanart.tv), fetches the list of artworks of the item by the external ids and PERSISTS
// the inventory as a media_external layer per artwork source — WITHOUT downloading
// binaries (lazy: the real download is only of the selected artwork, through cachearArte).
// It is idempotent (UPSERT by UNIQUE(entity_id, source)) and best-effort: with no
// configured key, no id or no match, it degrades silently (zero regression). The season
// artworks (Season) are routed to the entity of the matching season.

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strconv"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

// Artwork inventory status values written to entity.artwork_status after a real
// artwork attempt.
const (
	ArtworkStatusFound = "found"
	ArtworkStatusEmpty = "empty"
	ArtworkStatusError = "error"
)

// ArtworkRefreshResult reports the outcome of ONE artwork inventory refresh.
// Attempted is false when the entity had no usable external ids, no active
// provider supports its type, or no provider had a usable id for the type. In
// the first two cases the entity is left untouched; in the last case
// artwork_checked_at is recorded while artwork_status stays NULL so the sweep
// retries only after the retry window instead of on every run.
type ArtworkRefreshResult struct {
	Attempted bool
	Status    string
}

// AtualizarInventarioArtes is the PUBLIC wrapper of enriquecerArtes (the
// "Download Missing Artwork" action): it lets a caller trigger a new query to
// the registered artwork providers without going through the whole Enriquecer
// (which would also re-pull metadata/tree). It delegates entirely to the
// existing function -- without duplicating logic. Best-effort by nature: it
// never returns an error, since the absence of an external id, capability or
// match is the expected silent degradation (AGENTS.md section 6). The returned
// error exists only for a stable signature in case a real error needs to
// propagate in the future; today it is always nil.
func (s *Servico) AtualizarInventarioArtes(ctx context.Context, entityID, tipo string, langs []string) error {
	s.enriquecerArtes(ctx, entityID, tipo, langs)
	return nil
}

// RefreshArtworkInventory is the PUBLIC entry point for the artwork sweep: it
// runs the SAME artwork fetch path as import/enrich and returns whether a real
// attempt happened and its status (found/empty/error). It is best-effort, like
// enriquecerArtes.
func (s *Servico) RefreshArtworkInventory(ctx context.Context, entityID, entityType string, langs []string) ArtworkRefreshResult {
	return s.enriquecerArtes(ctx, entityID, entityType, langs)
}

// HasActiveArtworkProvider reports whether any registered artwork provider
// supports `entityType` AND is available right now. It is the single filtering
// helper reused by the artwork sweep and by the post-scan trigger.
func (s *Servico) HasActiveArtworkProvider(entityType string) bool {
	return len(s.activeArtworkProvidersForType(entityType)) > 0
}

// HasActiveArtworkProviderForAnyType reports whether at least one artwork type
// in `entityTypes` has an active provider right now.
func (s *Servico) HasActiveArtworkProviderForAnyType(entityTypes ...string) bool {
	for _, entityType := range entityTypes {
		if s.HasActiveArtworkProvider(entityType) {
			return true
		}
	}
	return false
}

// activeArtworkProvidersForType filters the registry to the providers that can
// answer artwork for `entityType` right now. A provider must implement
// provider.ArteProvider. When it implements provider.ArtworkAvailabilityProvider,
// one call answers both availability and type support (the fast path behind the
// plugin boundary). Otherwise it falls back to provider.ArtworkTypeProvider
// (absent means every type) and provider.ArteProviderAtivo (absent means
// enabled), the conservative defaults.
func (s *Servico) activeArtworkProvidersForType(entityType string) []provider.Provider {
	if s == nil {
		return nil
	}
	var out []provider.Provider
	for _, prov := range s.providers.All() {
		if _, ok := prov.(provider.ArteProvider); !ok {
			continue
		}
		if avail, ok := prov.(provider.ArtworkAvailabilityProvider); ok {
			if !avail.ArtworkAvailableForType(entityType) {
				continue
			}
			out = append(out, prov)
			continue
		}
		if tp, ok := prov.(provider.ArtworkTypeProvider); ok && !tp.SupportsArtworkType(entityType) {
			continue
		}
		if ativo, ok := prov.(provider.ArteProviderAtivo); ok && !ativo.ArtesDisponiveis() {
			continue
		}
		out = append(out, prov)
	}
	return out
}

// enriquecerArtes fetches and persists the artwork inventory of `entityID` in
// each active provider that supports its type. After a REAL attempt it records
// artwork_checked_at/artwork_status on the entity: found (at least one provider
// returned and persisted artwork), empty (active providers answered with no
// art) or error (no art and at least one provider failed). Without usable
// external ids or an active provider for the type it does not mark the entity,
// so it stays eligible when a provider or key appears. Best-effort: an
// error/absence degrades silently. It is called after the primary import of the
// movie, after the series tree (when the seasons already exist, so that the
// season artworks can be routed), and by the artwork sweep.
func (s *Servico) enriquecerArtes(ctx context.Context, entityID, tipo string, langs []string) ArtworkRefreshResult {
	if tipo == tipoSerie {
		s.recuperarTvdbCruzadoDoCache(ctx, entityID)
	}
	ids, ok := s.idsExternosDe(ctx, entityID)
	if !ok {
		return ArtworkRefreshResult{} // no usable external id: nothing to cross
	}
	providers := s.activeArtworkProvidersForType(tipo)
	if len(providers) == 0 {
		return ArtworkRefreshResult{} // no active provider for this type: do not mark
	}
	found := false
	failed := false
	attempted := false
	for _, prov := range providers {
		if idProv, ok := prov.(provider.ArtworkIDProvider); ok && !idProv.ArtworkIDsUsable(ctx, ids, tipo) {
			continue // provider has no usable id for this type: not a real attempt
		}
		attempted = true
		ap := prov.(provider.ArteProvider)
		artes, err := ap.BuscarArtes(ctx, ids, tipo, langs)
		if err != nil {
			log.Printf("enrich: artwork lookup for %s at source %q failed (continuing): %v", entityID, prov.Nome(), err)
			failed = true
			continue
		}
		if len(artes) == 0 {
			continue
		}
		persisted, perr := s.persistirInventarioArtes(ctx, entityID, prov.Nome(), artes)
		if perr != nil {
			log.Printf("enrich: persist artwork inventory for %s (source %q) failed (continuing): %v", entityID, prov.Nome(), perr)
			failed = true
		}
		if persisted {
			found = true
		}
	}
	if !attempted {
		if err := s.recordArtworkSkipped(ctx, entityID); err != nil {
			log.Printf("enrich: record skipped artwork check for %s failed (continuing): %v", entityID, err)
		}
		return ArtworkRefreshResult{}
	}
	status := ArtworkStatusEmpty
	if found {
		status = ArtworkStatusFound
	} else if failed {
		status = ArtworkStatusError
	}
	if err := s.recordArtworkStatus(ctx, entityID, status); err != nil {
		log.Printf("enrich: record artwork status for %s failed (continuing): %v", entityID, err)
	}
	return ArtworkRefreshResult{Attempted: true, Status: status}
}

// recuperarTvdbCruzadoDoCache fills a missing tvdb cross-id for a series from
// the already cached external detail (media_external), using the provider's
// optional TvdbCruzadoProvider capability. This heals legacy series whose
// external_ids_json only has tmdb while the cached TMDB payload already carries
// detail.external_ids.tvdb_id; no network call is made and an existing tvdb is
// never overwritten. A cached row is trusted only when its source_id matches the
// entity's current id for that source (the MD4 identity invariant).
func (s *Servico) recuperarTvdbCruzadoDoCache(ctx context.Context, entityID string) {
	ent, err := s.leitura().ObterEntity(ctx, entityID)
	if err != nil {
		log.Printf("enrich: read entity %s for cached tvdb recovery failed (continuing): %v", entityID, err)
		return
	}
	idsAtuais := map[string]string{}
	if ent.ExternalIdsJson.Valid && ent.ExternalIdsJson.String != "" {
		bruto := map[string]any{}
		if json.Unmarshal([]byte(ent.ExternalIdsJson.String), &bruto) == nil {
			for chave, valor := range bruto {
				idsAtuais[chave] = comoString(valor)
			}
		}
	}
	if idsAtuais["tvdb"] != "" {
		return
	}
	rows, err := s.leitura().ListarMediaExternalPorEntity(ctx, entityID)
	if err != nil {
		log.Printf("enrich: list cached external layers for %s during tvdb recovery failed (continuing): %v", entityID, err)
		return
	}
	for _, row := range rows {
		if !row.PayloadJson.Valid || row.PayloadJson.String == "" {
			continue
		}
		if !row.SourceID.Valid || row.SourceID.String == "" {
			continue // legacy/rich layer without a source id: cannot prove identity
		}
		if idsAtuais[chaveExternalID(row.Source)] == "" || idsAtuais[chaveExternalID(row.Source)] != row.SourceID.String {
			continue // cached layer belongs to a different identity; never trust it
		}
		prov, ok := s.provFonte(row.Source)
		if !ok {
			continue
		}
		cruzado, ok := prov.(provider.TvdbCruzadoProvider)
		if !ok {
			continue
		}
		tvdbID, ok := cruzado.TvdbIDDoDetalheSerie(json.RawMessage(row.PayloadJson.String))
		if !ok || tvdbID == "" {
			continue
		}
		if err := s.mesclarExternalIdSeAusenteComPrecondicao(ctx, entityID, "tvdb", tvdbID, row.Source, row.SourceID.String); err != nil {
			log.Printf("enrich: merge cached tvdb cross-id for %s (source %s) failed (continuing): %v", entityID, row.Source, err)
			continue
		}
		return
	}
}

// recordArtworkSkipped marks the artwork evaluation without claiming a provider
// answered (artwork_status NULL): the entity is not due until the retry window,
// and it never receives the false empty status.
func (s *Servico) recordArtworkSkipped(ctx context.Context, entityID string) error {
	return s.escrita().UpdateEntityArtworkStatus(ctx, sqlcgen.UpdateEntityArtworkStatusParams{
		ArtworkStatus: sql.NullString{},
		ID:            entityID,
	})
}

// recordArtworkStatus writes artwork_checked_at=now and artwork_status on the
// entity. Best-effort: the caller logs and carries on when it fails.
func (s *Servico) recordArtworkStatus(ctx context.Context, entityID, status string) error {
	return s.escrita().UpdateEntityArtworkStatus(ctx, sqlcgen.UpdateEntityArtworkStatusParams{
		ArtworkStatus: nsValid(status),
		ID:            entityID,
	})
}

// idsExternosDe reads the external_ids of the entity and builds the provider.ExternalIDs
// (tmdb/imdb/tvdb). ok=false when there is NO useful id at all (the ArteProvider would
// have nothing to cross).
func (s *Servico) idsExternosDe(ctx context.Context, entityID string) (provider.ExternalIDs, bool) {
	ent, err := s.leitura().ObterEntity(ctx, entityID)
	if err != nil {
		return provider.ExternalIDs{}, false
	}
	ids := provider.ExternalIDs{}
	if ent.ExternalIdsJson.Valid && ent.ExternalIdsJson.String != "" {
		bruto := map[string]any{}
		if json.Unmarshal([]byte(ent.ExternalIdsJson.String), &bruto) == nil {
			ids.Tmdb = comoString(bruto["tmdb"])
			ids.Imdb = comoString(bruto["imdb"])
			ids.Tvdb = comoString(bruto["tvdb"])
			// Mbid (ADR-0027 item 6): MusicBrainz MBID of the music item
			// (artist/album/track) -- without it the MusicBrainz ArteProvider
			// (Cover Art Archive) never receives the id it needs to cross the
			// album cover.
			ids.Mbid = comoString(bruto["mbid"])
			ids.Imvdb = comoString(bruto["imvdb"])
		}
	}
	if ids.Tmdb == "" && ids.Imdb == "" && ids.Tvdb == "" && ids.Mbid == "" && ids.Imvdb == "" {
		return provider.ExternalIDs{}, false
	}
	return ids, true
}

// persistirInventarioArtes groups the artworks by TARGET entity (the entity itself for
// the general and "all" artworks; the season entity for the artworks with a numeric
// Season) and writes one inventory envelope per target, under the artwork source
// `source`. Idempotent by (entity_id, source). It reports whether at least one
// envelope was persisted.
func (s *Servico) persistirInventarioArtes(ctx context.Context, entityID, source string, artes []provider.Arte) (bool, error) {
	porAlvo := s.agruparArtesPorAlvo(ctx, entityID, artes)
	persisted := false
	for alvo, lista := range porAlvo {
		payload, err := json.Marshal(map[string]any{
			provider.ChaveEnvelopeInventarioArtes: inventarioPorKind(lista),
		})
		if err != nil {
			return persisted, err
		}
		if _, err := s.escrita().UpsertMediaExternal(ctx, sqlcgen.UpsertMediaExternalParams{
			ID:          s.novoID(),
			EntityID:    alvo,
			Source:      source,
			SourceID:    nsValid(""),
			PayloadJson: nsValid(string(payload)),
		}); err != nil {
			return persisted, err
		}
		persisted = true
	}
	return persisted, nil
}

// agruparArtesPorAlvo maps each artwork to the TARGET entity: an artwork WITHOUT Season
// (or with Season="all") goes to the entity itself; an artwork with a NUMERIC Season goes
// to the entity of the season whose season_number matches. A missing season (season
// artwork not imported) makes the artwork be DISCARDED (there is nowhere to attach it) —
// silent degradation. It returns target→[]Arte.
func (s *Servico) agruparArtesPorAlvo(ctx context.Context, entityID string, artes []provider.Arte) map[string][]provider.Arte {
	temporadas := s.temporadasPorNumero(ctx, entityID)
	out := map[string][]provider.Arte{}
	for _, a := range artes {
		alvo, ok := alvoDaArte(entityID, a, temporadas)
		if !ok {
			continue
		}
		out[alvo] = append(out[alvo], a)
	}
	return out
}

// alvoDaArte resolves the target entity of ONE artwork. Empty Season or "all" → the
// entity itself (`entityID`); numeric Season → the matching season (ok=false when it was
// not imported). Unknown non-numeric Season → the entity itself (defensive).
func alvoDaArte(entityID string, a provider.Arte, temporadas map[int]string) (string, bool) {
	if a.Season == "" || a.Season == "all" {
		return entityID, true
	}
	n, err := strconv.Atoi(a.Season)
	if err != nil {
		return entityID, true // unexpected value: do not lose the artwork, attach it to the entity
	}
	tempID, ok := temporadas[n]
	if !ok {
		return "", false // season not imported: discard the artwork
	}
	return tempID, true
}

// temporadasPorNumero maps season_number → id of the season entity, read from the child
// relations (kind=tv_season, sort_index=season_number). Empty for a movie (no seasons) —
// in that case no artwork has a Season, so the map is not even consulted.
func (s *Servico) temporadasPorNumero(ctx context.Context, entityID string) map[int]string {
	out := map[int]string{}
	rels, err := s.leitura().ListarRelacoesFilhas(ctx, entityID)
	if err != nil {
		return out
	}
	for _, r := range rels {
		if r.Kind == relacaoTemporada && r.SortIndex.Valid {
			out[int(r.SortIndex.Int64)] = r.ChildID
		}
	}
	return out
}

// inventarioPorKind converts the list of artworks into a kind→[]ArteInventario map (the
// body of the envelope). It preserves lang/likes/disc/season of all of them (the /artwork
// endpoint filters later; multi-language is foundational). The order within each kind
// follows the source.
func inventarioPorKind(artes []provider.Arte) map[string][]provider.ArteInventario {
	out := map[string][]provider.ArteInventario{}
	for _, a := range artes {
		out[a.Kind] = append(out[a.Kind], provider.ArteInventario{
			URL:      a.URL,
			Lang:     a.Lang,
			Likes:    a.Likes,
			DiscType: a.DiscType,
			Disc:     a.Disc,
			Season:   a.Season,
		})
	}
	return out
}
