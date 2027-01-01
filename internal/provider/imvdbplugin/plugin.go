// Package imvdbplugin serves the IMVDb provider as a bundled stdio plugin. It
// exposes two capabilities: the core metadata provider (search/detail/map and
// artwork) and the library_type capability that registers the music_video
// library type used by the scanner (ADR-0065).
package imvdbplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/imvdb"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

// Name is the plugin id and the provider name reported at initialize.
const Name = imvdb.Name

// Namespace is the extension_data namespace owned by this plugin.
const Namespace = imvdb.Namespace

// Config is the JSON shape pushed by the host in the configure request.
type Config struct {
	APIKey string `json:"api_key"`
}

// Capabilities advertises the IMVDb library type and artwork capabilities.
func Capabilities() []string {
	// The metadata detail already carries the video still, which enrich
	// downloads into the entity asset cache as poster; IMVDb does not advertise
	// the artwork inventory capability (it would share the same media_external
	// source as the metadata payload).
	return []string{
		pluginwire.CapabilityLibraryType,
		pluginwire.CapabilityEntityType,
	}
}

var (
	_ provider.Provider                    = (*imvdb.Client)(nil)
	_ provider.ArteProvider                = (*imvdb.Client)(nil)
	_ provider.ArteProviderAtivo           = (*imvdb.Client)(nil)
	_ provider.ArtworkTypeProvider         = (*imvdb.Client)(nil)
	_ provider.ArtworkAvailabilityProvider = (*imvdb.Client)(nil)
	_ provider.ArtworkIDProvider           = (*imvdb.Client)(nil)
	_ provider.EntityTypeProvider          = (*imvdb.Client)(nil)
	_ librarytype.Provider                 = (*Handler)(nil)
)

// Handler implements plugin.Handler for IMVDb.
type Handler struct {
	client *imvdb.Client

	credMu sync.RWMutex
	cred   imvdb.Credencial
}

// NewHandler wraps client (nil builds the default client with an empty live
// credential).
func NewHandler(client *imvdb.Client) *Handler {
	if client == nil {
		client = imvdb.New(imvdb.Credencial{}, nil, "")
	}
	h := &Handler{client: client}
	client.ComFonteDeCredencial(func() imvdb.Credencial {
		h.credMu.RLock()
		defer h.credMu.RUnlock()
		return h.cred
	})
	return h
}

// Configure applies the configuration pushed by the host. Explicit empty
// api_key is accepted as the unconfigured state.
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

func parseConfig(raw json.RawMessage) (imvdb.Credencial, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return imvdb.Credencial{}, configError("missing configuration")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return imvdb.Credencial{}, configError("invalid configuration JSON")
	}
	if fields == nil {
		return imvdb.Credencial{}, configError("missing configuration")
	}
	value, ok := fields["api_key"]
	if !ok {
		return imvdb.Credencial{}, configError("missing configuration field api_key")
	}
	if string(bytes.TrimSpace(value)) == "null" {
		return imvdb.Credencial{}, configError("invalid configuration: api_key must be a string")
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return imvdb.Credencial{}, configError("invalid configuration: " + err.Error())
	}
	return imvdb.Credencial{APIKey: strings.TrimSpace(cfg.APIKey)}, nil
}

func decodeParams(params json.RawMessage, dst any) error {
	if err := json.Unmarshal(params, dst); err != nil {
		return &plugin.Error{Code: plugin.CodeInvalidParams, Message: "invalid params: " + err.Error()}
	}
	return nil
}

const redactionMarker = "***"

var apiKeyPattern = regexp.MustCompile(`(?i)(api_key=)[^&"\s]+`)

func (h *Handler) redactCredentials(message string) string {
	h.credMu.RLock()
	secret := h.cred.APIKey
	h.credMu.RUnlock()
	if secret != "" {
		message = strings.ReplaceAll(message, secret, redactionMarker)
		if escaped := url.QueryEscape(secret); escaped != secret {
			message = strings.ReplaceAll(message, escaped, redactionMarker)
		}
	}
	return apiKeyPattern.ReplaceAllString(message, "${1}"+redactionMarker)
}

