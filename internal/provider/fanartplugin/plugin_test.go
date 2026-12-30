package fanartplugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fanarttv"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

const movieArtworkJSON = `{
  "name": "The Matrix",
  "tmdb_id": "603",
  "movieposter": [
    {"url": "https://assets.fanart.tv/movieposter/en.jpg", "lang": "en", "likes": "10"},
    {"url": "https://assets.fanart.tv/movieposter/pt.jpg", "lang": "pt", "likes": "3"}
  ],
  "moviebackground": [
    {"url": "https://assets.fanart.tv/moviebg/textless.jpg", "lang": "", "likes": "7"}
  ],
  "moviedisc": [
    {"url": "https://assets.fanart.tv/disc/bluray.png", "lang": "en", "likes": "6", "disc": "1", "disc_type": "bluray"}
  ]
}`

const tvArtworkJSON = `{
  "name": "The Simpsons",
  "thetvdb_id": "71663",
  "tvposter": [
    {"url": "https://assets.fanart.tv/tvposter/en.jpg", "lang": "en", "likes": "9"}
  ],
  "seasonposter": [
    {"url": "https://assets.fanart.tv/seasonposter/s1.jpg", "lang": "en", "likes": "2", "season": "1"},
    {"url": "https://assets.fanart.tv/seasonposter/all.jpg", "lang": "en", "likes": "1", "season": "all"}
  ]
}`

const artistArtworkJSON = `{
  "artistthumb": [
    {"url": "https://assets.fanart.tv/artistthumb/thumb.jpg", "lang": "", "likes": "4"}
  ],
  "hdmusiclogo": [
    {"url": "https://assets.fanart.tv/hdmusiclogo/logo.png", "lang": "en", "likes": "5"}
  ]
}`

type requestRecord struct {
	path   string
	apiKey string
}

type requestLog struct {
	mu   sync.Mutex
	recs []requestRecord
}

func (l *requestLog) add(r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, requestRecord{path: r.URL.Path, apiKey: r.URL.Query().Get("api_key")})
}

func (l *requestLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recs)
}

func (l *requestLog) last() requestRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.recs) == 0 {
		return requestRecord{}
	}
	return l.recs[len(l.recs)-1]
}

