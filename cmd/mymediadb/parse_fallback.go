package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

// parseFallback keeps the ADR-0024 read guarantee when the codec registry runs
// over the TMDB plugin host: a cached payload must stay readable even when the
// child cannot answer. The pure parse methods try the plugin first — the single
// TMDB implementation in normal operation — and fall back to the in-process
// client on any failure. Live calls (Buscar/BuscarDetalhe) never fall back: the
// plugin is their only implementation.
type parseFallback struct {
	primary  provider.Provider
	fallback provider.Provider
}

var (
	_ provider.Provider            = (*parseFallback)(nil)
	_ provider.SimilarProvider     = (*parseFallback)(nil)
	_ provider.TvdbCruzadoProvider = (*parseFallback)(nil)
)

func newParseFallback(primary, fallback provider.Provider) *parseFallback {
	return &parseFallback{primary: primary, fallback: fallback}
}

func (f *parseFallback) Nome() string { return f.primary.Nome() }

func (f *parseFallback) Buscar(ctx context.Context, query, tipo, lang string) ([]provider.ResultadoExterno, error) {
	return f.primary.Buscar(ctx, query, tipo, lang)
}

func (f *parseFallback) BuscarDetalhe(ctx context.Context, sourceID, tipo string, langs []string) (json.RawMessage, error) {
	return f.primary.BuscarDetalhe(ctx, sourceID, tipo, langs)
}

func (f *parseFallback) MapearDetalhe(raw json.RawMessage) (map[string]any, error) {
	out, err := f.primary.MapearDetalhe(raw)
	if err == nil {
		return out, nil
	}
	out, fallbackErr := f.fallback.MapearDetalhe(raw)
	if fallbackErr != nil {
		return nil, fmt.Errorf("plugin: %w; in-process fallback: %v", err, fallbackErr)
	}
	log.Printf("codecs: tmdb plugin parse failed (%v); answered by the in-process fallback", err)
	return out, nil
}

func (f *parseFallback) Similares(raw json.RawMessage) ([]provider.Similar, error) {
	primary, ok := f.primary.(provider.SimilarProvider)
	var firstErr error
	if ok {
		out, err := primary.Similares(raw)
		if err == nil {
			return out, nil
		}
		firstErr = err
	} else {
		firstErr = fmt.Errorf("primary does not implement SimilarProvider")
	}
	fallback, ok := f.fallback.(provider.SimilarProvider)
	if !ok {
		return nil, firstErr
	}
	out, fallbackErr := fallback.Similares(raw)
	if fallbackErr != nil {
		return nil, fmt.Errorf("plugin: %w; in-process fallback: %v", firstErr, fallbackErr)
	}
	log.Printf("codecs: tmdb plugin similar parse failed (%v); answered by the in-process fallback", firstErr)
	return out, nil
}

func (f *parseFallback) TvdbIDDoDetalheSerie(raw json.RawMessage) (string, bool) {
	if primary, ok := f.primary.(provider.TvdbCruzadoProvider); ok {
		if id, found := primary.TvdbIDDoDetalheSerie(raw); found {
			return id, true
		}
	}
	if fallback, ok := f.fallback.(provider.TvdbCruzadoProvider); ok {
		return fallback.TvdbIDDoDetalheSerie(raw)
	}
	return "", false
}
