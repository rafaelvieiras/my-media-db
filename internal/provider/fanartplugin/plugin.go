// Package fanartplugin serves the fanart.tv provider (internal/provider/fanarttv)
// as a version 1 provider plugin over the JSON-RPC 2.0 stdio transport of
// internal/plugin. It delegates every call to a fanarttv.Client -- no HTTP or
// mapping logic is reimplemented here.
//
// The process is started as `mymediadb plugin fanarttv`, reads configuration
// only from the configure request over stdio (never argv or env) and advertises
// exactly the artwork capability that fanarttv.Client implements, so the host
// facade exposes both provider.ArteProvider and provider.ArteProviderAtivo.
package fanartplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fanarttv"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

// Name is the provider name reported in the initialize manifest. The rest of
// the server keeps resolving the provider by the exact name "fanarttv".
const Name = "fanarttv"

// Config is the JSON shape pushed by the host in the configure request's
// `config` field. The field names match the fanart.tv integration descriptor
// (api_key and tipos; tipos arrives comma-separated like the multi field in
// integration_config). Both fields are always emitted by the host so an
// explicit pair of empty strings is distinguishable from a malformed
// configuration: empty values mean "unconfigured" (ADR-0056), while a config
// that omits both fields is rejected with CodeConfigError.
type Config struct {
	APIKey string `json:"api_key"`
	Tipos  string `json:"tipos"`
}

// Capabilities returns the optional capabilities advertised by the fanart.tv
// plugin. fanart.tv is a source dedicated to art, so artwork is the only one.
func Capabilities() []string {
	return []string{pluginwire.CapabilityArtwork}
}

// Compile-time proof that the advertised manifest matches fanarttv.Client
// exactly.
var (
	_ provider.Provider                    = (*fanarttv.Client)(nil)
	_ provider.ArteProvider                = (*fanarttv.Client)(nil)
	_ provider.ArteProviderAtivo           = (*fanarttv.Client)(nil)
	_ provider.ArtworkTypeProvider         = (*fanarttv.Client)(nil)
	_ provider.ArtworkAvailabilityProvider = (*fanarttv.Client)(nil)
)

// Handler implements plugin.Handler for the fanart.tv provider. It owns the
// live credential (updated by Configure).
type Handler struct {
	client *fanarttv.Client

	credMu sync.RWMutex
	cred   fanarttv.Credencial
}

// NewHandler wraps client (a nil client builds the default fanart.tv client
// with an empty credential) and binds its credential source to the handler, so
// a configure request takes effect on the next call without restarting the
// child. It matches the ADR-0056 live credential behavior in-process.
func NewHandler(client *fanarttv.Client) *Handler {
	if client == nil {
		client = fanarttv.New(fanarttv.Credencial{}, nil, "")
	}
	h := &Handler{client: client}
	client.ComFonteDeCredencial(func() fanarttv.Credencial {
		h.credMu.RLock()
		defer h.credMu.RUnlock()
		return h.cred
	})
	return h
}

// Configure parses and applies the configuration pushed by the host. It
// returns a JSON-RPC config_error when the configuration is malformed or
// omits both fields. Explicit empty values are accepted as the unconfigured
// state (ADR-0056).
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

func parseConfig(raw json.RawMessage) (fanarttv.Credencial, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return fanarttv.Credencial{}, configError("missing configuration")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fanarttv.Credencial{}, configError("invalid configuration JSON")
	}
	if fields == nil {
		return fanarttv.Credencial{}, configError("missing configuration")
	}
	_, hasAPIKey := fields["api_key"]
	_, hasTipos := fields["tipos"]
	if !hasAPIKey && !hasTipos {
		return fanarttv.Credencial{}, configError("missing configuration fields")
	}
	// JSON null unmarshals into a string as "" without an error; reject it so
	// {"api_key":null} is a config_error instead of being mistaken for an
	// explicit empty credential (which ADR-0056 accepts as unconfigured).
	for _, field := range []string{"api_key", "tipos"} {
		value, ok := fields[field]
		if !ok {
			continue
		}
		if string(bytes.TrimSpace(value)) == "null" {
			return fanarttv.Credencial{}, configError("invalid configuration: " + field + " must be a string")
		}
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fanarttv.Credencial{}, configError("invalid configuration: " + err.Error())
	}
	return fanarttv.Credencial{
		APIKey: cfg.APIKey,
		Tipos:  fanarttv.TiposHabilitados(map[string]string{"tipos": cfg.Tipos}),
	}, nil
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
// the credential changed while the request was in flight (so the literal
// current secret no longer matches the URL).
var apiKeyQueryPattern = regexp.MustCompile(`(?i)(api_key=)[^&"\s]+`)