func newArtworkTestServer(t *testing.T) (*httptest.Server, *requestLog) {
	t.Helper()
	log := &requestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		if r.URL.Query().Get("api_key") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/movies/603":
			_, _ = w.Write([]byte(movieArtworkJSON))
		case "/movies/500":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/tv/71663":
			_, _ = w.Write([]byte(tvArtworkJSON))
		case "/music/mbid-1":
			_, _ = w.Write([]byte(artistArtworkJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

func newTestHandler(t *testing.T) (*Handler, *requestLog) {
	t.Helper()
	srv, log := newArtworkTestServer(t)
	client := fanarttv.New(fanarttv.Credencial{}, srv.Client(), srv.URL)
	h := NewHandler(client)
	if err := h.Configure(json.RawMessage(`{"api_key":"key-1","tipos":""}`)); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	return h, log
}

func mustParams(t *testing.T, params any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return raw
}

func callHandler(t *testing.T, h *Handler, method string, params any) (any, error) {
	t.Helper()
	return h.Handle(context.Background(), method, mustParams(t, params))
}

func wireError(t *testing.T, err error, wantCode int) *plugin.Error {
	t.Helper()
	var pe *plugin.Error
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v (%T), want *plugin.Error", err, err)
	}
	if pe.Code != wantCode {
		t.Fatalf("plugin error code = %d, want %d (message %q)", pe.Code, wantCode, pe.Message)
	}
	return pe
}

func artworkParams(ids pluginwire.ExternalIDs, tipo string, langs []string) pluginwire.ArtworkParams {
	return pluginwire.ArtworkParams{IDs: ids, Type: tipo, Langs: langs}
}

func TestConfigureAppliesLiveCredential(t *testing.T) {
	h, log := newTestHandler(t)

	if err := h.Configure(json.RawMessage(`{"api_key":"key-live","tipos":"movie,tv,artista"}`)); err != nil {
		t.Fatalf("Configure key-live: %v", err)
	}
	if _, err := callHandler(t, h, pluginwire.MethodArtwork, artworkParams(pluginwire.ExternalIDs{Tmdb: "603"}, "movie", nil)); err != nil {
		t.Fatalf("artwork movie: %v", err)
	}
	if got := log.last(); got.path != "/movies/603" || got.apiKey != "key-live" {
		t.Errorf("movie request = %+v", got)
	}

	// The tipos list restricts what the client queries.
	if err := h.Configure(json.RawMessage(`{"api_key":"key-only-movie","tipos":"movie"}`)); err != nil {
		t.Fatalf("Configure movie only: %v", err)
	}
	before := log.count()
	out, err := callHandler(t, h, pluginwire.MethodArtwork, artworkParams(pluginwire.ExternalIDs{Tvdb: "71663"}, "tv", nil))
	if err != nil {
		t.Fatalf("artwork tv restricted: %v", err)
	}
	if artworks, ok := out.([]pluginwire.Artwork); !ok || len(artworks) != 0 {
		t.Errorf("restricted tv artwork = %#v, want empty", out)
	}
	if log.count() != before {
		t.Errorf("restricted tv type reached the network: %d -> %d", before, log.count())
	}
	if _, err := callHandler(t, h, pluginwire.MethodArtwork, artworkParams(pluginwire.ExternalIDs{Tmdb: "603"}, "movie", nil)); err != nil {
		t.Fatalf("artwork movie updated key: %v", err)
	}
	if got := log.last(); got.apiKey != "key-only-movie" {
		t.Errorf("updated movie request = %+v", got)
	}

	// ADR-0056: a cleared key leaves the provider registered and answering
	// nothing, without hitting the network.
	if err := h.Configure(json.RawMessage(`{"api_key":"","tipos":"movie"}`)); err != nil {
		t.Fatalf("Configure empty: %v", err)
	}
	before = log.count()
	out, err = callHandler(t, h, pluginwire.MethodArtwork, artworkParams(pluginwire.ExternalIDs{Tmdb: "603"}, "movie", nil))
	if err != nil {
		t.Fatalf("artwork unconfigured: %v", err)
	}
	if artworks, ok := out.([]pluginwire.Artwork); !ok || len(artworks) != 0 {
		t.Errorf("unconfigured artwork = %#v, want empty", out)
	}
	if log.count() != before {
		t.Errorf("unconfigured artwork reached the network: %d -> %d", before, log.count())
	}

	// An empty tipos falls back to the documented default (movie/tv/artista).
	if err := h.Configure(json.RawMessage(`{"api_key":"key-defaults","tipos":""}`)); err != nil {
		t.Fatalf("Configure defaults: %v", err)
	}
	out, err = callHandler(t, h, pluginwire.MethodArtwork, artworkParams(pluginwire.ExternalIDs{Tvdb: "71663"}, "tv", nil))
	if err != nil {
		t.Fatalf("artwork tv defaults: %v", err)
	}
	if artworks, ok := out.([]pluginwire.Artwork); !ok || len(artworks) != 3 {
		t.Errorf("default tv artwork = %#v, want 3", out)
	}
	if got := log.last(); got.path != "/tv/71663" || got.apiKey != "key-defaults" {
		t.Errorf("default tv request = %+v", got)
	}
}

func TestArtworkMapping(t *testing.T) {
	h, _ := newTestHandler(t)

	t.Run("movie", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodArtwork, artworkParams(
			pluginwire.ExternalIDs{Tmdb: "603"}, "movie", []string{"pt-BR", "en"}))
		if err != nil {
			t.Fatalf("artwork movie: %v", err)
		}
		arts, ok := out.([]pluginwire.Artwork)
		if !ok || len(arts) != 4 {
			t.Fatalf("movie artworks = %#v, want 4", out)
		}
		byKind := map[string][]pluginwire.Artwork{}
		for _, a := range arts {
			byKind[a.Kind] = append(byKind[a.Kind], a)
		}
		if len(byKind["poster"]) != 2 {
			t.Errorf("posters = %+v, want 2", byKind["poster"])
		}
		if fa := byKind["fanart"]; len(fa) != 1 || fa[0].Lang != "" || fa[0].Likes != 7 {
			t.Errorf("fanart = %+v, want textless with 7 likes", fa)
		}
		disc := byKind["disc"]
		if len(disc) != 1 || disc[0].URL != "https://assets.fanart.tv/disc/bluray.png" ||
			disc[0].Lang != "en" || disc[0].Likes != 6 || disc[0].DiscType != "bluray" || disc[0].Disc != 1 {
			t.Errorf("disc = %+v", disc)
		}
	})

	t.Run("tv", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodArtwork, artworkParams(
			pluginwire.ExternalIDs{Tvdb: "71663"}, "tv", nil))
		if err != nil {
			t.Fatalf("artwork tv: %v", err)
		}
		arts, ok := out.([]pluginwire.Artwork)
		if !ok || len(arts) != 3 {
			t.Fatalf("tv artworks = %#v, want 3", out)
		}
		seasons := map[string]int{}
		for _, a := range arts {
			if a.Kind == "poster" && a.Season != "" {
				seasons[a.Season]++
			}
		}
		if seasons["1"] != 1 || seasons["all"] != 1 {
			t.Errorf("season artwork = %v, want one s1 and one all", seasons)
		}
	})

	t.Run("artist", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodArtwork, artworkParams(
			pluginwire.ExternalIDs{Mbid: "mbid-1"}, "artista", nil))
		if err != nil {
			t.Fatalf("artwork artist: %v", err)
		}
		arts, ok := out.([]pluginwire.Artwork)
		if !ok || len(arts) != 2 {
			t.Fatalf("artist artworks = %#v, want 2", out)
		}
		byKind := map[string]pluginwire.Artwork{}
		for _, a := range arts {
			byKind[a.Kind] = a
		}
		if thumb, ok := byKind["thumb"]; !ok || thumb.Lang != "" || thumb.Likes != 4 {
			t.Errorf("artist thumb = %+v", thumb)
		}
		if logo, ok := byKind["logo"]; !ok || logo.Lang != "en" || logo.Likes != 5 {
			t.Errorf("artist logo = %+v", logo)
		}
	})
}

