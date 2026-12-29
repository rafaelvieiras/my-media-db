package tmdbplugin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
)

const movieDetailJSON = `{
  "id": 603,
  "title": "The Matrix",
  "original_title": "The Matrix",
  "original_language": "en",
  "overview": "Neo.",
  "release_date": "1999-03-31",
  "poster_path": "/p.jpg",
  "backdrop_path": "/bg.jpg",
  "vote_average": 8.7,
  "runtime": 136,
  "genres": [{"id": 28, "name": "Action"}],
  "translations": {"translations": [
    {"iso_639_1": "en", "iso_3166_1": "US", "data": {"title": "The Matrix", "overview": "Neo."}},
    {"iso_639_1": "pt", "iso_3166_1": "BR", "data": {"title": "Matrix", "overview": "Neo em portugues."}}
  ]},
  "recommendations": {"results": [
    {"id": 604, "title": "The Matrix Reloaded", "release_date": "2003-05-15", "poster_path": "/r.jpg", "genre_ids": [28], "vote_average": 7.1, "vote_count": 120, "adult": false},
    {"id": 605, "title": "Noise", "vote_count": 2}
  ]},
  "external_ids": {"imdb_id": "tt0133093", "tvdb_id": 81189}
}`

const seriesDetailJSON = `{
  "id": 1396,
  "name": "Breaking Bad",
  "original_name": "Breaking Bad",
  "original_language": "en",
  "overview": "Chemistry teacher.",
  "first_air_date": "2008-01-20",
  "poster_path": "/bb.jpg",
  "backdrop_path": "/bb-bg.jpg",
  "status": "Ended",
  "vote_average": 8.9,
  "genres": [{"id": 18, "name": "Drama"}],
  "external_ids": {"imdb_id": "tt0903747", "tvdb_id": 81189},
  "seasons": [
    {"season_number": 0, "name": "Specials", "air_date": "2009-02-17", "poster_path": "/s0.jpg"}
  ]
}`

const collectionJSON = `{
  "id": 2344,
  "name": "Colecao Matrix",
  "overview": "A saga.",
  "poster_path": "/col.jpg",
  "backdrop_path": "/colbg.jpg",
  "parts": [
    {"id": 603, "media_type": "movie", "title": "The Matrix", "poster_path": "/p.jpg", "release_date": "1999-03-31"},
    {"id": 604, "media_type": "movie", "title": "The Matrix Reloaded", "poster_path": "/r.jpg", "release_date": "2003-05-15"}
  ]
}`

const personJSON = `{
  "combined_credits": {
    "cast": [
      {"id": 603, "media_type": "movie", "title": "The Matrix", "release_date": "1999-03-31", "poster_path": "/p.jpg", "character": "Neo"}
    ],
    "crew": [
      {"id": 777, "media_type": "movie", "title": "Crew Work", "release_date": "2001-01-01", "job": "Director"}
    ]
  }
}`

const seasonJSON = `{
  "name": "Specials",
  "air_date": "2009-02-17",
  "poster_path": "/s0.jpg",
  "episodes": [
    {"id": 11, "name": "Pilot", "overview": "First.", "season_number": 0, "episode_number": 1, "air_date": "2009-02-17", "still_path": "/still.jpg", "runtime": 47}
  ]
}`

type requestRecord struct {
	path   string
	query  string
	auth   string
	apiKey string
}

type requestLog struct {
	mu   sync.Mutex
	recs []requestRecord
}

func (l *requestLog) add(r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, requestRecord{
		path:   r.URL.Path,
		query:  r.URL.RawQuery,
		auth:   r.Header.Get("Authorization"),
		apiKey: r.URL.Query().Get("api_key"),
	})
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

