// Package pluginwire defines the wire contract, version 1, between a metadata
// provider host (internal/provider/pluginhost) and a metadata provider plugin
// process. The generic JSON-RPC stdio transport lives in internal/plugin.
//
// The wire method names are snake_case; the DTOs carry explicit snake_case
// JSON tags and map one-to-one to the provider types they mirror:
//
//	Result            <-> provider.ResultadoExterno
//	Collection        <-> provider.Colecao
//	SeriesTree        <-> provider.SerieArvore
//	Season            <-> provider.TemporadaExterna
//	Episode           <-> provider.EpisodioExterno
//	EpisodeGroup      <-> provider.EpisodeGroup
//	Number            <-> provider.Numero
//	Similar           <-> provider.Similar
//	Credit            <-> provider.CreditoFilmografia
//	IDReference       <-> provider.ReferenciaDeID
//	ExternalIDs       <-> provider.ExternalIDs
//	Artwork           <-> provider.Arte
//
// The detail payload (BuscarDetalhe) crosses as an opaque JSON payload, and
// the canonical maps returned by MapearDetalhe and BuscarSerieDetalheRico
// cross as JSON objects. Convert with the FromProvider/ToProvider helpers.
//
// initialize and shutdown are handled by internal/plugin: initialize carries
// {"protocol": ProtocolVersion} and returns plugin.Info {name, version,
// protocol, capabilities}; the manifest's capabilities list picks the
// optional wire methods the plugin answers.
//
// Error codes in the wire contract:
//
//	-32001 CodeNotFound        the item does not exist; the host maps it to
//	                           provider.ErrNaoEncontrado (errors.Is works)
//	-32002 CodeProviderError   a provider failure; Data carries a
//	                           ProviderErrorData {"code","message"}
//	-32010 CodeProtocolMismatch unsupported protocol version
//	-32011 CodeConfigError     the plugin rejected its configuration
//
// Configuration is not part of initialize: it travels in configure requests
// (ConfigureParams) after the handshake and again whenever the effective
// configuration changes, over the private stdio pipe only.
package pluginwire

import (
	"encoding/json"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
)

// ProtocolVersion is the provider wire protocol version carried by
// initialize.
const ProtocolVersion = plugin.ProtocolVersion

// JSON-RPC method names of the wire contract.
const (
	MethodInitialize          = "initialize"
	MethodConfigure           = "configure"
	MethodCancel              = "cancel"
	MethodShutdown            = "shutdown"
	MethodSearch              = "search"
	MethodDetail              = "detail"
	MethodMapDetail           = "map_detail"
	MethodCollection          = "collection"
	MethodAlternateTitles     = "alternate_titles"
	MethodSeriesTree          = "series_tree"
	MethodSeriesRich          = "series_rich"
	MethodSimilar             = "similar"
	MethodTvdbIDFromDetail    = "tvdb_id_from_detail"
	MethodPersonFilmography   = "person_filmography"
	MethodResolveID           = "resolve_id"
	MethodArtwork             = "artwork"
	MethodArtworkAvailable    = "artwork_available"
	MethodArtworkIDsUsable    = "artwork_ids_usable"
	MethodLibraryTypeDescribe = "library_type_describe"
	MethodLibraryTypeClassify = "library_type_classify"
	MethodSupportsEntityType  = "supports_entity_type"
)

// Optional capability names a plugin advertises in its initialize manifest.
// The core provider capability (search/detail/map_detail) is always present
// and is not listed.
const (
	CapabilityCollection        = "collection"
	CapabilityAlternativeTitles = "alternative_titles"
	CapabilitySeries            = "series"
	CapabilitySeriesRich        = "series_rich"
	CapabilityTvdbCross         = "tvdb_cross"
	CapabilitySimilar           = "similar"
	CapabilityPerson            = "person"
	CapabilityIDResolver        = "id_resolver"
	CapabilityArtwork           = "artwork"
	CapabilityLibraryType       = "library_type"
	CapabilityEntityType        = "entity_type"
)

// JSON-RPC application error codes of the provider wire contract.
const (
	CodeNotFound         = -32001
	CodeProviderError    = -32002
	CodeProtocolMismatch = plugin.CodeIncompatibleProtocol
	CodeConfigError      = plugin.CodeConfigError
)