func TestArtworkIDsUsable(t *testing.T) {
	h, _ := newTestHandler(t)
	if err := h.Configure(json.RawMessage(`{"api_key":"key","tipos":"movie,tv,artista"}`)); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	cases := []struct {
		name string
		ids  pluginwire.ExternalIDs
		tipo string
		want bool
	}{
		{"movie tmdb", pluginwire.ExternalIDs{Tmdb: "603"}, "movie", true},
		{"movie no id", pluginwire.ExternalIDs{}, "movie", false},
		{"tv tvdb", pluginwire.ExternalIDs{Tvdb: "71663"}, "tv", true},
		{"tv tmdb only", pluginwire.ExternalIDs{Tmdb: "3370"}, "tv", false},
		{"artist mbid", pluginwire.ExternalIDs{Mbid: "mbid-1"}, "artista", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := callHandler(t, h, pluginwire.MethodArtworkIDsUsable, pluginwire.ArtworkIDsUsableParams{IDs: tc.ids, Type: tc.tipo})
			if err != nil {
				t.Fatalf("artwork_ids_usable: %v", err)
			}
			if res, ok := out.(pluginwire.ArtworkIDsUsableResult); !ok || res.Usable != tc.want {
				t.Errorf("artwork_ids_usable(%+v, %q) = %#v, want usable=%v", tc.ids, tc.tipo, out, tc.want)
			}
		})
	}
	if err := h.Configure(json.RawMessage(`{"api_key":"","tipos":"movie"}`)); err != nil {
		t.Fatalf("Configure without key: %v", err)
	}
	out, err := callHandler(t, h, pluginwire.MethodArtworkIDsUsable, pluginwire.ArtworkIDsUsableParams{IDs: pluginwire.ExternalIDs{Tmdb: "603"}, Type: "movie"})
	if err != nil {
		t.Fatalf("artwork_ids_usable without key: %v", err)
	}
	if res, ok := out.(pluginwire.ArtworkIDsUsableResult); !ok || res.Usable {
		t.Errorf("artwork_ids_usable without key = %#v, want usable=false", out)
	}
}