// redactCredentials removes the configured credential values (and their
// URL-encoded forms, since the fanart.tv api_key travels in the query string
// and transport errors embed the full URL) from a message before it crosses
// the plugin boundary. Empty values are ignored; any remaining api_key query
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

// redactCredentials scrubs the handler's currently configured api_key from
// message. The credential is guarded by credMu like every other read.
func (h *Handler) redactCredentials(message string) string {
	h.credMu.RLock()
	cred := h.cred
	h.credMu.RUnlock()
	return redactCredentials(message, cred.APIKey)
}

// availableForType reports whether the plugin can answer artwork for
// entityType right now: a configured API key AND, when a type is requested, the
// type enabled in the live credential (ADR-0057). An empty type asks generic
// availability (key configured), preserving ArtesDisponiveis semantics.
func (h *Handler) availableForType(entityType string) bool {
	h.credMu.RLock()
	cred := h.cred
	h.credMu.RUnlock()
	if cred.APIKey == "" {
		return false
	}
	return entityType == "" || cred.Habilita(entityType)
}

// providerErrorCode maps context and provider failures to stable wire codes.
func providerErrorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "fanarttv_error"
	}
}

// mapProviderError translates a fanarttv.Client error into CodeProviderError
// with a stable code in Data. Every error message, including transport
// timeouts and cancellations that embed the request URL, is redacted before
// it is sent to the host so the API key never crosses the wire or reaches a
// log.
func (h *Handler) mapProviderError(err error) error {
	if err == nil {
		return nil
	}
	message := h.redactCredentials(err.Error())
	data, _ := json.Marshal(pluginwire.ProviderErrorData{
		Code:    providerErrorCode(err),
		Message: message,
	})
	return &plugin.Error{
		Code:    pluginwire.CodeProviderError,
		Message: "fanarttv provider failure",
		Data:    data,
	}
}

// Handle dispatches one wire method to fanarttv.Client and converts the
// result to the wire DTOs.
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
		out, err := h.client.MapearDetalhe(p.Payload)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return out, nil

	case pluginwire.MethodArtwork:
		var p pluginwire.ArtworkParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		out, err := h.client.BuscarArtes(ctx, p.IDs.ToProvider(), p.Type, p.Langs)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.ArtworksFromProvider(out), nil

	case pluginwire.MethodArtworkAvailable:
		var p pluginwire.ArtworkAvailableParams
		if len(bytes.TrimSpace(params)) > 0 {
			if err := decodeParams(params, &p); err != nil {
				return nil, err
			}
		}
		return pluginwire.ArtworkAvailableResult{Available: h.availableForType(p.Type)}, nil

	case pluginwire.MethodArtworkIDsUsable:
		var p pluginwire.ArtworkIDsUsableParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return pluginwire.ArtworkIDsUsableResult{Usable: h.client.ArtworkIDsUsable(ctx, p.IDs.ToProvider(), p.Type)}, nil

	default:
		return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "unknown method " + method}
	}
}

// ServeConfig configures the plugin side. Client is optional (nil builds the
// default fanart.tv client; tests inject an httptest-backed one), and
// Stdin/Stdout default to os.Stdin/os.Stdout in plugin.Serve.
type ServeConfig struct {
	Version string
	Client  *fanarttv.Client
	Stdin   io.Reader
	Stdout  io.Writer
}

// Serve runs the fanart.tv plugin protocol on stdio until shutdown, stdin EOF
// or context cancellation.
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
