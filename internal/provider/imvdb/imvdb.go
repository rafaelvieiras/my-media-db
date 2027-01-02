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
	imvdbURL := validIMVDbURL(detail.URL)
	if imvdbURL != "" {
		ns["imvdb_url"] = imvdbURL
	}
	if poster := detail.ImageURL(); poster != "" {
		ns["thumbnail_url"] = poster
	}
	if director := detail.director(); director != "" {
		ns["director"] = director
	}
	if labels := detail.labels(); len(labels) > 0 {
		ns["label"] = strings.Join(labels, ", ")
	}
	if detail.VersionNumber > 0 {
		ns["version_number"] = detail.VersionNumber
	}
	if detail.MultipleVersions {
		ns["multiple_versions"] = true
	}
	if detail.VerifiedCredits {
		ns["verified_credits"] = true
	}
	if detail.IsIMVDBPick {
		ns["is_imvdb_pick"] = true
	}
	if status := strings.TrimSpace(detail.ProductionStatus); status != "" {
		ns["production_status"] = status
	}
	if detail.ReleaseDateString != nil && strings.TrimSpace(*detail.ReleaseDateString) != "" {
		ns["release_date_string"] = strings.TrimSpace(*detail.ReleaseDateString)
	}
	if sources := detail.sourcesCanonical(); len(sources) > 0 {
		ns["sources"] = sources
	}
	if cast := detail.castCanonical(); len(cast) > 0 {
		out["cast"] = cast
	}
	if crew := detail.crewCanonical(); len(crew) > 0 {
		out["crew"] = crew
	}
	if videos := detail.videosCanonical(); len(videos) > 0 {
		out["videos"] = videos
	}
	if imvdbURL != "" {
		out["external_links"] = map[string]any{"imvdb": imvdbURL}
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
	ID                json.Number    `json:"id"`
	SongTitle         string         `json:"song_title"`
	Title             string         `json:"title"`
	Year              int            `json:"year"`
	URL               string         `json:"url"`
	ProductionStatus  string         `json:"production_status"`
	VersionName       *string        `json:"version_name"`
	VersionNumber     int            `json:"version_number"`
	MultipleVersions  bool           `json:"multiple_versions"`
	VerifiedCredits   bool           `json:"verified_credits"`
	IsIMVDBPick       bool           `json:"is_imvdb_pick"`
	Image             videoImage     `json:"image"`
	ImageLegacy       string         `json:"image_url,omitempty"`
	Artists           []artist       `json:"artists"`
	Directors         []creditEntry  `json:"directors"`
	Credits           creditsPayload `json:"credits"`
	Sources           []videoSource  `json:"sources"`
	ReleaseDateString *string        `json:"release_date_string"`
}

type videoSource struct {
	Source     string `json:"source"`
	SourceSlug string `json:"source_slug"`
	SourceData string `json:"source_data"`
	IsPrimary  bool   `json:"is_primary"`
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

type creditID string

func (id *creditID) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		return nil
	}
	if strings.HasPrefix(raw, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*id = creditID(strings.TrimSpace(s))
		return nil
	}
	*id = creditID(raw)
	return nil
}

func (id creditID) String() string { return string(id) }

type creditEntry struct {
	EntityID     creditID `json:"entity_id"`
	EntityName   string   `json:"entity_name"`
	EntitySlug   string   `json:"entity_slug"`
	EntityURL    string   `json:"entity_url"`
	Role         string   `json:"role"`
	Job          string   `json:"job"`
	PositionName string   `json:"position_name"`
	PositionCode string   `json:"position_code"`
	CastRoles    []string `json:"cast_roles"`
}

