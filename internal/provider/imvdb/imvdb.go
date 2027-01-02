// Package imvdb implements the IMVDb (Internet Music Video Database) provider.
//
// IMVDb serves music videos only: the provider answers type "music_video" and
// returns no results for other types (ADR-0057). Authentication uses the
// IMVDB-APP-KEY header; the credential is read through a live source so a key
// saved in the Plugins page applies without restarting the process.
package imvdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

const (
	// userAgent identifies the client to IMVDb. The default Go HTTP user
	// agent is blocked by the site's Cloudflare rules with an HTML block page
	// instead of the JSON API response.
	userAgent = "my-media-db/imvdb"
	// Name is the provider name and the plugin id.
	Name = "imvdb"
	// EntityType is the only entity type the provider serves.
	EntityType = "music_video"
	// Namespace is the extension_data namespace owned by the plugin.
	Namespace = "plugin.imvdb@1"
	// baseURLDefault is the stable IMVDb API v1 base.
	baseURLDefault = "https://imvdb.com/api/v1"
	// timeoutDefault bounds one request.
	timeoutDefault = 10 * time.Second
	// maxResponseBytes guards against oversized payloads.
	maxResponseBytes = 8 << 20
)

// Credencial is the resolved IMVDb credential.
type Credencial struct {
	APIKey string
}

// Configurada reports whether the credential can be used.
func (c Credencial) Configurada() bool {
	return strings.TrimSpace(c.APIKey) != ""
}

// Client is the IMVDb provider. httpClient and baseURL are injectable for
// tests so no real network is needed behind an httptest.Server.
type Client struct {
	cred       Credencial
	source     func() Credencial
	mu         sync.RWMutex
	httpClient *http.Client
	baseURL    string
}

// New builds the IMVDb client. A nil httpClient uses a 10s client; an empty
// baseURL uses the production API.
func New(cred Credencial, httpClient *http.Client, baseURL string) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeoutDefault}
	}
	if baseURL == "" {
		baseURL = baseURLDefault
	}
	return &Client{
		cred:       cred,
		source:     func() Credencial { return cred },
		httpClient: httpClient,
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

// ComFonteDeCredencial binds a live credential supplier, matching the other
// providers (ADR-0056): a configure request applies to the next call.
func (c *Client) ComFonteDeCredencial(source func() Credencial) {
	if source == nil {
		return
	}
	c.mu.Lock()
	c.source = source
	c.mu.Unlock()
}

func (c *Client) credencialAtual() Credencial {
	c.mu.RLock()
	source := c.source
	c.mu.RUnlock()
	if source == nil {
		return Credencial{}
	}
	return source()
}

// Nome implements provider.Provider.
func (c *Client) Nome() string { return Name }

// SupportsEntityType implements provider.EntityTypeProvider: IMVDb serves only
// music_video (ADR-0057).
func (c *Client) SupportsEntityType(entityType string) bool { return entityType == EntityType }

// Buscar searches IMVDb videos. Only music_video is served; other types return
// no results without touching the network.
func (c *Client) Buscar(ctx context.Context, query, tipo, lang string) ([]provider.ResultadoExterno, error) {
	if query == "" || (tipo != "" && tipo != EntityType) {
		return nil, nil
	}
	if !c.credencialAtual().Configurada() {
		return nil, nil
	}
	var payload searchResponse
	params := url.Values{"q": {query}, "per_page": {"25"}}
	if err := c.getJSON(ctx, "/search/videos", params, &payload); err != nil {
		return nil, err
	}
	out := make([]provider.ResultadoExterno, 0, len(payload.Results))
	for _, item := range payload.Results {
		out = append(out, item.toProvider())
	}
	return out, nil
}

// BuscarDetalhe fetches the raw JSON detail of one music video.
func (c *Client) BuscarDetalhe(ctx context.Context, sourceID, tipo string, langs []string) (json.RawMessage, error) {
	if tipo != EntityType {
		return nil, provider.ErrNaoEncontrado
	}
	if strings.TrimSpace(sourceID) == "" {
		return nil, fmt.Errorf("imvdb: empty source id")
	}
	if !c.credencialAtual().Configurada() {
		return nil, provider.ErrNaoEncontrado
	}
	params := url.Values{"include": {"credits,sources"}}
	raw, err := c.getBytes(ctx, "/video/"+url.PathEscape(sourceID), params)
	if err != nil {
		return nil, err
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("imvdb: invalid detail payload")
	}
	return json.RawMessage(raw), nil
}

// MapearDetalhe maps an IMVDb video detail to the canonical map. It is pure:
// no network and no database.
func (c *Client) MapearDetalhe(raw json.RawMessage) (map[string]any, error) {
	var detail videoDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		return nil, fmt.Errorf("imvdb: mapping detail: %w", err)
	}
	title := strings.TrimSpace(detail.SongTitle)
	if title == "" {
		title = strings.TrimSpace(detail.Title)
	}
	out := map[string]any{}
	if title != "" {
		out["title"] = title
		out["original_title"] = title
	}
	if detail.Year > 0 {
		out["release_date"] = fmt.Sprintf("%04d-01-01", detail.Year)
	}
	if poster := detail.ImageURL(); poster != "" {
		out["poster_url"] = poster
	}
	artists := detail.artistNames()
	ns := map[string]any{}
	if len(artists) > 0 {
		ns["artist"] = strings.Join(artists, ", ")
		ns["artists"] = artists
	}
	if detail.Year > 0 {
		ns["year"] = detail.Year
	}
	if detail.VersionName != nil && strings.TrimSpace(*detail.VersionName) != "" {
		ns["version"] = strings.TrimSpace(*detail.VersionName)
	}
	if detail.URL != "" {
		ns["imvdb_url"] = detail.URL
	}
	if poster := detail.ImageURL(); poster != "" {
		ns["thumbnail_url"] = poster
	}
	if director := detail.director(); director != "" {
		ns["director"] = director
	}
	if len(ns) > 0 {
		out["extension_data"] = map[string]any{Namespace: ns}
	}
	return out, nil
}