// ProviderErrorData is the Data object carried by CodeProviderError.
type ProviderErrorData struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ConfigureParams is the params object of the configure request. Secrets
// travel here and never in argv or logs.
type ConfigureParams struct {
	Config json.RawMessage `json:"config"`
}

// SearchParams is the params object of the search method.
type SearchParams struct {
	Query string `json:"query"`
	Type  string `json:"type,omitempty"`
	Lang  string `json:"lang,omitempty"`
}

// DetailParams is the params object of the detail method.
type DetailParams struct {
	SourceID string   `json:"source_id"`
	Type     string   `json:"type"`
	Langs    []string `json:"langs,omitempty"`
}

// DetailPayload is the result object of the detail method.
type DetailPayload struct {
	Payload json.RawMessage `json:"payload"`
}

// PayloadParams is the params object of the pure payload methods map_detail,
// similar and tvdb_id_from_detail.
type PayloadParams struct {
	Payload json.RawMessage `json:"payload"`
}

// CollectionParams is the params object of the collection method.
type CollectionParams struct {
	ID   string `json:"id"`
	Lang string `json:"lang,omitempty"`
}

// AlternateTitlesParams is the params object of the alternate_titles method.
type AlternateTitlesParams struct {
	Type     string `json:"type"`
	SourceID string `json:"source_id"`
}

// SeriesTreeParams is the params object of the series_tree method.
type SeriesTreeParams struct {
	SourceID string   `json:"source_id"`
	Langs    []string `json:"langs,omitempty"`
}

// SeriesRichParams is the params object of the series_rich method.
type SeriesRichParams struct {
	TvdbID string   `json:"tvdb_id"`
	Langs  []string `json:"langs,omitempty"`
}

// SeriesRichResult is the result object of the series_rich method. OK=false
// is a graceful miss, not an error.
type SeriesRichResult struct {
	Canonical map[string]any `json:"canonical,omitempty"`
	OK        bool           `json:"ok"`
}

// TvdbIDResult is the result object of the tvdb_id_from_detail method.
type TvdbIDResult struct {
	TvdbID string `json:"tvdb_id,omitempty"`
	OK     bool   `json:"ok"`
}

// FilmographyParams is the params object of the person_filmography method.
type FilmographyParams struct {
	SourceID string `json:"source_id"`
	Lang     string `json:"lang,omitempty"`
}

// ResolveIDParams is the params object of the resolve_id method.
type ResolveIDParams struct {
	Reference IDReference `json:"reference"`
	Lang      string      `json:"lang,omitempty"`
}

// ArtworkParams is the params object of the artwork method.
type ArtworkParams struct {
	IDs   ExternalIDs `json:"ids"`
	Type  string      `json:"type"`
	Langs []string    `json:"langs,omitempty"`
}

// ArtworkAvailableParams is the params object of the artwork_available method.
// Type is optional: when set, the plugin answers availability for that entity
// type only (configured credential AND the type enabled, ADR-0057); when empty,
// availability means "has a usable credential" (generic availability).
type ArtworkAvailableParams struct {
	Type string `json:"type,omitempty"`
}

// ArtworkAvailableResult is the result object of the artwork_available method.
type ArtworkAvailableResult struct {
	Available bool `json:"available"`
}

// ArtworkIDsUsableParams is the params object of the artwork_ids_usable method.
type ArtworkIDsUsableParams struct {
	IDs  ExternalIDs `json:"ids"`
	Type string      `json:"type"`
}

// ArtworkIDsUsableResult is the result object of the artwork_ids_usable method.
type ArtworkIDsUsableResult struct {
	Usable bool `json:"usable"`
}

// LibraryTypeDescribeResult is the result object of library_type_describe.
type LibraryTypeDescribeResult = librarytype.Descriptor

// LibraryTypeClassifyParams is the params object of library_type_classify.
type LibraryTypeClassifyParams struct {
	Files []librarytype.FileFact `json:"files"`
}

// LibraryTypeClassifyResult is the result object of library_type_classify.
type LibraryTypeClassifyResult struct {
	Items []librarytype.ClassifyResult `json:"items"`
}

// SupportsEntityTypeParams is the params object of supports_entity_type.
type SupportsEntityTypeParams struct {
	Type string `json:"type"`
}

// SupportsEntityTypeResult is the result object of supports_entity_type.
type SupportsEntityTypeResult struct {
	Supported bool `json:"supported"`
}
