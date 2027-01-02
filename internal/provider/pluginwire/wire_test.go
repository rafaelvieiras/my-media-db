package pluginwire

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }

func roundTrip[T any](t *testing.T, v T) T {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v (raw %s)", err, raw)
	}
	return out
}

func checkRoundTrip[W any, P any](t *testing.T, in P, toWire func(P) W, toProvider func(W) P) {
	t.Helper()
	wire := toWire(in)
	decoded := roundTrip(t, wire)
	if !reflect.DeepEqual(wire, decoded) {
		t.Errorf("wire round trip mismatch:\n got %#v\nwant %#v", decoded, wire)
	}
	if got := toProvider(decoded); !reflect.DeepEqual(in, got) {
		t.Errorf("provider round trip mismatch:\n got %#v\nwant %#v", got, in)
	}
}

func fullResult() provider.ResultadoExterno {
	return provider.ResultadoExterno{
		Source:         "tmdb",
		SourceID:       "42",
		Type:           "movie",
		Title:          "Example",
		TituloOriginal: "Example Original",
		Year:           strp("2020"),
		Overview:       strp("An overview"),
		Artists:        []string{"Artist A", "Artist B"},
		PosterURL:      strp("https://img.example/poster.jpg"),
		Saved:          true,
	}
}

func fullEpisode() provider.EpisodioExterno {
	return provider.EpisodioExterno{
		SourceID:       "ep-1",
		ExternalIDs:    map[string]string{"tvdb": "100", "imdb": "tt0000001"},
		Title:          map[string]string{"en": "Pilot", "pt-BR": "Piloto"},
		Overview:       map[string]string{"en": "The beginning"},
		AbsoluteNumber: intp(1),
		Numbering: map[string]provider.Numero{
			"official": {Season: 0, Number: 1},
			"absolute": {Season: 1, Number: 3},
		},
		AirDate:  "2020-01-02",
		Runtime:  intp(45),
		StillURL: "https://img.example/still.jpg",
	}
}

func fullSeason() provider.TemporadaExterna {
	return provider.TemporadaExterna{
		Ordering:     "official",
		SeasonNumber: 1,
		Name:         map[string]string{"en": "Season 1"},
		Year:         "2020",
		PosterURL:    "https://img.example/season.jpg",
		Episodios:    []provider.EpisodioExterno{fullEpisode()},
	}
}

func fullTree() provider.SerieArvore {
	return provider.SerieArvore{
		DefaultSeasonType: "official",
		SeasonTypes:       []string{"official", "dvd", "absolute"},
		Temporadas:        []provider.TemporadaExterna{fullSeason()},
		Groups: []provider.EpisodeGroup{
			{SourceID: "g1", Name: "Blu-ray Order", Kind: "bluray", Episodes: 10, Mapped: 8, Note: "2 unmatched"},
			{SourceID: "g2", Name: "Empty", Kind: "dvd", Episodes: 0, Mapped: 0},
		},
	}
}

func fullCollection() provider.Colecao {
	return provider.Colecao{
		Source:      "tmdb",
		SourceID:    "77",
		Name:        "Example Collection",
		Overview:    strp("A set"),
		PosterURL:   strp("https://img.example/collection.jpg"),
		BackdropURL: strp("https://img.example/backdrop.jpg"),
		Parts:       []provider.ResultadoExterno{fullResult()},
	}
}

func fullCredit() provider.CreditoFilmografia {
	return provider.CreditoFilmografia{
		Source:         "tmdb",
		SourceID:       "9",
		Type:           "tv",
		Title:          "Example Show",
		TituloOriginal: "Example Show Original",
		Year:           strp("2021"),
		PosterURL:      strp("https://img.example/show.jpg"),
		Kind:           "cast",
		Character:      strp("The Lead"),
		Job:            strp("Producer"),
	}
}

func fullExternalIDs() provider.ExternalIDs {
	return provider.ExternalIDs{Tmdb: "603", Imdb: "tt0133093", Tvdb: "81189", Mbid: "mbid-1"}
}

func fullArtwork() provider.Arte {
	return provider.Arte{
		Kind:     "disc",
		URL:      "https://assets.fanart.tv/disc/bluray.png",
		Lang:     "en",
		Likes:    6,
		DiscType: "bluray",
		Disc:     1,
		Season:   "all",
	}
}

func fullSimilar() provider.Similar {
	return provider.Similar{
		SourceID:       "55",
		Type:           "movie",
		Title:          "Similar Example",
		TituloOriginal: "Similar Original",
		Year:           strp("2019"),
		PosterURL:      strp("https://img.example/similar.jpg"),
	}
}