// BuscarArtes returns the music video still as poster artwork. IMVDb does not
// serve fanart/logo kinds, so poster is the only inventory item.
func (c *Client) BuscarArtes(ctx context.Context, ids provider.ExternalIDs, tipo string, langs []string) ([]provider.Arte, error) {
	if tipo != EntityType || strings.TrimSpace(ids.Imvdb) == "" || !c.credencialAtual().Configurada() {
		return nil, nil
	}
	raw, err := c.BuscarDetalhe(ctx, ids.Imvdb, EntityType, langs)
	if err != nil {
		if errors.Is(err, provider.ErrNaoEncontrado) {
			return nil, nil
		}
		return nil, err
	}
	campos, err := c.MapearDetalhe(raw)
	if err != nil {
		return nil, err
	}
	poster, _ := campos["poster_url"].(string)
	if poster == "" {
		return nil, nil
	}
	return []provider.Arte{{Kind: "poster", URL: poster}}, nil
}

// ArtesDisponiveis implements provider.ArteProviderAtivo.
func (c *Client) ArtesDisponiveis() bool { return c.credencialAtual().Configurada() }

// SupportsArtworkType implements provider.ArtworkTypeProvider.
func (c *Client) SupportsArtworkType(entityType string) bool {
	return entityType == EntityType
}

// ArtworkAvailableForType implements provider.ArtworkAvailabilityProvider.
func (c *Client) ArtworkAvailableForType(entityType string) bool {
	if !c.credencialAtual().Configurada() {
		return false
	}
	return entityType == "" || entityType == EntityType
}

// ArtworkIDsUsable implements provider.ArtworkIDProvider without network calls.
func (c *Client) ArtworkIDsUsable(_ context.Context, ids provider.ExternalIDs, entityType string) bool {
	return entityType == EntityType && strings.TrimSpace(ids.Imvdb) != ""
}

func (c *Client) getJSON(ctx context.Context, path string, params url.Values, dst any) error {
	raw, err := c.getBytes(ctx, path, params)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("imvdb: invalid response: %w", err)
	}
	return nil
}