func (h *Handler) mapProviderError(err error) error {
	if err == nil {
		return nil
	}
	message := h.redactCredentials(err.Error())
	if errors.Is(err, provider.ErrNaoEncontrado) {
		return &plugin.Error{Code: pluginwire.CodeNotFound, Message: message}
	}
	data, _ := json.Marshal(pluginwire.ProviderErrorData{Code: "imvdb_error", Message: message})
	return &plugin.Error{Code: pluginwire.CodeProviderError, Message: "imvdb provider failure", Data: data}
}

// Describe implements the library_type capability.
func (h *Handler) Describe(context.Context) (librarytype.Descriptor, error) {
	return librarytype.Descriptor{
		Type:        imvdb.EntityType,
		ContentType: imvdb.EntityType,
		EntityType:  imvdb.EntityType,
		Name:        "Music Videos",
		Description: "Music video library: clips are independent works with an artist field in the plugin extension_data namespace.",
		Namespace:   Namespace,
		Labels:      map[string]string{"en": "Music Videos", "pt-BR": "Videoclipes", "es": "Videos musicales"},
		Extensions: []string{
			".mp4", ".mkv", ".mov", ".avi", ".webm", ".m4v", ".wmv", ".flv",
		},
	}, nil
}

// Classify implements the library_type capability. It is pure: it only reads
// the file facts handed by the host and parses names/paths.
func (h *Handler) Classify(_ context.Context, files []librarytype.FileFact) ([]librarytype.ClassifyResult, error) {
	out := make([]librarytype.ClassifyResult, 0, len(files))
	prefixCountsByDir := make(map[string]map[string]int)
	for _, f := range files {
		counts := prefixCountsByDir[f.Dir]
		if counts == nil {
			counts = make(map[string]int, len(f.Siblings))
			for _, sibling := range f.Siblings {
				if parsed := parseClipName(sibling); parsed.title != "" {
					counts[clipPrefix(parsed)]++
				}
			}
			prefixCountsByDir[f.Dir] = counts
		}
		out = append(out, classifyFileWithCounts(f, counts))
	}
	return out, nil
}

type parsedClip struct {
	artist string
	title  string
	year   string
	imvdb  string
}

func (p parsedClip) strong() bool {
	return p.artist != "" || p.year != "" || p.imvdb != ""
}

func (p parsedClip) confidence() float64 {
	switch {
	case p.imvdb != "":
		return 100
	case p.title == "":
		return 0
	case p.artist != "" || p.year != "":
		return 70
	default:
		return 40
	}
}

var (
	reImvdbID     = regexp.MustCompile(`(?i)\[\s*imvdb(?:id)?[\s_-]?(\d+)\s*\]`)
	reYearParen   = regexp.MustCompile(`\((?:19|20)\d{2}\)`)
	reYearEnd     = regexp.MustCompile(`(?:^|[\s._-])((?:19|20)\d{2})(?:$|[\s._-])`)
	reYearAny     = regexp.MustCompile(`(?:19|20)\d{2}`)
	reSpaces      = regexp.MustCompile(`\s+`)
	reVersionTail = regexp.MustCompile(`(?i)\s*[-_. ]\s*(?:4k|8k|2160p|1080p|720p|480p|hq|hd)(?:\b.*)?$`)
)

func parseClipName(raw string) parsedClip {
	s := strings.TrimSpace(raw)
	if s == "" {
		return parsedClip{}
	}
	var p parsedClip
	if m := reImvdbID.FindStringSubmatch(s); len(m) > 1 {
		p.imvdb = m[1]
		s = strings.Replace(s, m[0], " ", 1)
	}
	if loc := reYearParen.FindStringIndex(s); loc != nil {
		p.year = reYearAny.FindString(s[loc[0]:loc[1]])
		s = s[:loc[0]] + " " + s[loc[1]:]
	} else if m := reYearEnd.FindStringSubmatch(s); len(m) > 1 {
		p.year = m[1]
		idx := strings.LastIndex(s, m[1])
		if idx >= 0 {
			s = s[:idx] + " " + s[idx+len(m[1]):]
		}
	}
	s = reSpaces.ReplaceAllString(s, " ")
	s = strings.Trim(s, " \t.-_[]()")
	if idx := strings.Index(s, " - "); idx >= 0 {
		p.artist = strings.Trim(s[:idx], " \t.-_")
		p.title = strings.Trim(s[idx+3:], " \t.-_")
	} else {
		p.title = s
	}
	p.title = strings.TrimSpace(reVersionTail.ReplaceAllString(p.title, ""))
	p.title = strings.Trim(p.title, " \t.-_")
	if p.title == "" && p.artist != "" {
		p.title = p.artist
		p.artist = ""
	}
	return p
}

