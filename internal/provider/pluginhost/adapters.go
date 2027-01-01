package pluginhost

import (
	"context"
	"encoding/json"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

// artworkCapability is the combined optional artwork capability exposed by
// the host facade. Embedding the provider interfaces makes type assertions for
// provider.ArteProvider, provider.ArteProviderAtivo, provider.ArtworkTypeProvider,
// provider.ArtworkAvailabilityProvider and provider.ArtworkIDProvider succeed
// together.
type artworkCapability interface {
	provider.ArteProvider
	provider.ArteProviderAtivo
	provider.ArtworkTypeProvider
	provider.ArtworkAvailabilityProvider
	provider.ArtworkIDProvider
}

// libraryTypeCapability is the optional library-type SPI exposed by a type
// plugin. The generated facade embeds it only when the manifest advertises the
// library_type capability.
type libraryTypeCapability interface {
	librarytype.Provider
}

// adapters holds one small adapter per provider interface. The generated
// facade embeds only the adapters for capabilities the plugin advertised, so
// the method set of the returned provider matches the manifest exactly.
type adapters struct {
	provider          provider.Provider
	entityType        provider.EntityTypeProvider
	collection        provider.ColecaoProvider
	alternativeTitles provider.TituloAlternativoProvider
	series            provider.SerieProvider
	seriesRich        provider.SerieRicoProvider
	tvdbCross         provider.TvdbCruzadoProvider
	similar           provider.SimilarProvider
	person            provider.PessoaProvider
	idResolver        provider.ResolvedorDeID
	artwork           artworkCapability
	libraryType       libraryTypeCapability
}

func adaptersFor(c *core) adapters {
	return adapters{
		provider:          &providerAdapter{c: c},
		entityType:        &providerAdapter{c: c},
		collection:        &collectionAdapter{c: c},
		alternativeTitles: &alternateTitlesAdapter{c: c},
		series:            &seriesAdapter{c: c},
		seriesRich:        &seriesRichAdapter{c: c},
		tvdbCross:         &tvdbCrossAdapter{c: c},
		similar:           &similarAdapter{c: c},
		person:            &personAdapter{c: c},
		idResolver:        &idResolverAdapter{c: c},
		artwork:           &artworkAdapter{c: c},
		libraryType:       &libraryTypeAdapter{c: c},
	}
}

type providerAdapter struct{ c *core }

func (a *providerAdapter) Nome() string { return a.c.name }

func (a *providerAdapter) Buscar(ctx context.Context, query, tipo, lang string) ([]provider.ResultadoExterno, error) {
	var out []pluginwire.Result
	params := pluginwire.SearchParams{Query: query, Type: tipo, Lang: lang}
	if err := a.c.call(ctx, pluginwire.MethodSearch, params, &out); err != nil {
		return nil, err
	}
	return pluginwire.ResultsToProvider(out), nil
}

func (a *providerAdapter) BuscarDetalhe(ctx context.Context, sourceID, tipo string, langs []string) (json.RawMessage, error) {
	var out pluginwire.DetailPayload
	params := pluginwire.DetailParams{SourceID: sourceID, Type: tipo, Langs: langs}
	if err := a.c.call(ctx, pluginwire.MethodDetail, params, &out); err != nil {
		return nil, err
	}
	return out.Payload, nil
}

// SupportsEntityType implements provider.EntityTypeProvider for plugin hosts:
// a plugin declares the optional entity_type capability and answers which
// entity types its provider serves (ADR-0057). Without the capability the host
// answers false without an RPC, so core providers (tmdb, fanart.tv) stay
// untouched for type-filtered search.
func (a *providerAdapter) SupportsEntityType(entityType string) bool {
	supported := false
	for _, capability := range a.c.client.Info().Capabilities {
		if capability == pluginwire.CapabilityEntityType {
			supported = true
			break
		}
	}
	if !supported {
		return false
	}
	ctx, cancel := a.c.pureContext()
	defer cancel()
	var out pluginwire.SupportsEntityTypeResult
	params := pluginwire.SupportsEntityTypeParams{Type: entityType}
	if err := a.c.call(ctx, pluginwire.MethodSupportsEntityType, params, &out); err != nil {
		return false
	}
	return out.Supported
}

func (a *providerAdapter) MapearDetalhe(raw json.RawMessage) (map[string]any, error) {
	ctx, cancel := a.c.pureContext()
	defer cancel()
	var out map[string]any
	if err := a.c.call(ctx, pluginwire.MethodMapDetail, pluginwire.PayloadParams{Payload: raw}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

type collectionAdapter struct{ c *core }

func (a *collectionAdapter) BuscarColecao(ctx context.Context, colecaoID, lang string) (provider.Colecao, error) {
	var out pluginwire.Collection
	params := pluginwire.CollectionParams{ID: colecaoID, Lang: lang}
	if err := a.c.call(ctx, pluginwire.MethodCollection, params, &out); err != nil {
		return provider.Colecao{}, err
	}
	return out.ToProvider(), nil
}

type alternateTitlesAdapter struct{ c *core }

func (a *alternateTitlesAdapter) BuscarTitulosAlternativos(ctx context.Context, tipo, sourceID string) ([]string, error) {
	var out []string
	params := pluginwire.AlternateTitlesParams{Type: tipo, SourceID: sourceID}
	if err := a.c.call(ctx, pluginwire.MethodAlternateTitles, params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

type seriesAdapter struct{ c *core }

func (a *seriesAdapter) BuscarSerieArvore(ctx context.Context, sourceID string, langs []string) (provider.SerieArvore, error) {
	var out pluginwire.SeriesTree
	params := pluginwire.SeriesTreeParams{SourceID: sourceID, Langs: langs}
	if err := a.c.call(ctx, pluginwire.MethodSeriesTree, params, &out); err != nil {
		return provider.SerieArvore{}, err
	}
	return out.ToProvider(), nil
}

type seriesRichAdapter struct{ c *core }

func (a *seriesRichAdapter) BuscarSerieDetalheRico(ctx context.Context, tvdbID string, langs []string) (map[string]any, bool, error) {
	var out pluginwire.SeriesRichResult
	params := pluginwire.SeriesRichParams{TvdbID: tvdbID, Langs: langs}
	if err := a.c.call(ctx, pluginwire.MethodSeriesRich, params, &out); err != nil {
		return nil, false, err
	}
	return out.Canonical, out.OK, nil
}

type tvdbCrossAdapter struct{ c *core }

func (a *tvdbCrossAdapter) TvdbIDDoDetalheSerie(raw json.RawMessage) (string, bool) {
	ctx, cancel := a.c.pureContext()
	defer cancel()
	var out pluginwire.TvdbIDResult
	if err := a.c.call(ctx, pluginwire.MethodTvdbIDFromDetail, pluginwire.PayloadParams{Payload: raw}, &out); err != nil {
		return "", false
	}
	return out.TvdbID, out.OK
}

type similarAdapter struct{ c *core }

func (a *similarAdapter) Similares(raw json.RawMessage) ([]provider.Similar, error) {
	ctx, cancel := a.c.pureContext()
	defer cancel()
	var out []pluginwire.Similar
	if err := a.c.call(ctx, pluginwire.MethodSimilar, pluginwire.PayloadParams{Payload: raw}, &out); err != nil {
		return nil, err
	}
	return pluginwire.SimilarsToProvider(out), nil
}

type personAdapter struct{ c *core }

func (a *personAdapter) BuscarFilmografia(ctx context.Context, sourceID, lang string) ([]provider.CreditoFilmografia, error) {
	var out []pluginwire.Credit
	params := pluginwire.FilmographyParams{SourceID: sourceID, Lang: lang}
	if err := a.c.call(ctx, pluginwire.MethodPersonFilmography, params, &out); err != nil {
		return nil, err
	}
	return pluginwire.CreditsToProvider(out), nil
}

type idResolverAdapter struct{ c *core }

func (a *idResolverAdapter) ResolverID(ctx context.Context, ref provider.ReferenciaDeID, lang string) ([]provider.ResultadoExterno, error) {
	var out []pluginwire.Result
	params := pluginwire.ResolveIDParams{Reference: pluginwire.IDReferenceFromProvider(ref), Lang: lang}
	if err := a.c.call(ctx, pluginwire.MethodResolveID, params, &out); err != nil {
		return nil, err
	}
	return pluginwire.ResultsToProvider(out), nil
}

type artworkAdapter struct{ c *core }

func (a *artworkAdapter) BuscarArtes(ctx context.Context, ids provider.ExternalIDs, tipo string, langs []string) ([]provider.Arte, error) {
	var out []pluginwire.Artwork
	params := pluginwire.ArtworkParams{IDs: pluginwire.ExternalIDsFromProvider(ids), Type: tipo, Langs: langs}
	if err := a.c.call(ctx, pluginwire.MethodArtwork, params, &out); err != nil {
		return nil, err
	}
	return pluginwire.ArtworksToProvider(out), nil
}

// ArtworkAvailableForType implements provider.ArtworkAvailabilityProvider: one
// bounded RPC asks whether the plugin has a usable credential AND serves the
// requested entity type (ADR-0057). A failed call degrades to unavailable.
func (a *artworkAdapter) ArtworkAvailableForType(entityType string) bool {
	ctx, cancel := a.c.pureContext()
	defer cancel()
	var out pluginwire.ArtworkAvailableResult
	params := pluginwire.ArtworkAvailableParams{Type: entityType}
	if err := a.c.call(ctx, pluginwire.MethodArtworkAvailable, params, &out); err != nil {
		return false
	}
	return out.Available
}

// ArtesDisponiveis implements provider.ArteProviderAtivo: generic availability
// (does the plugin have a usable credential right now?), with no type filter.
func (a *artworkAdapter) ArtesDisponiveis() bool {
	return a.ArtworkAvailableForType("")
}

// SupportsArtworkType implements provider.ArtworkTypeProvider by consulting the
// plugin's type-aware availability: the plugin owns which types it serves and
// the configured `tipos` list (ADR-0057).
func (a *artworkAdapter) SupportsArtworkType(entityType string) bool {
	return a.ArtworkAvailableForType(entityType)
}

// ArtworkIDsUsable implements provider.ArtworkIDProvider: one RPC asks whether
// the plugin has the external id it needs for this entity type, honoring the
// caller context so a job cancellation aborts the probe. A failed call degrades
// to true (legacy conservative behavior: a plugin without the method keeps
// being queried and may mark empty).
func (a *artworkAdapter) ArtworkIDsUsable(ctx context.Context, ids provider.ExternalIDs, entityType string) bool {
	var out pluginwire.ArtworkIDsUsableResult
	params := pluginwire.ArtworkIDsUsableParams{IDs: pluginwire.ExternalIDsFromProvider(ids), Type: entityType}
	if err := a.c.call(ctx, pluginwire.MethodArtworkIDsUsable, params, &out); err != nil {
		return true
	}
	return out.Usable
}

type libraryTypeAdapter struct{ c *core }

func (a *libraryTypeAdapter) Describe(ctx context.Context) (librarytype.Descriptor, error) {
	var out pluginwire.LibraryTypeDescribeResult
	if err := a.c.call(ctx, pluginwire.MethodLibraryTypeDescribe, struct{}{}, &out); err != nil {
		return librarytype.Descriptor{}, err
	}
	return out, nil
}

func (a *libraryTypeAdapter) Classify(ctx context.Context, files []librarytype.FileFact) ([]librarytype.ClassifyResult, error) {
	var out pluginwire.LibraryTypeClassifyResult
	params := pluginwire.LibraryTypeClassifyParams{Files: files}
	if err := a.c.call(ctx, pluginwire.MethodLibraryTypeClassify, params, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}
