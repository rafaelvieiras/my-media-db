// Package tmdbplugin serves the TMDB provider (internal/provider/tmdb) as a
// version 1 provider plugin over the JSON-RPC 2.0 stdio transport of
// internal/plugin. It delegates every call to a tmdb.Client -- no HTTP or
// mapping logic is reimplemented here.
//
// The process is started as `mymediadb plugin tmdb`, reads configuration only
// from the configure request over stdio (never argv or env) and advertises
// exactly the optional capabilities that tmdb.Client implements, so the host
// facade exposes the same provider surface as the in-process client.
//
// Pure payload methods (map_detail, similar, tvdb_id_from_detail) are called
// at read time for every media_external row. Through the plugin each call is a
// stdio round trip bounded by pluginhost.Options.CallTimeout (15s default,
// 10s in cmd/mymediadb). To avoid re-parsing and re-mapping the same payload
// repeatedly, the handler keeps a small bounded LRU cache keyed by method and
// the SHA-256 of the opaque payload bytes; the round trip itself remains, but
// it is cheap and bounded.
package tmdbplugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
)

// Name is the provider name reported in the initialize manifest. The rest of
// the server keeps resolving the provider by the exact name "tmdb".
const Name = "tmdb"

// Config is the JSON shape pushed by the host in the configure request's
// `config` field. The field names match the TMDB integration descriptor
// (token/api_key). Both fields are always emitted by the host so an explicit
// pair of empty strings is distinguishable from a malformed configuration:
// empty values mean "unconfigured" (ADR-0056: the provider still exists and
// answers nothing), while a config that omits both credential fields is
// rejected with CodeConfigError.
type Config struct {
	Token  string `json:"token"`
	APIKey string `json:"api_key"`
}

// Capabilities returns the optional capabilities advertised by the TMDB
// plugin, in the order of pluginwire's capability list. Every one of them is
// implemented by *tmdb.Client.
func Capabilities() []string {
	return []string{
		pluginwire.CapabilityCollection,
		pluginwire.CapabilityAlternativeTitles,
		pluginwire.CapabilitySeries,
		pluginwire.CapabilitySeriesRich,
		pluginwire.CapabilityTvdbCross,
		pluginwire.CapabilitySimilar,
		pluginwire.CapabilityPerson,
		pluginwire.CapabilityIDResolver,
	}
}

// Compile-time proof that the advertised manifest matches tmdb.Client exactly.
var (
	_ provider.Provider                  = (*tmdb.Client)(nil)
	_ provider.ColecaoProvider           = (*tmdb.Client)(nil)
	_ provider.TituloAlternativoProvider = (*tmdb.Client)(nil)
	_ provider.SerieProvider             = (*tmdb.Client)(nil)
	_ provider.SerieRicoProvider         = (*tmdb.Client)(nil)
	_ provider.TvdbCruzadoProvider       = (*tmdb.Client)(nil)
	_ provider.SimilarProvider           = (*tmdb.Client)(nil)
	_ provider.PessoaProvider            = (*tmdb.Client)(nil)
	_ provider.ResolvedorDeID            = (*tmdb.Client)(nil)
)

// Handler implements plugin.Handler for the TMDB provider. It owns the live
// credential (updated by Configure) and the bounded pure-method cache.
type Handler struct {
	client *tmdb.Client
	cache  *payloadCache

	credMu sync.RWMutex
	cred   tmdb.Credencial
}

// NewHandler wraps client (a nil client builds the default TMDB client with an
// empty credential) and binds its credential source to the handler, so a
// configure request takes effect on the next call without restarting the
// child. It matches the ADR-0056 live credential behavior in-process.
func NewHandler(client *tmdb.Client) *Handler {
	if client == nil {
		client = tmdb.New(tmdb.Credencial{}, nil, "")
	}
	h := &Handler{
		client: client,
		cache:  newPayloadCache(defaultCacheEntries),
	}
	client.ComFonteDeCredencial(func() tmdb.Credencial {
		h.credMu.RLock()
		defer h.credMu.RUnlock()
		return h.cred
	})
	return h
}