func TestDTORoundTrip(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"Result", func(t *testing.T) {
			checkRoundTrip(t, fullResult(), ResultFromProvider, Result.ToProvider)
			checkRoundTrip(t, provider.ResultadoExterno{}, ResultFromProvider, Result.ToProvider)
		}},
		{"Collection", func(t *testing.T) {
			checkRoundTrip(t, fullCollection(), CollectionFromProvider, Collection.ToProvider)
			checkRoundTrip(t, provider.Colecao{}, CollectionFromProvider, Collection.ToProvider)
		}},
		{"ExternalIDs", func(t *testing.T) {
			checkRoundTrip(t, fullExternalIDs(), ExternalIDsFromProvider, ExternalIDs.ToProvider)
			checkRoundTrip(t, provider.ExternalIDs{}, ExternalIDsFromProvider, ExternalIDs.ToProvider)
		}},
		{"Artwork", func(t *testing.T) {
			checkRoundTrip(t, fullArtwork(), ArtworkFromProvider, Artwork.ToProvider)
			checkRoundTrip(t, provider.Arte{}, ArtworkFromProvider, Artwork.ToProvider)
		}},
		{"Similar", func(t *testing.T) {
			checkRoundTrip(t, fullSimilar(), SimilarFromProvider, Similar.ToProvider)
			checkRoundTrip(t, provider.Similar{}, SimilarFromProvider, Similar.ToProvider)
		}},
		{"Credit", func(t *testing.T) {
			checkRoundTrip(t, fullCredit(), CreditFromProvider, Credit.ToProvider)
			checkRoundTrip(t, provider.CreditoFilmografia{}, CreditFromProvider, Credit.ToProvider)
		}},
		{"IDReference", func(t *testing.T) {
			checkRoundTrip(t, provider.ReferenciaDeID{Fonte: "tmdb", ID: "42", Tipo: "movie"}, IDReferenceFromProvider, IDReference.ToProvider)
			checkRoundTrip(t, provider.ReferenciaDeID{}, IDReferenceFromProvider, IDReference.ToProvider)
		}},
		{"EpisodeGroup", func(t *testing.T) {
			group := provider.EpisodeGroup{SourceID: "g1", Name: "Order", Kind: "dvd", Episodes: 4, Mapped: 3, Note: "n"}
			checkRoundTrip(t, group, EpisodeGroupFromProvider, EpisodeGroup.ToProvider)
			checkRoundTrip(t, provider.EpisodeGroup{}, EpisodeGroupFromProvider, EpisodeGroup.ToProvider)
		}},
		{"Number", func(t *testing.T) {
			checkRoundTrip(t, provider.Numero{Season: 0, Number: 3}, NumberFromProvider, Number.ToProvider)
		}},
		{"Episode", func(t *testing.T) {
			checkRoundTrip(t, fullEpisode(), EpisodeFromProvider, Episode.ToProvider)
			checkRoundTrip(t, provider.EpisodioExterno{}, EpisodeFromProvider, Episode.ToProvider)
		}},
		{"Season", func(t *testing.T) {
			checkRoundTrip(t, fullSeason(), SeasonFromProvider, Season.ToProvider)
			checkRoundTrip(t, provider.TemporadaExterna{}, SeasonFromProvider, Season.ToProvider)
		}},
		{"SeriesTree", func(t *testing.T) {
			checkRoundTrip(t, fullTree(), SeriesTreeFromProvider, SeriesTree.ToProvider)
			checkRoundTrip(t, provider.SerieArvore{}, SeriesTreeFromProvider, SeriesTree.ToProvider)
		}},
		{"ResultSlices", func(t *testing.T) {
			in := []provider.ResultadoExterno{fullResult()}
			checkRoundTrip(t, in, ResultsFromProvider, ResultsToProvider)
			checkRoundTrip(t, []provider.ResultadoExterno{}, ResultsFromProvider, ResultsToProvider)
			checkRoundTrip(t, []provider.ResultadoExterno(nil), ResultsFromProvider, ResultsToProvider)
		}},
		{"SimilarSlices", func(t *testing.T) {
			in := []provider.Similar{fullSimilar()}
			checkRoundTrip(t, in, SimilarsFromProvider, SimilarsToProvider)
			checkRoundTrip(t, []provider.Similar(nil), SimilarsFromProvider, SimilarsToProvider)
		}},
		{"CreditSlices", func(t *testing.T) {
			in := []provider.CreditoFilmografia{fullCredit()}
			checkRoundTrip(t, in, CreditsFromProvider, CreditsToProvider)
			checkRoundTrip(t, []provider.CreditoFilmografia(nil), CreditsFromProvider, CreditsToProvider)
		}},
		{"ArtworkSlices", func(t *testing.T) {
			in := []provider.Arte{fullArtwork()}
			checkRoundTrip(t, in, ArtworksFromProvider, ArtworksToProvider)
			checkRoundTrip(t, []provider.Arte{}, ArtworksFromProvider, ArtworksToProvider)
			checkRoundTrip(t, []provider.Arte(nil), ArtworksFromProvider, ArtworksToProvider)
		}},
		{"PayloadBoxes", func(t *testing.T) {
			payload := json.RawMessage(`{"detail":true}`)
			checkRoundTrip(t, payload,
				func(p json.RawMessage) DetailPayload { return DetailPayload{Payload: p} },
				func(d DetailPayload) json.RawMessage { return d.Payload })
			checkRoundTrip(t, payload,
				func(p json.RawMessage) PayloadParams { return PayloadParams{Payload: p} },
				func(p PayloadParams) json.RawMessage { return p.Payload })
			checkRoundTrip(t, SeriesRichResult{Canonical: map[string]any{"tagline": "hi"}, OK: true}, identity[SeriesRichResult], identity[SeriesRichResult])
			checkRoundTrip(t, SeriesRichResult{}, identity[SeriesRichResult], identity[SeriesRichResult])
			checkRoundTrip(t, TvdbIDResult{TvdbID: "99", OK: true}, identity[TvdbIDResult], identity[TvdbIDResult])
			checkRoundTrip(t, TvdbIDResult{}, identity[TvdbIDResult], identity[TvdbIDResult])
			checkRoundTrip(t, ProviderErrorData{Code: "rate_limited", Message: "slow down"}, identity[ProviderErrorData], identity[ProviderErrorData])
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

func identity[T any](v T) T { return v }

func TestWireJSONFieldNames(t *testing.T) {
	t.Parallel()
	collection := CollectionFromProvider(fullCollection())
	tree := SeriesTreeFromProvider(fullTree())
	tests := []struct {
		name string
		wire any
		want []string
	}{
		{"Result", ResultFromProvider(fullResult()), []string{"source", "source_id", "type", "title", "original_title", "year", "overview", "artists", "poster_url", "saved"}},
		{"Collection", collection, []string{"source", "source_id", "name", "overview", "poster_url", "backdrop_url", "parts"}},
		{"ExternalIDs", ExternalIDsFromProvider(fullExternalIDs()), []string{"tmdb", "imdb", "tvdb", "mbid"}},
		{"Artwork", ArtworkFromProvider(fullArtwork()), []string{"kind", "url", "lang", "likes", "disc_type", "disc", "season"}},
		{"Similar", SimilarFromProvider(fullSimilar()), []string{"source_id", "type", "title", "original_title", "year", "poster_url"}},
		{"Credit", CreditFromProvider(fullCredit()), []string{"source", "source_id", "type", "title", "original_title", "year", "poster_url", "kind", "character", "job"}},
		{"IDReference", IDReference{Source: "tmdb", ID: "1", Type: "movie"}, []string{"source", "id", "type"}},
		{"EpisodeGroup", EpisodeGroupFromProvider(provider.EpisodeGroup{SourceID: "g", Name: "n", Kind: "k", Episodes: 1, Mapped: 1, Note: "x"}), []string{"source_id", "name", "kind", "episodes", "mapped", "note"}},
		{"Number", Number{Season: 0, Number: 7}, []string{"season", "number"}},
		{"Episode", EpisodeFromProvider(fullEpisode()), []string{"source_id", "external_ids", "title", "overview", "absolute_number", "numbering", "air_date", "runtime", "still_url"}},
		{"Season", tree.Seasons[0], []string{"ordering", "season_number", "name", "year", "poster_url", "episodes"}},
		{"SeriesTree", tree, []string{"default_season_type", "season_types", "seasons", "groups"}},
		{"DetailPayload", DetailPayload{Payload: json.RawMessage(`{"a":1}`)}, []string{"payload"}},
		{"ConfigureParams", ConfigureParams{Config: json.RawMessage(`{}`)}, []string{"config"}},
		{"SearchParams", SearchParams{Query: "q", Type: "movie", Lang: "en"}, []string{"query", "type", "lang"}},
		{"DetailParams", DetailParams{SourceID: "1", Type: "tv", Langs: []string{"en"}}, []string{"source_id", "type", "langs"}},
		{"PayloadParams", PayloadParams{Payload: json.RawMessage(`{}`)}, []string{"payload"}},
		{"CollectionParams", CollectionParams{ID: "1", Lang: "en"}, []string{"id", "lang"}},
		{"AlternateTitlesParams", AlternateTitlesParams{Type: "movie", SourceID: "1"}, []string{"type", "source_id"}},
		{"SeriesTreeParams", SeriesTreeParams{SourceID: "1", Langs: []string{"en"}}, []string{"source_id", "langs"}},
		{"SeriesRichParams", SeriesRichParams{TvdbID: "1", Langs: []string{"en"}}, []string{"tvdb_id", "langs"}},
		{"SeriesRichResult", SeriesRichResult{Canonical: map[string]any{"x": 1}, OK: true}, []string{"canonical", "ok"}},
		{"TvdbIDResult", TvdbIDResult{TvdbID: "1", OK: true}, []string{"tvdb_id", "ok"}},
		{"FilmographyParams", FilmographyParams{SourceID: "1", Lang: "en"}, []string{"source_id", "lang"}},
		{"ResolveIDParams", ResolveIDParams{Reference: IDReference{Source: "tmdb", ID: "1"}, Lang: "en"}, []string{"reference", "lang"}},
		{"ArtworkParams", ArtworkParams{IDs: ExternalIDsFromProvider(fullExternalIDs()), Type: "movie", Langs: []string{"en"}}, []string{"ids", "type", "langs"}},
		{"ArtworkAvailableParams", ArtworkAvailableParams{Type: "movie"}, []string{"type"}},
		{"ArtworkAvailableResult", ArtworkAvailableResult{Available: true}, []string{"available"}},
		{"ArtworkIDsUsableParams", ArtworkIDsUsableParams{IDs: ExternalIDsFromProvider(fullExternalIDs()), Type: "tv"}, []string{"ids", "type"}},
		{"ArtworkIDsUsableResult", ArtworkIDsUsableResult{Usable: true}, []string{"usable"}},
		{"ProviderErrorData", ProviderErrorData{Code: "c", Message: "m"}, []string{"code", "message"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.wire)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			keys := make([]string, 0, len(got))
			for k := range got {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			want := append([]string(nil), tc.want...)
			sort.Strings(want)
			if !reflect.DeepEqual(keys, want) {
				t.Errorf("keys = %v, want %v", keys, want)
			}
		})
	}
}

func TestZeroOptionalFieldsAreOmitted(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(ResultFromProvider(provider.ResultadoExterno{Source: "tmdb", SourceID: "1", Type: "movie", Title: "T"}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"original_title", "year", "overview", "artists", "poster_url", "saved"} {
		if _, ok := got[key]; ok {
			t.Errorf("optional zero field %q should be omitted: %s", key, raw)
		}
	}
}

func TestExternalIDsOmitEmptyFields(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(ExternalIDsFromProvider(provider.ExternalIDs{Tmdb: "603"}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got) != 1 || got["tmdb"] != "603" {
		t.Errorf("external ids JSON = %s, want only tmdb", raw)
	}
}

func TestProtocolAndCodeConstants(t *testing.T) {
	t.Parallel()
	if ProtocolVersion != 1 {
		t.Errorf("ProtocolVersion = %d, want 1", ProtocolVersion)
	}
	if CodeNotFound != -32001 || CodeProviderError != -32002 || CodeProtocolMismatch != -32010 || CodeConfigError != -32011 {
		t.Errorf("unexpected error codes: %d %d %d %d", CodeNotFound, CodeProviderError, CodeProtocolMismatch, CodeConfigError)
	}
	for _, m := range []string{
		MethodInitialize, MethodConfigure, MethodCancel, MethodShutdown,
		MethodSearch, MethodDetail, MethodMapDetail, MethodCollection,
		MethodAlternateTitles, MethodSeriesTree, MethodSeriesRich, MethodSimilar,
		MethodTvdbIDFromDetail, MethodPersonFilmography, MethodResolveID,
		MethodArtwork, MethodArtworkAvailable, MethodArtworkIDsUsable,
	} {
		if m == "" {
			t.Error("empty method name")
		}
	}
	for _, c := range []string{
		CapabilityCollection, CapabilityAlternativeTitles, CapabilitySeries,
		CapabilitySeriesRich, CapabilityTvdbCross, CapabilitySimilar,
		CapabilityPerson, CapabilityIDResolver, CapabilityArtwork,
	} {
		if c == "" {
			t.Error("empty capability name")
		}
	}
}