// creditsPayload accepts both IMVDb payload shapes: the grouped object returned
// with include=credits ({total_credits, crew, cast}) and the flat array used by
// older fixtures/integrations.
type creditsPayload struct {
	Crew []creditEntry
	Cast []creditEntry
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
		for _, entry := range list {
			if isCastCredit(entry) {
				c.Cast = append(c.Cast, entry)
			} else {
				c.Crew = append(c.Crew, entry)
			}
		}
	case '{':
		var group struct {
			Crew []creditEntry `json:"crew"`
			Cast []creditEntry `json:"cast"`
		}
		if err := json.Unmarshal(trimmed, &group); err != nil {
			return err
		}
		c.Crew = group.Crew
		c.Cast = group.Cast
	default:
		return fmt.Errorf("imvdb: unexpected credits payload")
	}
	return nil
}

func (c creditsPayload) all() []creditEntry {
	out := make([]creditEntry, 0, len(c.Crew)+len(c.Cast))
	out = append(out, c.Crew...)
	out = append(out, c.Cast...)
	return out
}

func cleanCreditName(raw string) string {
	return strings.TrimSpace(html.UnescapeString(raw))
}

func creditSourceID(c creditEntry) string {
	if id := strings.TrimSpace(c.EntityID.String()); id != "" && id != "0" {
		return id
	}
	if slug := strings.TrimSpace(c.EntitySlug); slug != "" {
		return slug
	}
	return strings.ToLower(strings.TrimSpace(c.EntityName))
}

func creditJob(c creditEntry) string {
	for _, candidate := range []string{c.PositionName, c.Role, c.Job, c.PositionCode} {
		v := strings.TrimSpace(candidate)
		if v == "" {
			continue
		}
		switch strings.ToLower(v) {
		case "crew", "cast", "other", "credits":
			continue
		}
		return v
	}
	for _, candidate := range []string{c.PositionName, c.Role, c.Job, c.PositionCode} {
		if v := strings.TrimSpace(candidate); v != "" {
			return v
		}
	}
	return ""
}

func creditContem(c creditEntry, termos ...string) bool {
	for _, campo := range []string{c.PositionName, c.Role, c.Job, c.PositionCode} {
		lower := strings.ToLower(strings.TrimSpace(campo))
		if lower == "" {
			continue
		}
		for _, termo := range termos {
			if strings.Contains(lower, termo) {
				return true
			}
		}
	}
	return false
}

func isCastCredit(c creditEntry) bool {
	if len(c.CastRoles) > 0 {
		return true
	}
	if creditContem(c, "actor", "actress", "self", "himself", "herself") {
		return true
	}
	for _, campo := range []string{c.Role, c.PositionName, c.Job, c.PositionCode} {
		if strings.EqualFold(strings.TrimSpace(campo), "cast") {
			return true
		}
	}
	return false
}

func isDirectorCredit(c creditEntry) bool {
	if creditContem(c, "director of photography", "art director", "casting director") {
		return false
	}
	return creditContem(c, "director")
}

func isLabelCredit(c creditEntry) bool {
	if strings.EqualFold(strings.TrimSpace(c.PositionCode), "label") {
		return true
	}
	return creditContem(c, "record label", "record company")
}

func imvdbDepartment(job, code string) string {
	lowerJob := strings.ToLower(strings.TrimSpace(job))
	switch {
	case strings.Contains(lowerJob, "director of photography"),
		strings.Contains(lowerJob, "cinematographer"),
		strings.Contains(lowerJob, "photography"),
		strings.Contains(lowerJob, "camera"):
		return "Camera"
	case strings.Contains(lowerJob, "art director"),
		strings.Contains(lowerJob, "art department"),
		strings.Contains(lowerJob, "production design"),
		strings.Contains(lowerJob, "set design"):
		return "Art"
	case strings.Contains(lowerJob, "casting director"):
		return "Production"
	case strings.Contains(lowerJob, "sound"), strings.Contains(lowerJob, "music"),
		strings.Contains(lowerJob, "composer"):
		return "Sound"
	case strings.Contains(lowerJob, "writer"), strings.Contains(lowerJob, "screenplay"):
		return "Writing"
	case strings.Contains(lowerJob, "edit"):
		return "Editing"
	}
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "dir":
		return "Directing"
	case "prod":
		return "Production"
	}
	switch {
	case strings.Contains(lowerJob, "director"):
		return "Directing"
	case strings.Contains(lowerJob, "producer"), strings.Contains(lowerJob, "production"):
		return "Production"
	default:
		return "Crew"
	}
}