func TestArtworkAvailable(t *testing.T) {
	h, _ := newTestHandler(t)

	out, err := h.Handle(context.Background(), pluginwire.MethodArtworkAvailable, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("artwork_available configured: %v", err)
	}
	if res, ok := out.(pluginwire.ArtworkAvailableResult); !ok || !res.Available {
		t.Errorf("configured artwork_available = %#v, want true", out)
	}

	if err := h.Configure(json.RawMessage(`{"api_key":"","tipos":""}`)); err != nil {
		t.Fatalf("Configure empty: %v", err)
	}
	out, err = h.Handle(context.Background(), pluginwire.MethodArtworkAvailable, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("artwork_available unconfigured: %v", err)
	}
	if res, ok := out.(pluginwire.ArtworkAvailableResult); !ok || res.Available {
		t.Errorf("unconfigured artwork_available = %#v, want false", out)
	}
}

// TestArtworkAvailableHonorsConfiguredTypes proves the plugin boundary honors
// the configured `tipos` list (ADR-0057): with tipos="movie" the plugin reports
// movie available and tv/artist/album unavailable, and without a key every type
// is unavailable.
func TestArtworkAvailableHonorsConfiguredTypes(t *testing.T) {
	h, _ := newTestHandler(t)
	if err := h.Configure(json.RawMessage(`{"api_key":"key-movie","tipos":"movie"}`)); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	cases := []struct {
		entityType string
		want       bool
	}{
		{"movie", true},
		{"tv", false},
		{"artista", false},
		{"album", false},
		{"", true}, // generic availability: key configured
	}
	for _, tc := range cases {
		out, err := callHandler(t, h, pluginwire.MethodArtworkAvailable, pluginwire.ArtworkAvailableParams{Type: tc.entityType})
		if err != nil {
			t.Fatalf("artwork_available(%q): %v", tc.entityType, err)
		}
		if res, ok := out.(pluginwire.ArtworkAvailableResult); !ok || res.Available != tc.want {
			t.Errorf("artwork_available(%q) = %#v, want available=%v", tc.entityType, out, tc.want)
		}
	}

	if err := h.Configure(json.RawMessage(`{"api_key":"","tipos":"movie"}`)); err != nil {
		t.Fatalf("Configure without key: %v", err)
	}
	for _, entityType := range []string{"movie", "tv", "artista", ""} {
		out, err := callHandler(t, h, pluginwire.MethodArtworkAvailable, pluginwire.ArtworkAvailableParams{Type: entityType})
		if err != nil {
			t.Fatalf("artwork_available(%q) without key: %v", entityType, err)
		}
		if res, ok := out.(pluginwire.ArtworkAvailableResult); !ok || res.Available {
			t.Errorf("artwork_available(%q) without key = %#v, want false", entityType, out)
		}
	}
}

func TestConfigureRejectsMalformedConfig(t *testing.T) {
	for _, raw := range []string{
		``, `{}`, `null`, `{"other":"value"}`, `not-json`, `{"api_key":123}`,
		`{"tipos":["movie"]}`, `[]`, `"api_key"`, `42`,
		`{"api_key":null,"tipos":null}`,
		`{"api_key":null,"tipos":""}`,
		`{"api_key":"key","tipos":null}`,
		`{"api_key":null}`,
		`{"tipos":null}`,
	} {
		t.Run(raw, func(t *testing.T) {
			h := NewHandler(nil)
			err := h.Configure(json.RawMessage(raw))
			wireError(t, err, pluginwire.CodeConfigError)
		})
	}
}

func TestConfigureAcceptsExplicitEmptyStrings(t *testing.T) {
	h := NewHandler(nil)
	if err := h.Configure(json.RawMessage(`{"api_key":"","tipos":""}`)); err != nil {
		t.Fatalf("Configure explicit empty: %v", err)
	}
	out, err := h.Handle(context.Background(), pluginwire.MethodArtworkAvailable, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("artwork_available: %v", err)
	}
	if res, ok := out.(pluginwire.ArtworkAvailableResult); !ok || res.Available {
		t.Errorf("artwork_available = %#v, want false", out)
	}
}

