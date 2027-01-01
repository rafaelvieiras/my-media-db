// Command plugin is the canned metadata provider plugin used by the
// pluginhost tests. It speaks the version 1 wire contract through
// plugin.Serve and pluginwire. Capabilities come from FIXTURE_CAPS (comma
// separated) and the plugin name from FIXTURE_NAME.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

func strp(s string) *string { return &s }

func main() {
	if waitFile := os.Getenv("FIXTURE_INIT_WAIT_FILE"); waitFile != "" {
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(waitFile); err == nil {
				break
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	name := os.Getenv("FIXTURE_NAME")
	if name == "" {
		name = "fixture"
	}
	var caps []string
	if raw := os.Getenv("FIXTURE_CAPS"); raw != "" {
		for _, c := range strings.Split(raw, ",") {
			if c = strings.TrimSpace(c); c != "" {
				caps = append(caps, c)
			}
		}
	}
	protocol := 0
	if raw := os.Getenv("FIXTURE_PROTOCOL"); raw != "" {
		protocol, _ = strconv.Atoi(raw)
	}

	var (
		mu         sync.Mutex
		config     = map[string]any{}
		configured int
	)
	token := func() string {
		mu.Lock()
		defer mu.Unlock()
		s, _ := config["token"].(string)
		if s == "" {
			return "none"
		}
		return s
	}
	// configuredTypes returns the optional comma-separated `types` restriction
	// of the fixture config: nil means every type is accepted (the generic
	// behavior the pluginhost tests rely on).
	configuredTypes := func() map[string]bool {
		mu.Lock()
		defer mu.Unlock()
		raw, _ := config["types"].(string)
		if raw == "" {
			return nil
		}
		out := map[string]bool{}
		for _, t := range strings.Split(raw, ",") {
			if t = strings.TrimSpace(t); t != "" {
				out[t] = true
			}
		}
		return out
	}
	configCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return configured
	}

	err := plugin.Serve(context.Background(), plugin.ServeConfig{
		Name:         name,
		Version:      "1",
		Protocol:     protocol,
		Capabilities: caps,
		OnConfigure: func(_ context.Context, raw json.RawMessage) error {
			parsed := map[string]any{}
			if len(raw) > 0 && string(raw) != "null" {
				if err := json.Unmarshal(raw, &parsed); err != nil {
					return err
				}
			}
			if reject, _ := parsed["reject"].(bool); reject {
				return errors.New("fixture rejected the configuration")
			}
			mu.Lock()
			config = parsed
			configured++
			mu.Unlock()
			return nil
		},
		Handler: plugin.HandlerFunc(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case pluginwire.MethodSearch:
				var p pluginwire.SearchParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				switch p.Query {
				case "crash":
					os.Exit(7)
				case "hang":
					<-ctx.Done()
					fmt.Fprintln(os.Stderr, "canceled")
					return nil, ctx.Err()
				case "notfound":
					return nil, &plugin.Error{Code: pluginwire.CodeNotFound, Message: "no such item"}
				case "provider-error":
					data, _ := json.Marshal(pluginwire.ProviderErrorData{Code: "rate_limited", Message: "slow down"})
					return nil, &plugin.Error{Code: pluginwire.CodeProviderError, Message: "provider failed", Data: data}
				}
				return []pluginwire.Result{{
					Source:        "fixture",
					SourceID:      fmt.Sprintf("%s:%d", token(), configCount()),
					Type:          p.Type,
					Title:         p.Query,
					OriginalTitle: "orig-" + p.Query,
					Year:          strp("2020"),
					Overview:      strp("overview " + p.Lang),
					PosterURL:     strp("https://img.example/" + p.Query),
				}}, nil

			case pluginwire.MethodDetail:
				var p pluginwire.DetailParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				if p.SourceID == "404" {
					return nil, &plugin.Error{Code: pluginwire.CodeNotFound, Message: "detail not found"}
				}
				payload, err := json.Marshal(map[string]any{
					"source_id": p.SourceID,
					"type":      p.Type,
					"langs":     p.Langs,
				})
				if err != nil {
					return nil, err
				}
				return pluginwire.DetailPayload{Payload: payload}, nil

			case pluginwire.MethodMapDetail:
				var p pluginwire.PayloadParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				var payload map[string]any
				if err := json.Unmarshal(p.Payload, &payload); err != nil {
					return nil, errors.New("map_detail: unreadable payload")
				}
				return map[string]any{
					"source_id": payload["source_id"],
					"title":     "mapped-" + token(),
				}, nil

			case pluginwire.MethodCollection:
				var p pluginwire.CollectionParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				if p.ID == "404" {
					return nil, &plugin.Error{Code: pluginwire.CodeNotFound, Message: "collection not found"}
				}
				return pluginwire.Collection{
					Source:      "fixture",
					SourceID:    p.ID,
					Name:        "Collection " + p.ID,
					Overview:    strp("lang " + p.Lang),
					BackdropURL: strp("https://img.example/backdrop.jpg"),
					Parts: []pluginwire.Result{{
						Source:   "fixture",
						SourceID: "part-1",
						Type:     "movie",
						Title:    "Part 1",
					}},
				}, nil

			case pluginwire.MethodAlternateTitles:
				var p pluginwire.AlternateTitlesParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				return []string{p.SourceID + "-alt", p.Type + "-alt"}, nil

			case pluginwire.MethodSeriesTree:
				var p pluginwire.SeriesTreeParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				if p.SourceID == "404" {
					return nil, &plugin.Error{Code: pluginwire.CodeNotFound, Message: "series not found"}
				}
				return pluginwire.SeriesTree{
					DefaultSeasonType: "official",
					SeasonTypes:       []string{"official", "dvd"},
					Seasons: []pluginwire.Season{{
						Ordering:     "official",
						SeasonNumber: 0,
						Name:         map[string]string{"en": "Specials"},
						Episodes: []pluginwire.Episode{{
							SourceID:    "ep-1",
							ExternalIDs: map[string]string{"tvdb": "100"},
							Title:       map[string]string{"en": "Pilot"},
							Numbering:   map[string]pluginwire.Number{"official": {Season: 0, Number: 1}},
							AirDate:     "2020-01-01",
						}},
					}},
					Groups: []pluginwire.EpisodeGroup{{SourceID: "g1", Name: "Order", Kind: "dvd", Episodes: 1, Mapped: 1}},
				}, nil

			case pluginwire.MethodSeriesRich:
				var p pluginwire.SeriesRichParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				if p.TvdbID == "none" {
					return pluginwire.SeriesRichResult{OK: false}, nil
				}
				return pluginwire.SeriesRichResult{
					Canonical: map[string]any{
						"tagline": "rich-" + p.TvdbID,
						"langs":   p.Langs,
					},
					OK: true,
				}, nil

			case pluginwire.MethodSimilar:
				var p pluginwire.PayloadParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				var payload map[string]any
				if err := json.Unmarshal(p.Payload, &payload); err != nil {
					return nil, errors.New("similar: unreadable payload")
				}
				return []pluginwire.Similar{{
					SourceID:  "sim-1",
					Type:      "movie",
					Title:     "Similar",
					Year:      strp("2018"),
					PosterURL: strp("https://img.example/sim.jpg"),
				}}, nil

			case pluginwire.MethodTvdbIDFromDetail:
				var p pluginwire.PayloadParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				var payload map[string]any
				if err := json.Unmarshal(p.Payload, &payload); err != nil {
					return pluginwire.TvdbIDResult{OK: false}, nil
				}
				if id, ok := payload["tvdb_id"].(string); ok && id != "" {
					return pluginwire.TvdbIDResult{TvdbID: id, OK: true}, nil
				}
				return pluginwire.TvdbIDResult{OK: false}, nil

			case pluginwire.MethodPersonFilmography:
				var p pluginwire.FilmographyParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				if p.SourceID == "404" {
					return nil, &plugin.Error{Code: pluginwire.CodeNotFound, Message: "person not found"}
				}
				return []pluginwire.Credit{{
					Source:    "fixture",
					SourceID:  "work-1",
					Type:      "movie",
					Title:     "Work " + p.SourceID,
					Kind:      "cast",
					Character: strp("Role"),
				}}, nil

			case pluginwire.MethodLibraryTypeDescribe:
				return librarytype.Descriptor{
					Type:        "music_video",
					ContentType: "music_video",
					EntityType:  "music_video",
					Name:        "Music Videos",
					Namespace:   "plugin.musicvideo@1",
				}, nil

			case pluginwire.MethodSupportsEntityType:
				var p pluginwire.SupportsEntityTypeParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				return pluginwire.SupportsEntityTypeResult{Supported: p.Type == "music_video"}, nil

			case pluginwire.MethodLibraryTypeClassify:
				var p pluginwire.LibraryTypeClassifyParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				items := make([]librarytype.ClassifyResult, 0, len(p.Files))
				for _, f := range p.Files {
					items = append(items, librarytype.ClassifyResult{Path: f.Path, GroupKey: f.Dir, Title: f.Name})
				}
				return pluginwire.LibraryTypeClassifyResult{Items: items}, nil

			case pluginwire.MethodArtwork:
				var p pluginwire.ArtworkParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				lang := ""
				if len(p.Langs) > 0 {
					lang = p.Langs[0]
				}
				return []pluginwire.Artwork{
					{
						Kind:  "poster",
						URL:   "https://img.example/" + p.Type + "/" + p.IDs.Tmdb + ":" + p.IDs.Imdb + ":" + p.IDs.Tvdb + ":" + p.IDs.Mbid,
						Lang:  lang,
						Likes: 10,
					},
					{
						Kind:     "disc",
						URL:      "https://img.example/disc",
						Lang:     "en",
						Likes:    6,
						DiscType: "bluray",
						Disc:     1,
						Season:   "all",
					},
				}, nil

			case pluginwire.MethodArtworkAvailable:
				var p pluginwire.ArtworkAvailableParams
				if len(params) > 0 && string(params) != "null" {
					if err := json.Unmarshal(params, &p); err != nil {
						return nil, err
					}
				}
				if token() == "err" {
					data, _ := json.Marshal(pluginwire.ProviderErrorData{Code: "fixture_error", Message: "availability failed"})
					return nil, &plugin.Error{Code: pluginwire.CodeProviderError, Message: "provider failed", Data: data}
				}
				available := token() != "none"
				if available && p.Type != "" {
					if types := configuredTypes(); types != nil && !types[p.Type] {
						available = false
					}
				}
				return pluginwire.ArtworkAvailableResult{Available: available}, nil

			case pluginwire.MethodResolveID:
				var p pluginwire.ResolveIDParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				return []pluginwire.Result{{
					Source:   p.Reference.Source,
					SourceID: p.Reference.ID,
					Type:     p.Reference.Type,
					Title:    "Resolved " + p.Reference.ID,
				}}, nil

			default:
				return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "unknown method " + method}
			}
		}),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture plugin:", err)
		time.Sleep(10 * time.Millisecond)
		os.Exit(1)
	}
}