// Configure parses and applies the configuration pushed by the host. It
// returns a JSON-RPC config_error when the configuration is malformed or
// omits both credential fields. Explicit empty values are accepted as the
// unconfigured state (ADR-0056).
func (h *Handler) Configure(raw json.RawMessage) error {
	cred, err := parseConfig(raw)
	if err != nil {
		return err
	}
	h.credMu.Lock()
	h.cred = cred
	h.credMu.Unlock()
	return nil
}

func configError(message string) error {
	return &plugin.Error{Code: pluginwire.CodeConfigError, Message: message}
}

func parseConfig(raw json.RawMessage) (tmdb.Credencial, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return tmdb.Credencial{}, configError("missing credential in configuration")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return tmdb.Credencial{}, configError("invalid configuration JSON")
	}
	if fields == nil {
		return tmdb.Credencial{}, configError("missing credential in configuration")
	}
	_, hasToken := fields["token"]
	_, hasAPIKey := fields["api_key"]
	if !hasToken && !hasAPIKey {
		return tmdb.Credencial{}, configError("missing credential in configuration")
	}
	// JSON null unmarshals into a string as "" without an error; reject it so
	// {"token":null} is a config_error instead of being mistaken for an
	// explicit empty credential (which ADR-0056 accepts as unconfigured).
	for _, field := range []string{"token", "api_key"} {
		value, ok := fields[field]
		if !ok {
			continue
		}
		if string(bytes.TrimSpace(value)) == "null" {
			return tmdb.Credencial{}, configError("invalid configuration: " + field + " must be a string")
		}
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return tmdb.Credencial{}, configError("invalid configuration: " + err.Error())
	}
	return tmdb.Credencial{Token: cfg.Token, APIKey: cfg.APIKey}, nil
}

func decodeParams(params json.RawMessage, dst any) error {
	if err := json.Unmarshal(params, dst); err != nil {
		return &plugin.Error{Code: plugin.CodeInvalidParams, Message: "invalid params: " + err.Error()}
	}
	return nil
}

// redactionMarker replaces configured credential values leaked into messages
// sent over the wire.
const redactionMarker = "***"

// apiKeyQueryPattern catches api_key values in transport error URLs even when
// the credential changed while the request was in flight.
var apiKeyQueryPattern = regexp.MustCompile(`(?i)(api_key=)[^&"\s]+`)

// redactCredentials removes the configured credential values (and their
// URL-encoded forms, since the v3 api_key travels in the query string and
// transport errors embed the full URL) from a message before it crosses the
// plugin boundary. Empty values are ignored; any remaining api_key query
// parameter is masked structurally.
func redactCredentials(message string, secrets ...string) string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		message = strings.ReplaceAll(message, secret, redactionMarker)
		if escaped := url.QueryEscape(secret); escaped != secret {
			message = strings.ReplaceAll(message, escaped, redactionMarker)
		}
	}
	return apiKeyQueryPattern.ReplaceAllString(message, "${1}"+redactionMarker)
}

// redactCredentials scrubs the handler's currently configured credential from
// message. The credential is guarded by credMu like every other read.
func (h *Handler) redactCredentials(message string) string {
	h.credMu.RLock()
	cred := h.cred
	h.credMu.RUnlock()
	return redactCredentials(message, cred.Token, cred.APIKey)
}

// mapProviderError translates a tmdb.Client error into the wire error codes:
// provider.ErrNaoEncontrado becomes CodeNotFound (the host turns it back into
// provider.ErrNaoEncontrado) and every other failure becomes CodeProviderError
// with a stable machine-readable code in Data. The configured credential
// values are redacted from the message before it is sent to the host, because
// transport errors can embed the request URL (with api_key in the query).
func (h *Handler) mapProviderError(err error) error {
	if err == nil {
		return nil
	}
	message := h.redactCredentials(err.Error())
	if errors.Is(err, provider.ErrNaoEncontrado) {
		return &plugin.Error{Code: pluginwire.CodeNotFound, Message: message}
	}
	data, _ := json.Marshal(pluginwire.ProviderErrorData{
		Code:    providerErrorCode(err),
		Message: message,
	})
	return &plugin.Error{
		Code:    pluginwire.CodeProviderError,
		Message: "tmdb provider failure",
		Data:    data,
	}
}

func providerErrorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "tmdb_error"
	}
}