func TestNoOpCoreMethods(t *testing.T) {
	h := NewHandler(nil)
	ctx := context.Background()

	out, err := callHandler(t, h, pluginwire.MethodSearch, pluginwire.SearchParams{Query: "Matrix", Type: "movie", Lang: "en"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if results, ok := out.([]pluginwire.Result); !ok || len(results) != 0 {
		t.Errorf("search = %#v, want empty results", out)
	}

	out, err = callHandler(t, h, pluginwire.MethodDetail, pluginwire.DetailParams{SourceID: "603", Type: "movie"})
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	payload, ok := out.(pluginwire.DetailPayload)
	if !ok || string(payload.Payload) != `{}` {
		t.Errorf("detail = %#v, want {} payload", out)
	}

	out, err = callHandler(t, h, pluginwire.MethodMapDetail, pluginwire.PayloadParams{Payload: json.RawMessage(`{"name":"x"}`)})
	if err != nil {
		t.Fatalf("map_detail: %v", err)
	}
	if mapped, ok := out.(map[string]any); !ok || len(mapped) != 0 {
		t.Errorf("map_detail = %#v, want empty map", out)
	}

	_, err = h.Handle(ctx, "no_such_method", json.RawMessage(`{}`))
	wireError(t, err, plugin.CodeMethodNotFound)

	_, err = h.Handle(ctx, pluginwire.MethodArtwork, json.RawMessage(`{`))
	wireError(t, err, plugin.CodeInvalidParams)
}

func TestHandlerErrorMapping(t *testing.T) {
	h, _ := newTestHandler(t)

	_, err := callHandler(t, h, pluginwire.MethodArtwork, artworkParams(pluginwire.ExternalIDs{Tmdb: "500"}, "movie", nil))
	pe := wireError(t, err, pluginwire.CodeProviderError)
	var data pluginwire.ProviderErrorData
	if err := json.Unmarshal(pe.Data, &data); err != nil {
		t.Fatalf("provider error data: %v", err)
	}
	if data.Code != "fanarttv_error" || data.Message == "" {
		t.Errorf("provider error data = %+v", data)
	}
}

type failingTransport struct {
	fail func(*http.Request) error
}

func (t failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, t.fail(r)
}

func TestHandlerRedactsCredentialFromProviderError(t *testing.T) {
	const apiKey = "v3/key+with special"
	client := fanarttv.New(fanarttv.Credencial{}, &http.Client{
		Transport: failingTransport{fail: func(r *http.Request) error {
			return fmt.Errorf("Get %q: dial tcp: refused", r.URL.String())
		}},
	}, "https://webservice.fanart.tv/v3")
	h := NewHandler(client)
	rawConfig, err := json.Marshal(Config{APIKey: apiKey, Tipos: ""})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := h.Configure(rawConfig); err != nil {
		t.Fatalf("Configure: %v", err)
	}

	_, err = h.Handle(context.Background(), pluginwire.MethodArtwork,
		mustParams(t, artworkParams(pluginwire.ExternalIDs{Tmdb: "603"}, "movie", nil)))
	pe := wireError(t, err, pluginwire.CodeProviderError)
	var data pluginwire.ProviderErrorData
	if err := json.Unmarshal(pe.Data, &data); err != nil {
		t.Fatalf("provider error data: %v", err)
	}
	if data.Code != "fanarttv_error" || data.Message == "" {
		t.Errorf("provider error data = %+v", data)
	}
	for _, secret := range []string{apiKey, url.QueryEscape(apiKey)} {
		if strings.Contains(data.Message, secret) || strings.Contains(pe.Message, secret) {
			t.Errorf("provider error leaked the api_key: message=%q outer=%q", data.Message, pe.Message)
		}
	}
	if !strings.Contains(data.Message, redactionMarker) {
		t.Errorf("provider error message = %q, want %q marker", data.Message, redactionMarker)
	}
}

func TestHandlerMapsContextErrorsWithoutLeakingSecret(t *testing.T) {
	for _, tc := range []struct {
		want error
		code string
	}{
		{context.Canceled, "canceled"},
		{context.DeadlineExceeded, "timeout"},
	} {
		t.Run(tc.want.Error(), func(t *testing.T) {
			client := fanarttv.New(fanarttv.Credencial{}, &http.Client{
				Transport: failingTransport{fail: func(*http.Request) error {
					return &url.Error{Op: "Get", URL: "https://webservice.fanart.tv/v3/movies/603?api_key=old-secret-key", Err: tc.want}
				}},
			}, "https://webservice.fanart.tv/v3")
			h := NewHandler(client)
			if err := h.Configure(json.RawMessage(`{"api_key":"new-secret-key","tipos":""}`)); err != nil {
				t.Fatalf("Configure: %v", err)
			}
			_, err := h.Handle(context.Background(), pluginwire.MethodArtwork,
				mustParams(t, artworkParams(pluginwire.ExternalIDs{Tmdb: "603"}, "movie", nil)))
			pe := wireError(t, err, pluginwire.CodeProviderError)
			var data pluginwire.ProviderErrorData
			if err := json.Unmarshal(pe.Data, &data); err != nil {
				t.Fatalf("provider error data: %v", err)
			}
			if data.Code != tc.code {
				t.Errorf("provider error code = %q, want %q", data.Code, tc.code)
			}
			for _, secret := range []string{"old-secret-key", "new-secret-key"} {
				if strings.Contains(data.Message, secret) || strings.Contains(pe.Message, secret) {
					t.Errorf("error leaked %q: message=%q outer=%q", secret, data.Message, pe.Message)
				}
			}
			if !strings.Contains(data.Message, "api_key="+redactionMarker) {
				t.Errorf("message = %q, want masked api_key query", data.Message)
			}
		})
	}
}

func TestHandlerClientTimeoutRedactsSecretFromURLError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	secret := "real-timeout-secret-key"
	client := fanarttv.New(fanarttv.Credencial{}, &http.Client{Timeout: 10 * time.Millisecond}, srv.URL)
	h := NewHandler(client)
	if err := h.Configure(json.RawMessage(`{"api_key":"` + secret + `","tipos":""}`)); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	_, err := h.Handle(context.Background(), pluginwire.MethodArtwork,
		mustParams(t, artworkParams(pluginwire.ExternalIDs{Tmdb: "603"}, "movie", nil)))
	pe := wireError(t, err, pluginwire.CodeProviderError)
	var data pluginwire.ProviderErrorData
	if err := json.Unmarshal(pe.Data, &data); err != nil {
		t.Fatalf("provider error data: %v", err)
	}
	if data.Code != "timeout" {
		t.Errorf("provider error code = %q, want timeout", data.Code)
	}
	if strings.Contains(data.Message, secret) || strings.Contains(data.Message, url.QueryEscape(secret)) {
		t.Errorf("timeout message leaked API key: %q", data.Message)
	}
	if !strings.Contains(data.Message, "api_key="+redactionMarker) {
		t.Errorf("timeout message = %q, want structural api_key mask", data.Message)
	}
}

func TestServeOverPipes(t *testing.T) {
	srv, _ := newArtworkTestServer(t)
	client := fanarttv.New(fanarttv.Credencial{}, srv.Client(), srv.URL)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ServeConfig{
			Version: "test",
			Client:  client,
			Stdin:   inR,
			Stdout:  outW,
		})
	}()

	// Minimal handshake: initialize must advertise only the artwork
	// capability and protocol version 1.
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`+"\n"); err != nil {
		t.Fatalf("write initialize: %v", err)
	}
	dec := json.NewDecoder(outR)
	var resp struct {
		Result plugin.Info `json:"result"`
	}
	if err := dec.Decode(&resp); err != nil {
		t.Fatalf("decode initialize response: %v", err)
	}
	if resp.Result.Name != Name || resp.Result.Version != "test" || resp.Result.Protocol != pluginwire.ProtocolVersion {
		t.Errorf("initialize info = %+v", resp.Result)
	}
	if len(resp.Result.Capabilities) != 1 || resp.Result.Capabilities[0] != pluginwire.CapabilityArtwork {
		t.Errorf("capabilities = %v, want [artwork]", resp.Result.Capabilities)
	}

	_ = inW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not exit on stdin EOF")
	}
}