func classifyFileWithCounts(f librarytype.FileFact, prefixCounts map[string]int) librarytype.ClassifyResult {
	cleanPath := filepath.ToSlash(strings.TrimSpace(f.Path))
	dir := filepath.ToSlash(strings.Trim(strings.TrimSpace(f.Dir), "/"))
	if dir == "." {
		dir = ""
	}
	name := strings.TrimSpace(f.Name)
	if name == "" && cleanPath != "" {
		name = strings.TrimSuffix(filepath.Base(cleanPath), filepath.Ext(cleanPath))
	}

	var chosen parsedClip
	var groupKey string
	siblingCount := f.SiblingCount
	if siblingCount == 0 {
		siblingCount = len(f.Siblings)
	}
	if dir != "" {
		folderBase := filepath.Base(dir)
		folderParsed := parseClipName(folderBase)
		if siblingCount <= 1 || folderParsed.strong() {
			chosen = folderParsed
			if chosen.title == "" {
				chosen.title = folderBase
			}
			groupKey = dir
		}
	}
	if groupKey == "" {
		chosen = parseClipName(name)
		groupKey = cleanPath
		if groupKey == "" {
			groupKey = name
		}
		// Loose files with the same parsed prefix in the same directory are
		// versions of one clip: group by the normalized prefix rather than by
		// the full path.
		if chosen.title != "" && chosen.strong() && siblingCount > 1 {
			prefix := clipPrefix(chosen)
			if prefixCounts[prefix] > 1 {
				groupKey = "clip:" + dir + ":" + strings.ToLower(prefix)
			}
		}
	}
	title := chosen.title
	if title == "" {
		title = name
	}
	confidence := chosen.confidence()
	if title == "" {
		confidence = 0
	}
	result := librarytype.ClassifyResult{
		Path:       f.Path,
		GroupKey:   groupKey,
		Title:      title,
		Artist:     chosen.artist,
		Year:       chosen.year,
		Confidence: confidence,
	}
	if chosen.imvdb != "" {
		result.ExternalIDs = map[string]string{"imvdb": chosen.imvdb}
	}
	return result
}

func clipPrefix(p parsedClip) string {
	if p.title == "" {
		return ""
	}
	return strings.TrimSpace(p.artist + "|" + p.title + "|" + p.year)
}

// Handle dispatches one wire method.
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
		out, err := h.client.BuscarDetalhe(ctx, p.SourceID, p.Type, p.Langs)
		if err != nil {
			return nil, h.mapProviderError(err)
		}
		return pluginwire.DetailPayload{Payload: out}, nil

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
		return pluginwire.ArtworkAvailableResult{Available: h.client.ArtworkAvailableForType(p.Type)}, nil

	case pluginwire.MethodArtworkIDsUsable:
		var p pluginwire.ArtworkIDsUsableParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return pluginwire.ArtworkIDsUsableResult{Usable: h.client.ArtworkIDsUsable(ctx, p.IDs.ToProvider(), p.Type)}, nil

	case pluginwire.MethodLibraryTypeDescribe:
		out, err := h.Describe(ctx)
		if err != nil {
			return nil, err
		}
		return out, nil

	case pluginwire.MethodLibraryTypeClassify:
		var p pluginwire.LibraryTypeClassifyParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		items, err := h.Classify(ctx, p.Files)
		if err != nil {
			return nil, err
		}
		return pluginwire.LibraryTypeClassifyResult{Items: items}, nil

	case pluginwire.MethodSupportsEntityType:
		var p pluginwire.SupportsEntityTypeParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return pluginwire.SupportsEntityTypeResult{Supported: h.client.SupportsEntityType(p.Type)}, nil

	default:
		return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "unknown method " + method}
	}
}

// ServeConfig configures the plugin side.
type ServeConfig struct {
	Version string
	Client  *imvdb.Client
	Stdin   io.Reader
	Stdout  io.Writer
}

// Serve runs the IMVDb plugin protocol on stdio.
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