func (c *Client) getBytes(ctx context.Context, path string, params url.Values) ([]byte, error) {
	endpoint := c.baseURL + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if key := strings.TrimSpace(c.credencialAtual().APIKey); key != "" {
		req.Header.Set("IMVDB-APP-KEY", key)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, provider.ErrNaoEncontrado
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("imvdb: unexpected status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("imvdb: reading response: %w", err)
	}
	return raw, nil
}

type searchResponse struct {
	Results []videoResult `json:"results"`
}

type videoResult struct {
	ID          json.Number `json:"id"`
	SongTitle   string      `json:"song_title"`
	Year        int         `json:"year"`
	URL         string      `json:"url"`
	Image       videoImage  `json:"image"`
	Artists     []artist    `json:"artists"`
	ImageLegacy string      `json:"image_url,omitempty"`
}

type videoDetail struct {
	ID          json.Number    `json:"id"`
	SongTitle   string         `json:"song_title"`
	Title       string         `json:"title"`
	Year        int            `json:"year"`
	URL         string         `json:"url"`
	VersionName *string        `json:"version_name"`
	Image       videoImage     `json:"image"`
	ImageLegacy string         `json:"image_url,omitempty"`
	Artists     []artist       `json:"artists"`
	Directors   []creditEntry  `json:"directors"`
	Credits     creditsPayload `json:"credits"`
}

type videoImage struct {
	O string `json:"o"`
	L string `json:"l"`
	B string `json:"b"`
	T string `json:"t"`
}

type artist struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type creditEntry struct {
	EntityName   string `json:"entity_name"`
	Role         string `json:"role"`
	Job          string `json:"job"`
	PositionName string `json:"position_name"`
	PositionCode string `json:"position_code"`
}

// creditsPayload accepts both IMVDb payload shapes: the grouped object returned
// with include=credits ({total_credits, crew, cast}) and the flat array used by
// older fixtures/integrations.
type creditsPayload struct {
	entries []creditEntry
}

func (c *creditsPayload) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	switch trimmed[0] {
	case '[':
		var list []creditEntry
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		c.entries = list
	case '{':
		var group struct {
			Crew []creditEntry `json:"crew"`
			Cast []creditEntry `json:"cast"`
		}
		if err := json.Unmarshal(trimmed, &group); err != nil {
			return err
		}
		c.entries = append(group.Crew, group.Cast...)
	default:
		return fmt.Errorf("imvdb: unexpected credits payload")
	}
	return nil
}

func (v videoResult) toProvider() provider.ResultadoExterno {
	id := strings.TrimSpace(v.ID.String())
	out := provider.ResultadoExterno{
		Source:   Name,
		SourceID: id,
		Type:     EntityType,
		Title:    strings.TrimSpace(v.SongTitle),
	}
	if v.Year > 0 {
		year := strconv.Itoa(v.Year)
		out.Year = &year
	}
	if poster := v.ImageURL(); poster != "" {
		out.PosterURL = &poster
	}
	return out
}

func (v videoResult) ImageURL() string {
	return firstURL(v.Image.O, v.Image.L, v.Image.B, v.Image.T, v.ImageLegacy)
}

func (v videoDetail) ImageURL() string {
	return firstURL(v.Image.O, v.Image.L, v.Image.B, v.Image.T, v.ImageLegacy)
}

func (v videoDetail) artistNames() []string {
	out := make([]string, 0, len(v.Artists))
	for _, a := range v.Artists {
		if name := strings.TrimSpace(a.Name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func (v videoDetail) director() string {
	var names []string
	seen := map[string]bool{}
	entries := make([]creditEntry, 0, len(v.Directors)+len(v.Credits.entries))
	entries = append(entries, v.Directors...)
	entries = append(entries, v.Credits.entries...)
	for _, credit := range entries {
		role := strings.ToLower(strings.TrimSpace(credit.Role + " " + credit.Job + " " + credit.PositionName))
		if !strings.Contains(role, "director") {
			continue
		}
		name := strings.TrimSpace(html.UnescapeString(credit.EntityName))
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func firstURL(urls ...string) string {
	for _, u := range urls {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