func newTMDBTestServer(t *testing.T) (*httptest.Server, *requestLog) {
	t.Helper()
	log := &requestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/multi":
			if r.URL.Query().Get("query") == "boom" {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"results":[
				{"id":603,"media_type":"movie","title":"The Matrix","original_title":"The Matrix","overview":"Neo.","poster_path":"/p.jpg","release_date":"1999-03-31"},
				{"id":1396,"media_type":"tv","name":"Breaking Bad","original_name":"Breaking Bad","first_air_date":"2008-01-20"}
			]}`))
		case "/movie/603":
			_, _ = w.Write([]byte(movieDetailJSON))
		case "/movie/404", "/collection/404", "/person/404", "/tv/404", "/find/404", "/tv/1396/episode_groups":
			http.Error(w, "not found", http.StatusNotFound)
		case "/movie/777":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/collection/2344":
			_, _ = w.Write([]byte(collectionJSON))
		case "/person/6384":
			_, _ = w.Write([]byte(personJSON))
		case "/tv/1396":
			_, _ = w.Write([]byte(seriesDetailJSON))
		case "/tv/1396/season/0":
			_, _ = w.Write([]byte(seasonJSON))
		case "/find/81189":
			_, _ = w.Write([]byte(`{"tv_results":[{"id":1396}]}`))
		default:
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

func newTestHandler(t *testing.T) (*Handler, *requestLog) {
	t.Helper()
	srv, log := newTMDBTestServer(t)
	client := tmdb.New(tmdb.Credencial{}, srv.Client(), srv.URL)
	h := NewHandler(client)
	if err := h.Configure(json.RawMessage(`{"token":"tok","api_key":""}`)); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	return h, log
}

func callHandler(t *testing.T, h *Handler, method string, params any) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal %s params: %v", method, err)
	}
	return h.Handle(context.Background(), method, raw)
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

func TestHandlerCoreCapabilities(t *testing.T) {
	h, log := newTestHandler(t)
	ctx := context.Background()

	t.Run("search", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodSearch, pluginwire.SearchParams{Query: "Matrix", Type: "movie", Lang: "en"})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		results, ok := out.([]pluginwire.Result)
		if !ok || len(results) != 1 {
			t.Fatalf("search result = %#v, want 1 wire result", out)
		}
		if results[0].Source != "tmdb" || results[0].SourceID != "603" || results[0].Title != "The Matrix" {
			t.Errorf("first result = %+v", results[0])
		}
		if got := log.last().auth; got != "Bearer tok" {
			t.Errorf("Authorization = %q, want Bearer tok", got)
		}
	})

	t.Run("detail", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodDetail, pluginwire.DetailParams{SourceID: "603", Type: "movie"})
		if err != nil {
			t.Fatalf("detail: %v", err)
		}
		payload, ok := out.(pluginwire.DetailPayload)
		if !ok || len(payload.Payload) == 0 {
			t.Fatalf("detail result = %#v", out)
		}
		var env map[string]json.RawMessage
		if err := json.Unmarshal(payload.Payload, &env); err != nil {
			t.Fatalf("detail payload is not JSON: %v", err)
		}
		if len(env["detail"]) == 0 {
			t.Errorf("detail payload has no envelope detail: %s", payload.Payload)
		}
	})

	t.Run("map_detail matches direct client", func(t *testing.T) {
		raw := json.RawMessage(movieDetailJSON)
		out, err := h.Handle(ctx, pluginwire.MethodMapDetail, mustParams(t, pluginwire.PayloadParams{Payload: raw}))
		if err != nil {
			t.Fatalf("map_detail: %v", err)
		}
		mapped, ok := out.(map[string]any)
		if !ok {
			t.Fatalf("map_detail result = %T, want map", out)
		}
		direct, err := h.client.MapearDetalhe(raw)
		if err != nil {
			t.Fatalf("direct MapearDetalhe: %v", err)
		}
		if !reflect.DeepEqual(mapped, direct) {
			t.Errorf("map_detail differs from tmdb.Client.MapearDetalhe:\n got=%v\nwant=%v", mapped, direct)
		}
	})
}

func mustParams(t *testing.T, params any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return raw
}

func TestHandlerOptionalCapabilities(t *testing.T) {
	h, _ := newTestHandler(t)

	t.Run("collection", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodCollection, pluginwire.CollectionParams{ID: "2344", Lang: "pt-BR"})
		if err != nil {
			t.Fatalf("collection: %v", err)
		}
		col, ok := out.(pluginwire.Collection)
		if !ok {
			t.Fatalf("collection result = %T", out)
		}
		if col.Source != "tmdb" || col.SourceID != "2344" || col.Name != "Colecao Matrix" || len(col.Parts) != 2 {
			t.Errorf("collection = %+v", col)
		}
	})

	t.Run("alternative titles", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodAlternateTitles, pluginwire.AlternateTitlesParams{Type: "movie", SourceID: "603"})
		if err != nil {
			t.Fatalf("alternate_titles: %v", err)
		}
		titles, ok := out.([]string)
		if !ok || len(titles) != 2 || titles[0] != "The Matrix" || titles[1] != "Matrix" {
			t.Fatalf("alternate_titles = %#v", out)
		}
	})

	t.Run("series tree", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodSeriesTree, pluginwire.SeriesTreeParams{SourceID: "1396"})
		if err != nil {
			t.Fatalf("series_tree: %v", err)
		}
		tree, ok := out.(pluginwire.SeriesTree)
		if !ok {
			t.Fatalf("series_tree result = %T", out)
		}
		if tree.DefaultSeasonType != "official" || len(tree.Seasons) != 1 || len(tree.Seasons[0].Episodes) != 1 {
			t.Fatalf("series tree = %+v", tree)
		}
		ep := tree.Seasons[0].Episodes[0]
		if ep.SourceID != "11" || ep.Title["en"] != "Pilot" {
			t.Errorf("episode = %+v", ep)
		}
	})

	t.Run("series rich", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodSeriesRich, pluginwire.SeriesRichParams{TvdbID: "81189"})
		if err != nil {
			t.Fatalf("series_rich: %v", err)
		}
		rich, ok := out.(pluginwire.SeriesRichResult)
		if !ok || !rich.OK {
			t.Fatalf("series_rich = %#v", out)
		}
		if rich.Canonical["airing_status"] != "Ended" {
			t.Errorf("airing_status = %v, want Ended", rich.Canonical["airing_status"])
		}

		miss, err := callHandler(t, h, pluginwire.MethodSeriesRich, pluginwire.SeriesRichParams{TvdbID: "404"})
		if err != nil {
			t.Fatalf("series_rich miss: %v", err)
		}
		if missResult, ok := miss.(pluginwire.SeriesRichResult); !ok || missResult.OK {
			t.Errorf("series_rich miss = %#v, want OK=false", miss)
		}
	})

	t.Run("similar", func(t *testing.T) {
		raw := json.RawMessage(movieDetailJSON)
		out, err := callHandler(t, h, pluginwire.MethodSimilar, pluginwire.PayloadParams{Payload: raw})
		if err != nil {
			t.Fatalf("similar: %v", err)
		}
		sims, ok := out.([]pluginwire.Similar)
		if !ok || len(sims) != 1 {
			t.Fatalf("similar = %#v", out)
		}
		sim := sims[0]
		if sim.SourceID != "604" || sim.Title != "The Matrix Reloaded" || sim.Type != "movie" {
			t.Errorf("similar = %+v", sim)
		}
		if sim.Year == nil || *sim.Year != "2003" || sim.PosterURL == nil || !strings.HasSuffix(*sim.PosterURL, "/r.jpg") {
			t.Errorf("similar year/poster = %+v", sim)
		}
	})

	t.Run("tvdb cross", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodTvdbIDFromDetail, pluginwire.PayloadParams{Payload: json.RawMessage(movieDetailJSON)})
		if err != nil {
			t.Fatalf("tvdb_id_from_detail: %v", err)
		}
		res, ok := out.(pluginwire.TvdbIDResult)
		if !ok || !res.OK || res.TvdbID != "81189" {
			t.Fatalf("tvdb result = %#v", out)
		}
	})

	t.Run("person filmography", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodPersonFilmography, pluginwire.FilmographyParams{SourceID: "6384", Lang: "pt-BR"})
		if err != nil {
			t.Fatalf("person_filmography: %v", err)
		}
		credits, ok := out.([]pluginwire.Credit)
		if !ok || len(credits) != 2 {
			t.Fatalf("credits = %#v", out)
		}
		byID := map[string]pluginwire.Credit{}
		for _, c := range credits {
			byID[c.SourceID] = c
		}
		cast, ok := byID["603"]
		if !ok || cast.Kind != "cast" || cast.Character == nil || *cast.Character != "Neo" {
			t.Errorf("cast credit = %+v", cast)
		}
		crew, ok := byID["777"]
		if !ok || crew.Kind != "crew" || crew.Job == nil || *crew.Job != "Director" {
			t.Errorf("crew credit = %+v", crew)
		}
	})

	t.Run("resolve id", func(t *testing.T) {
		out, err := callHandler(t, h, pluginwire.MethodResolveID, pluginwire.ResolveIDParams{
			Reference: pluginwire.IDReference{Source: "tmdb", ID: "603", Type: "movie"},
			Lang:      "pt-BR",
		})
		if err != nil {
			t.Fatalf("resolve_id: %v", err)
		}
		results, ok := out.([]pluginwire.Result)
		if !ok || len(results) != 1 || results[0].SourceID != "603" || results[0].Type != "movie" {
			t.Fatalf("resolve result = %#v", out)
		}
	})
}

func TestHandlerErrorMapping(t *testing.T) {
	h, _ := newTestHandler(t)

	_, err := callHandler(t, h, pluginwire.MethodDetail, pluginwire.DetailParams{SourceID: "404", Type: "movie"})
	wireError(t, err, pluginwire.CodeNotFound)

	_, err = callHandler(t, h, pluginwire.MethodCollection, pluginwire.CollectionParams{ID: "404"})
	wireError(t, err, pluginwire.CodeNotFound)

	_, err = callHandler(t, h, pluginwire.MethodDetail, pluginwire.DetailParams{SourceID: "777", Type: "movie"})
	pe := wireError(t, err, pluginwire.CodeProviderError)
	var data pluginwire.ProviderErrorData
	if err := json.Unmarshal(pe.Data, &data); err != nil {
		t.Fatalf("provider error data: %v", err)
	}
	if data.Code != "tmdb_error" || data.Message == "" {
		t.Errorf("provider error data = %+v", data)
	}

	_, err = callHandler(t, h, pluginwire.MethodSearch, pluginwire.SearchParams{Query: "boom"})
	wireError(t, err, pluginwire.CodeProviderError)

	_, err = h.Handle(context.Background(), pluginwire.MethodSearch, json.RawMessage(`{`))
	wireError(t, err, plugin.CodeInvalidParams)

	_, err = h.Handle(context.Background(), "no_such_method", json.RawMessage(`{}`))
	wireError(t, err, plugin.CodeMethodNotFound)
}

func TestConfigureRejectsMissingCredential(t *testing.T) {
	h := NewHandler(nil)
	for _, raw := range []string{``, `{}`, `null`, `{"other":"value"}`, `not-json`, `{"token":123}`, `[]`, `"token"`, `42`} {
		err := h.Configure(json.RawMessage(raw))
		wireError(t, err, pluginwire.CodeConfigError)
	}
}

func TestConfigureRejectsNullCredentialFields(t *testing.T) {
	for _, raw := range []string{
		`{"token":null,"api_key":null}`,
		`{"token":null,"api_key":""}`,
		`{"token":"tok","api_key":null}`,
		`{"token":null}`,
		`{"api_key": null}`,
	} {
		t.Run(raw, func(t *testing.T) {
			h := NewHandler(nil)
			err := h.Configure(json.RawMessage(raw))
			wireError(t, err, pluginwire.CodeConfigError)
		})
	}
}

func TestConfigureAppliesLiveCredential(t *testing.T) {
	h, log := newTestHandler(t)

	if err := h.Configure(json.RawMessage(`{"token":"tok-live","api_key":""}`)); err != nil {
		t.Fatalf("Configure token: %v", err)
	}
	if _, err := callHandler(t, h, pluginwire.MethodSearch, pluginwire.SearchParams{Query: "Matrix"}); err != nil {
		t.Fatalf("search with token: %v", err)
	}
	if got := log.last(); got.auth != "Bearer tok-live" || got.apiKey != "" {
		t.Errorf("token request = %+v", got)
	}

	if err := h.Configure(json.RawMessage(`{"token":"","api_key":"key-v3"}`)); err != nil {
		t.Fatalf("Configure api_key: %v", err)
	}
	if _, err := callHandler(t, h, pluginwire.MethodSearch, pluginwire.SearchParams{Query: "Matrix"}); err != nil {
		t.Fatalf("search with api_key: %v", err)
	}
	if got := log.last(); got.auth != "" || got.apiKey != "key-v3" {
		t.Errorf("api_key request = %+v", got)
	}

	if err := h.Configure(json.RawMessage(`{"token":"tok-only"}`)); err != nil {
		t.Fatalf("Configure token only: %v", err)
	}
	if _, err := callHandler(t, h, pluginwire.MethodSearch, pluginwire.SearchParams{Query: "Matrix"}); err != nil {
		t.Fatalf("search with token only: %v", err)
	}
	if got := log.last(); got.auth != "Bearer tok-only" {
		t.Errorf("token-only request = %+v", got)
	}

	// ADR-0056: a credential cleared from the screen leaves the provider
	// registered and answering nothing, without hitting the network.
	before := log.count()
	if err := h.Configure(json.RawMessage(`{"token":"","api_key":""}`)); err != nil {
		t.Fatalf("Configure empty: %v", err)
	}
	out, err := callHandler(t, h, pluginwire.MethodSearch, pluginwire.SearchParams{Query: "Matrix"})
	if err != nil {
		t.Fatalf("search unconfigured: %v", err)
	}
	if results, ok := out.([]pluginwire.Result); !ok || len(results) != 0 {
		t.Errorf("unconfigured search = %#v, want empty results", out)
	}
	if log.count() != before {
		t.Errorf("unconfigured search reached the network: %d -> %d", before, log.count())
	}
}

func TestPayloadCacheIsBounded(t *testing.T) {
	c := newPayloadCache(2)
	k1 := cacheKey{method: "m", sum: sha256.Sum256([]byte("a"))}
	k2 := cacheKey{method: "m", sum: sha256.Sum256([]byte("b"))}
	k3 := cacheKey{method: "m", sum: sha256.Sum256([]byte("c"))}

	c.put(k1, "1")
	c.put(k2, "2")
	if v, ok := c.get(k1); !ok || v != "1" {
		t.Errorf("cache get k1 = %v, %v", v, ok)
	}
	c.put(k3, "3")
	if c.len() != 2 {
		t.Errorf("cache len = %d, want 2", c.len())
	}
	if _, ok := c.get(k2); ok {
		t.Errorf("k2 should have been evicted as the least recently used")
	}
	if v, ok := c.get(k1); !ok || v != "1" {
		t.Errorf("k1 should survive (recently used): %v, %v", v, ok)
	}
}

func TestHandlerCachesPurePayloadsByMethodAndPayload(t *testing.T) {
	h := NewHandler(nil)
	raw := json.RawMessage(movieDetailJSON)
	params := mustParams(t, pluginwire.PayloadParams{Payload: raw})

	first, err := h.Handle(context.Background(), pluginwire.MethodMapDetail, params)
	if err != nil {
		t.Fatalf("first map_detail: %v", err)
	}
	second, err := h.Handle(context.Background(), pluginwire.MethodMapDetail, params)
	if err != nil {
		t.Fatalf("second map_detail: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("cached map_detail differs")
	}
	if h.cache.len() != 1 {
		t.Fatalf("cache len after map_detail = %d, want 1", h.cache.len())
	}

	if _, err := h.Handle(context.Background(), pluginwire.MethodSimilar, params); err != nil {
		t.Fatalf("similar: %v", err)
	}
	if _, err := h.Handle(context.Background(), pluginwire.MethodTvdbIDFromDetail, params); err != nil {
		t.Fatalf("tvdb_id_from_detail: %v", err)
	}
	if h.cache.len() != 3 {
		t.Errorf("cache len = %d, want 3 (one entry per method+payload)", h.cache.len())
	}
}

type failingTransport struct {
	fail func(*http.Request) error
}

func (t failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, t.fail(r)
}

func TestHandlerRedactsCredentialFromProviderError(t *testing.T) {
	t.Run("api_key embedded in the request URL", func(t *testing.T) {
		const apiKey = "v3-super-secret-api-key"
		client := tmdb.New(tmdb.Credencial{}, &http.Client{
			Transport: failingTransport{fail: func(r *http.Request) error {
				return fmt.Errorf("Get %q: dial tcp 127.0.0.1:1: connect: connection refused", r.URL.String())
			}},
		}, "https://api.themoviedb.org/3")
		h := NewHandler(client)
		if err := h.Configure(json.RawMessage(`{"token":"","api_key":"` + apiKey + `"}`)); err != nil {
			t.Fatalf("Configure: %v", err)
		}

		_, err := h.Handle(context.Background(), pluginwire.MethodSearch, mustParams(t, pluginwire.SearchParams{Query: "Matrix"}))
		pe := wireError(t, err, pluginwire.CodeProviderError)
		var data pluginwire.ProviderErrorData
		if err := json.Unmarshal(pe.Data, &data); err != nil {
			t.Fatalf("provider error data: %v", err)
		}
		if data.Code != "tmdb_error" {
			t.Errorf("provider error code = %q, want tmdb_error", data.Code)
		}
		if strings.Contains(data.Message, apiKey) {
			t.Errorf("provider error message leaked the api_key: %q", data.Message)
		}
		if !strings.Contains(data.Message, redactionMarker) {
			t.Errorf("provider error message = %q, want %q marker", data.Message, redactionMarker)
		}
	})

	t.Run("token embedded in the transport error", func(t *testing.T) {
		const token = "v4-super-secret-token"
		client := tmdb.New(tmdb.Credencial{}, &http.Client{
			Transport: failingTransport{fail: func(r *http.Request) error {
				return fmt.Errorf("transport failed with Authorization %s: connection reset", r.Header.Get("Authorization"))
			}},
		}, "https://api.themoviedb.org/3")
		h := NewHandler(client)
		if err := h.Configure(json.RawMessage(`{"token":"` + token + `","api_key":""}`)); err != nil {
			t.Fatalf("Configure: %v", err)
		}

		_, err := h.Handle(context.Background(), pluginwire.MethodSearch, mustParams(t, pluginwire.SearchParams{Query: "Matrix"}))
		pe := wireError(t, err, pluginwire.CodeProviderError)
		var data pluginwire.ProviderErrorData
		if err := json.Unmarshal(pe.Data, &data); err != nil {
			t.Fatalf("provider error data: %v", err)
		}
		if data.Code != "tmdb_error" {
			t.Errorf("provider error code = %q, want tmdb_error", data.Code)
		}
		if strings.Contains(data.Message, token) || strings.Contains(pe.Message, token) {
			t.Errorf("provider error leaked the token: message=%q outer=%q", data.Message, pe.Message)
		}
		if !strings.Contains(data.Message, redactionMarker) {
			t.Errorf("provider error message = %q, want %q marker", data.Message, redactionMarker)
		}
	})

	t.Run("timeout with rotated api_key is masked structurally", func(t *testing.T) {
		client := tmdb.New(tmdb.Credencial{}, &http.Client{
			Transport: failingTransport{fail: func(r *http.Request) error {
				return &url.Error{
					Op:  "Get",
					URL: "https://api.themoviedb.org/3/search/movie?api_key=old-secret-key",
					Err: context.DeadlineExceeded,
				}
			}},
		}, "https://api.themoviedb.org/3")
		h := NewHandler(client)
		if err := h.Configure(json.RawMessage(`{"token":"","api_key":"new-secret-key"}`)); err != nil {
			t.Fatalf("Configure: %v", err)
		}

		_, err := h.Handle(context.Background(), pluginwire.MethodSearch, mustParams(t, pluginwire.SearchParams{Query: "Matrix"}))
		pe := wireError(t, err, pluginwire.CodeProviderError)
		var data pluginwire.ProviderErrorData
		if err := json.Unmarshal(pe.Data, &data); err != nil {
			t.Fatalf("provider error data: %v", err)
		}
		if data.Code != "timeout" {
			t.Errorf("provider error code = %q, want timeout", data.Code)
		}
		if strings.Contains(data.Message, "old-secret-key") || strings.Contains(data.Message, "new-secret-key") {
			t.Errorf("timeout message leaked the api_key: %q", data.Message)
		}
		if !strings.Contains(data.Message, "api_key="+redactionMarker) {
			t.Errorf("timeout message = %q, want masked api_key", data.Message)
		}
	})

	t.Run("URL-encoded api_key in the request URL", func(t *testing.T) {
		const apiKey = "v3/key+with special"
		client := tmdb.New(tmdb.Credencial{}, &http.Client{
			Transport: failingTransport{fail: func(r *http.Request) error {
				return fmt.Errorf("Get %q: dial tcp: refused", r.URL.String())
			}},
		}, "https://api.themoviedb.org/3")
		h := NewHandler(client)
		if err := h.Configure(json.RawMessage(`{"token":"","api_key":"v3/key+with special"}`)); err != nil {
			t.Fatalf("Configure: %v", err)
		}

		_, err := h.Handle(context.Background(), pluginwire.MethodSearch, mustParams(t, pluginwire.SearchParams{Query: "Matrix"}))
		pe := wireError(t, err, pluginwire.CodeProviderError)
		var data pluginwire.ProviderErrorData
		if err := json.Unmarshal(pe.Data, &data); err != nil {
			t.Fatalf("provider error data: %v", err)
		}
		if strings.Contains(strings.ReplaceAll(data.Message, " ", ""), strings.ReplaceAll(apiKey, " ", "")) ||
			strings.Contains(data.Message, "v3%2Fkey%2Bwith+special") {
			t.Errorf("provider error message leaked the encoded api_key: %q", data.Message)
		}
	})
}