func (v videoResult) artistNames() []string {
	out := make([]string, 0, len(v.Artists))
	for _, a := range v.Artists {
		if name := cleanCreditName(a.Name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func (v videoResult) toProvider() provider.ResultadoExterno {
	id := strings.TrimSpace(v.ID.String())
	out := provider.ResultadoExterno{
		Source:   Name,
		SourceID: id,
		Type:     EntityType,
		Title:    strings.TrimSpace(v.SongTitle),
	}
	if artists := v.artistNames(); len(artists) > 0 {
		out.Artists = artists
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
		if name := cleanCreditName(a.Name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func (v videoDetail) director() string {
	var names []string
	seen := map[string]bool{}
	entries := make([]creditEntry, 0, len(v.Directors)+len(v.Credits.all()))
	entries = append(entries, v.Credits.all()...)
	entries = append(entries, v.Directors...)
	for _, credit := range entries {
		if !isDirectorCredit(credit) {
			continue
		}
		name := cleanCreditName(credit.EntityName)
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func (v videoDetail) labels() []string {
	var out []string
	seen := map[string]bool{}
	for _, credit := range v.Credits.Crew {
		if !isLabelCredit(credit) {
			continue
		}
		name := cleanCreditName(credit.EntityName)
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func (v videoDetail) castCanonical() []any {
	out := make([]any, 0, len(v.Credits.Cast))
	for _, credit := range v.Credits.Cast {
		name := cleanCreditName(credit.EntityName)
		if name == "" {
			continue
		}
		item := map[string]any{
			"source_id": creditSourceID(credit),
			"source":    Name,
			"name":      name,
			"order":     len(out),
		}
		var roles []string
		for _, role := range credit.CastRoles {
			if trimmed := cleanCreditName(role); trimmed != "" {
				roles = append(roles, trimmed)
			}
		}
		if character := strings.Join(roles, ", "); character != "" {
			item["character"] = character
		}
		out = append(out, item)
	}
	return out
}

func (v videoDetail) crewCanonical() []any {
	out := make([]any, 0, len(v.Credits.Crew)+len(v.Directors))
	seen := map[string]bool{}
	add := func(credit creditEntry) {
		if credit.EntityName == "" || isLabelCredit(credit) {
			return
		}
		job := creditJob(credit)
		name := cleanCreditName(credit.EntityName)
		if name == "" {
			return
		}
		id := creditSourceID(credit)
		key := id + "\x00" + job
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, map[string]any{
			"source_id":  id,
			"source":     Name,
			"name":       name,
			"department": imvdbDepartment(job, credit.PositionCode),
			"job":        job,
		})
	}
	for _, credit := range v.Credits.Crew {
		add(credit)
	}
	for _, credit := range v.Directors {
		add(credit)
	}
	return out
}

func canonicalSite(source, slug string) string {
	value := strings.ToLower(strings.TrimSpace(slug))
	if value == "" {
		value = strings.ToLower(strings.TrimSpace(source))
	}
	switch value {
	case "youtube":
		return "YouTube"
	case "vimeo":
		return "Vimeo"
	case "dailymotion":
		return "Dailymotion"
	default:
		return ""
	}
}

func videoKeyValida(site, key string) bool {
	if key == "" {
		return false
	}
	switch site {
	case "YouTube":
		if len(key) != 11 {
			return false
		}
	case "Vimeo":
		for _, r := range key {
			if r < '0' || r > '9' {
				return false
			}
		}
	case "Dailymotion":
		for _, r := range key {
			if r <= ' ' || r > '~' || strings.ContainsRune("/?&#=", r) {
				return false
			}
		}
	default:
		return false
	}
	return true
}

func hostDoSite(site, host string) bool {
	host = strings.ToLower(host)
	switch site {
	case "YouTube":
		return host == "youtube.com" || host == "www.youtube.com" ||
			host == "m.youtube.com" || host == "youtu.be" ||
			host == "youtube-nocookie.com" || host == "www.youtube-nocookie.com"
	case "Vimeo":
		return host == "vimeo.com" || host == "www.vimeo.com" || host == "player.vimeo.com"
	case "Dailymotion":
		return host == "dailymotion.com" || host == "www.dailymotion.com" ||
			host == "dai.ly"
	default:
		return false
	}
}

// videoKeyFromSource normalizes IMVDb's source_data into the bare video id.
// IMVDb normally returns the id (e.g. "unfzfe8f9NI"), but some rows carry a
// full URL; keeping the URL as `key` makes the UI build a broken embed URL.
func videoKeyFromSource(site, data string) string {
	trimmed := strings.TrimSpace(data)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		u, err := url.Parse(trimmed)
		if err != nil || u.Scheme != "https" || u.User != nil || !hostDoSite(site, u.Hostname()) {
			return ""
		}
		switch site {
		case "YouTube":
			if v := u.Query().Get("v"); v != "" {
				trimmed = v
			} else {
				parts := strings.Split(strings.Trim(u.Path, "/"), "/")
				if len(parts) >= 2 && (parts[0] == "shorts" || parts[0] == "embed") {
					trimmed = parts[1]
				} else if len(parts) == 1 {
					trimmed = parts[0]
				} else {
					return ""
				}
			}
		case "Vimeo":
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			trimmed = parts[len(parts)-1]
		case "Dailymotion":
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) >= 2 && (parts[0] == "video" || parts[0] == "embed") {
				trimmed = parts[1]
			} else if len(parts) == 1 && u.Hostname() == "dai.ly" {
				trimmed = parts[0]
			} else {
				return ""
			}
		}
	}
	if !videoKeyValida(site, trimmed) {
		return ""
	}
	return trimmed
}

func validIMVDbURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "imvdb.com" && host != "www.imvdb.com" {
		return ""
	}
	return u.String()
}

func canonicalVideoURL(site, key string) string {
	if !videoKeyValida(site, key) {
		return ""
	}
	switch site {
	case "YouTube":
		return "https://www.youtube.com/watch?v=" + key
	case "Vimeo":
		return "https://vimeo.com/" + key
	case "Dailymotion":
		return "https://www.dailymotion.com/video/" + key
	default:
		return ""
	}
}

func (v videoDetail) sourcesCanonical() []any {
	out := make([]any, 0, len(v.Sources))
	seen := map[string]bool{}
	for _, source := range v.Sources {
		data := strings.TrimSpace(source.SourceData)
		if data == "" {
			continue
		}
		slug := strings.ToLower(strings.TrimSpace(source.SourceSlug))
		if slug == "" {
			slug = strings.ToLower(strings.TrimSpace(source.Source))
		}
		key := slug + "\x00" + data
		if seen[key] {
			continue
		}
		seen[key] = true
		name := strings.TrimSpace(source.Source)
		if name == "" {
			name = slug
		}
		out = append(out, map[string]any{
			"source":      name,
			"source_slug": slug,
			"source_data": data,
			"is_primary":  source.IsPrimary,
		})
	}
	return out
}

func (v videoDetail) videosCanonical() []any {
	out := make([]any, 0, len(v.Sources))
	seen := map[string]bool{}
	for _, source := range v.Sources {
		site := canonicalSite(source.Source, source.SourceSlug)
		if site == "" {
			continue
		}
		key := videoKeyFromSource(site, source.SourceData)
		if key == "" {
			continue
		}
		mapKey := site + "\x00" + key
		if seen[mapKey] {
			continue
		}
		u := canonicalVideoURL(site, key)
		if u == "" {
			continue
		}
		seen[mapKey] = true
		name := "Music Video"
		if source.IsPrimary {
			name = "Official Music Video"
		}
		out = append(out, map[string]any{
			"name":     name,
			"key":      key,
			"site":     site,
			"type":     "Music Video",
			"official": source.IsPrimary,
			"url":      u,
		})
	}
	return out
}

func firstURL(urls ...string) string {
	for _, u := range urls {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