// Handle dispatches one wire method to tmdb.Client and converts the result to
// the wire DTOs.
func (h *Handler) Handle(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case pluginwire.MethodSearch:
		var p pluginwire.SearchParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, err := h.client.Buscar(ctx, p.Query, p.Type, p.Lang)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.ResultsFromProvider(out), nil

	case pluginwire.MethodDetail:
		var p pluginwire.DetailParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		payload, err := h.client.BuscarDetalhe(ctx, p.SourceID, p.Type, p.Langs)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.DetailPayload{Payload: payload}, nil

	case pluginwire.MethodMapDetail:
		var p pluginwire.PayloadParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return h.cached(method, p.Payload, func() (any, error) {
			return h.client.MapearDetalhe(p.Payload)
		})

	case pluginwire.MethodCollection:
		var p pluginwire.CollectionParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, err := h.client.BuscarColecao(ctx, p.ID, p.Lang)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.CollectionFromProvider(out), nil

	case pluginwire.MethodAlternateTitles:
		var p pluginwire.AlternateTitlesParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, err := h.client.BuscarTitulosAlternativos(ctx, p.Type, p.SourceID)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return out, nil

	case pluginwire.MethodSeriesTree:
		var p pluginwire.SeriesTreeParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, err := h.client.BuscarSerieArvore(ctx, p.SourceID, p.Langs)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.SeriesTreeFromProvider(out), nil

	case pluginwire.MethodSeriesRich:
		var p pluginwire.SeriesRichParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, ok, err := h.client.BuscarSerieDetalheRico(ctx, p.TvdbID, p.Langs)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.SeriesRichResult{Canonical: out, OK: ok}, nil

	case pluginwire.MethodSimilar:
		var p pluginwire.PayloadParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return h.cached(method, p.Payload, func() (any, error) {
			out, err := h.client.Similares(p.Payload)
			if err != nil {
				return nil, err
			}
			return pluginwire.SimilarsFromProvider(out), nil
		})

	case pluginwire.MethodTvdbIDFromDetail:
		var p pluginwire.PayloadParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return h.cached(method, p.Payload, func() (any, error) {
			id, ok := h.client.TvdbIDDoDetalheSerie(p.Payload)
			return pluginwire.TvdbIDResult{TvdbID: id, OK: ok}, nil
		})

	case pluginwire.MethodPersonFilmography:
		var p pluginwire.FilmographyParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, err := h.client.BuscarFilmografia(ctx, p.SourceID, p.Lang)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.CreditsFromProvider(out), nil

	case pluginwire.MethodResolveID:
		var p pluginwire.ResolveIDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, err := h.client.ResolverID(ctx, p.Reference.ToProvider(), p.Lang)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.ResultsFromProvider(out), nil

	default:
		return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "unknown method " + method}
	}
}

// cached serves a pure payload method from the bounded LRU cache when the
// method+payload pair was already mapped; otherwise it computes the value and
// stores it. Errors are not cached.
func (h *Handler) cached(method string, payload json.RawMessage, compute func() (any, error)) (any, error) {
	key := cacheKey{method: method, sum: sha256.Sum256(payload)}
	if value, ok := h.cache.get(key); ok {
		return value, nil
	}
	value, err := compute()
	if err != nil {
		return nil, h.mapProviderError(err)
	}
	h.cache.put(key, value)
	return value, nil
}

// ServeConfig configures the plugin side. Client is optional (nil builds the
// default TMDB client; tests inject an httptest-backed one), and Stdin/Stdout
// default to os.Stdin/os.Stdout in plugin.Serve.
type ServeConfig struct {
	Version string
	Client  *tmdb.Client
	Stdin   io.Reader
	Stdout  io.Writer
}

// Serve runs the TMDB plugin protocol on stdio until shutdown, stdin EOF or
// context cancellation.
func Serve(ctx context.Context, cfg ServeConfig) error {
	handler := NewHandler(cfg.Client)
	return plugin.Serve(ctx, plugin.ServeConfig{
		Name:         Name,
		Version:      cfg.Version,
		Protocol:     pluginwire.ProtocolVersion,
		Capabilities: Capabilities(),
		OnConfigure: func(_ context.Context, raw json.RawMessage) error {
			return handler.Configure(raw)
		},
		Handler: handler,
		Stdin:   cfg.Stdin,
		Stdout:  cfg.Stdout,
	})
}
