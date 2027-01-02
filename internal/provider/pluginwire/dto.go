package pluginwire

import "github.com/rafaelvieiras/my-media-db/internal/provider"

// Result mirrors provider.ResultadoExterno: one external search result.
type Result struct {
	Source        string   `json:"source"`
	SourceID      string   `json:"source_id"`
	Type          string   `json:"type"`
	Title         string   `json:"title"`
	OriginalTitle string   `json:"original_title,omitempty"`
	Year          *string  `json:"year,omitempty"`
	Overview      *string  `json:"overview,omitempty"`
	Artists       []string `json:"artists,omitempty"`
	PosterURL     *string  `json:"poster_url,omitempty"`
	Saved         bool     `json:"saved,omitempty"`
}

// Collection mirrors provider.Colecao.
type Collection struct {
	Source      string   `json:"source"`
	SourceID    string   `json:"source_id"`
	Name        string   `json:"name"`
	Overview    *string  `json:"overview,omitempty"`
	PosterURL   *string  `json:"poster_url,omitempty"`
	BackdropURL *string  `json:"backdrop_url,omitempty"`
	Parts       []Result `json:"parts"`
}

// Similar mirrors provider.Similar.
type Similar struct {
	SourceID      string  `json:"source_id"`
	Type          string  `json:"type"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title,omitempty"`
	Year          *string `json:"year,omitempty"`
	PosterURL     *string `json:"poster_url,omitempty"`
}

// Credit mirrors provider.CreditoFilmografia.
type Credit struct {
	Source        string  `json:"source"`
	SourceID      string  `json:"source_id"`
	Type          string  `json:"type"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title,omitempty"`
	Year          *string `json:"year,omitempty"`
	PosterURL     *string `json:"poster_url,omitempty"`
	Kind          string  `json:"kind"`
	Character     *string `json:"character,omitempty"`
	Job           *string `json:"job,omitempty"`
}

// IDReference mirrors provider.ReferenciaDeID.
type IDReference struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Type   string `json:"type,omitempty"`
}

// EpisodeGroup mirrors provider.EpisodeGroup.
type EpisodeGroup struct {
	SourceID string `json:"source_id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Episodes int    `json:"episodes"`
	Mapped   int    `json:"mapped"`
	Note     string `json:"note,omitempty"`
}

// Number mirrors provider.Numero: the (season, number) pair of an episode in
// one ordering. Season 0 (specials) is valid, so zero is not omitted.
type Number struct {
	Season int `json:"season"`
	Number int `json:"number"`
}

// Episode mirrors provider.EpisodioExterno.
type Episode struct {
	SourceID       string            `json:"source_id"`
	ExternalIDs    map[string]string `json:"external_ids"`
	Title          map[string]string `json:"title"`
	Overview       map[string]string `json:"overview"`
	AbsoluteNumber *int              `json:"absolute_number,omitempty"`
	Numbering      map[string]Number `json:"numbering"`
	AirDate        string            `json:"air_date,omitempty"`
	Runtime        *int              `json:"runtime,omitempty"`
	StillURL       string            `json:"still_url,omitempty"`
}

// Season mirrors provider.TemporadaExterna.
type Season struct {
	Ordering     string            `json:"ordering"`
	SeasonNumber int               `json:"season_number"`
	Name         map[string]string `json:"name"`
	Year         string            `json:"year,omitempty"`
	PosterURL    string            `json:"poster_url,omitempty"`
	Episodes     []Episode         `json:"episodes"`
}

// SeriesTree mirrors provider.SerieArvore.
type SeriesTree struct {
	DefaultSeasonType string         `json:"default_season_type"`
	SeasonTypes       []string       `json:"season_types"`
	Seasons           []Season       `json:"seasons"`
	Groups            []EpisodeGroup `json:"groups"`
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func convertSlice[In, Out any](in []In, conv func(In) Out) []Out {
	if in == nil {
		return nil
	}
	out := make([]Out, len(in))
	for i, v := range in {
		out[i] = conv(v)
	}
	return out
}

func convertMap[In, Out any](in map[string]In, conv func(In) Out) map[string]Out {
	if in == nil {
		return nil
	}
	out := make(map[string]Out, len(in))
	for k, v := range in {
		out[k] = conv(v)
	}
	return out
}

// ResultFromProvider converts a provider.ResultadoExterno to its wire form.
func ResultFromProvider(r provider.ResultadoExterno) Result {
	return Result{
		Source:        r.Source,
		SourceID:      r.SourceID,
		Type:          r.Type,
		Title:         r.Title,
		OriginalTitle: r.TituloOriginal,
		Year:          cloneStringPtr(r.Year),
		Overview:      cloneStringPtr(r.Overview),
		Artists:       cloneStrings(r.Artists),
		PosterURL:     cloneStringPtr(r.PosterURL),
		Saved:         r.Saved,
	}
}

// ToProvider converts the wire result back to provider.ResultadoExterno.
func (r Result) ToProvider() provider.ResultadoExterno {
	return provider.ResultadoExterno{
		Source:         r.Source,
		SourceID:       r.SourceID,
		Type:           r.Type,
		Title:          r.Title,
		TituloOriginal: r.OriginalTitle,
		Year:           cloneStringPtr(r.Year),
		Overview:       cloneStringPtr(r.Overview),
		Artists:        cloneStrings(r.Artists),
		PosterURL:      cloneStringPtr(r.PosterURL),
		Saved:          r.Saved,
	}
}

// ResultsFromProvider converts a slice of results to wire form.
func ResultsFromProvider(in []provider.ResultadoExterno) []Result {
	return convertSlice(in, ResultFromProvider)
}

// ResultsToProvider converts a slice of wire results to provider form.
func ResultsToProvider(in []Result) []provider.ResultadoExterno {
	return convertSlice(in, Result.ToProvider)
}

// CollectionFromProvider converts a provider.Colecao to its wire form.
func CollectionFromProvider(c provider.Colecao) Collection {
	return Collection{
		Source:      c.Source,
		SourceID:    c.SourceID,
		Name:        c.Name,
		Overview:    cloneStringPtr(c.Overview),
		PosterURL:   cloneStringPtr(c.PosterURL),
		BackdropURL: cloneStringPtr(c.BackdropURL),
		Parts:       ResultsFromProvider(c.Parts),
	}
}

// ToProvider converts the wire collection back to provider.Colecao.
func (c Collection) ToProvider() provider.Colecao {
	return provider.Colecao{
		Source:      c.Source,
		SourceID:    c.SourceID,
		Name:        c.Name,
		Overview:    cloneStringPtr(c.Overview),
		PosterURL:   cloneStringPtr(c.PosterURL),
		BackdropURL: cloneStringPtr(c.BackdropURL),
		Parts:       ResultsToProvider(c.Parts),
	}
}

// SimilarFromProvider converts a provider.Similar to its wire form.
func SimilarFromProvider(s provider.Similar) Similar {
	return Similar{
		SourceID:      s.SourceID,
		Type:          s.Type,
		Title:         s.Title,
		OriginalTitle: s.TituloOriginal,
		Year:          cloneStringPtr(s.Year),
		PosterURL:     cloneStringPtr(s.PosterURL),
	}
}

// ToProvider converts the wire similar item back to provider.Similar.
func (s Similar) ToProvider() provider.Similar {
	return provider.Similar{
		SourceID:       s.SourceID,
		Type:           s.Type,
		Title:          s.Title,
		TituloOriginal: s.OriginalTitle,
		Year:           cloneStringPtr(s.Year),
		PosterURL:      cloneStringPtr(s.PosterURL),
	}
}

// SimilarsFromProvider converts a slice of similar items to wire form.
func SimilarsFromProvider(in []provider.Similar) []Similar {
	return convertSlice(in, SimilarFromProvider)
}

// SimilarsToProvider converts a slice of wire similar items to provider form.
func SimilarsToProvider(in []Similar) []provider.Similar {
	return convertSlice(in, Similar.ToProvider)
}

// CreditFromProvider converts a provider.CreditoFilmografia to its wire form.
func CreditFromProvider(c provider.CreditoFilmografia) Credit {
	return Credit{
		Source:        c.Source,
		SourceID:      c.SourceID,
		Type:          c.Type,
		Title:         c.Title,
		OriginalTitle: c.TituloOriginal,
		Year:          cloneStringPtr(c.Year),
		PosterURL:     cloneStringPtr(c.PosterURL),
		Kind:          c.Kind,
		Character:     cloneStringPtr(c.Character),
		Job:           cloneStringPtr(c.Job),
	}
}

// ToProvider converts the wire credit back to provider.CreditoFilmografia.
func (c Credit) ToProvider() provider.CreditoFilmografia {
	return provider.CreditoFilmografia{
		Source:         c.Source,
		SourceID:       c.SourceID,
		Type:           c.Type,
		Title:          c.Title,
		TituloOriginal: c.OriginalTitle,
		Year:           cloneStringPtr(c.Year),
		PosterURL:      cloneStringPtr(c.PosterURL),
		Kind:           c.Kind,
		Character:      cloneStringPtr(c.Character),
		Job:            cloneStringPtr(c.Job),
	}
}

// CreditsFromProvider converts a slice of credits to wire form.
func CreditsFromProvider(in []provider.CreditoFilmografia) []Credit {
	return convertSlice(in, CreditFromProvider)
}

// CreditsToProvider converts a slice of wire credits to provider form.
func CreditsToProvider(in []Credit) []provider.CreditoFilmografia {
	return convertSlice(in, Credit.ToProvider)
}

// IDReferenceFromProvider converts a provider.ReferenciaDeID to its wire form.
func IDReferenceFromProvider(r provider.ReferenciaDeID) IDReference {
	return IDReference{Source: r.Fonte, ID: r.ID, Type: r.Tipo}
}

// ToProvider converts the wire reference back to provider.ReferenciaDeID.
func (r IDReference) ToProvider() provider.ReferenciaDeID {
	return provider.ReferenciaDeID{Fonte: r.Source, ID: r.ID, Tipo: r.Type}
}

// EpisodeGroupFromProvider converts a provider.EpisodeGroup to its wire form.
func EpisodeGroupFromProvider(g provider.EpisodeGroup) EpisodeGroup {
	return EpisodeGroup{
		SourceID: g.SourceID,
		Name:     g.Name,
		Kind:     g.Kind,
		Episodes: g.Episodes,
		Mapped:   g.Mapped,
		Note:     g.Note,
	}
}

// ToProvider converts the wire episode group back to provider.EpisodeGroup.
func (g EpisodeGroup) ToProvider() provider.EpisodeGroup {
	return provider.EpisodeGroup{
		SourceID: g.SourceID,
		Name:     g.Name,
		Kind:     g.Kind,
		Episodes: g.Episodes,
		Mapped:   g.Mapped,
		Note:     g.Note,
	}
}

// NumberFromProvider converts a provider.Numero to its wire form.
func NumberFromProvider(n provider.Numero) Number {
	return Number{Season: n.Season, Number: n.Number}
}

// ToProvider converts the wire number back to provider.Numero.
func (n Number) ToProvider() provider.Numero {
	return provider.Numero{Season: n.Season, Number: n.Number}
}

// EpisodeFromProvider converts a provider.EpisodioExterno to its wire form.
func EpisodeFromProvider(e provider.EpisodioExterno) Episode {
	return Episode{
		SourceID:       e.SourceID,
		ExternalIDs:    cloneStringMap(e.ExternalIDs),
		Title:          cloneStringMap(e.Title),
		Overview:       cloneStringMap(e.Overview),
		AbsoluteNumber: cloneIntPtr(e.AbsoluteNumber),
		Numbering:      convertMap(e.Numbering, NumberFromProvider),
		AirDate:        e.AirDate,
		Runtime:        cloneIntPtr(e.Runtime),
		StillURL:       e.StillURL,
	}
}

// ToProvider converts the wire episode back to provider.EpisodioExterno.
func (e Episode) ToProvider() provider.EpisodioExterno {
	return provider.EpisodioExterno{
		SourceID:       e.SourceID,
		ExternalIDs:    cloneStringMap(e.ExternalIDs),
		Title:          cloneStringMap(e.Title),
		Overview:       cloneStringMap(e.Overview),
		AbsoluteNumber: cloneIntPtr(e.AbsoluteNumber),
		Numbering:      convertMap(e.Numbering, Number.ToProvider),
		AirDate:        e.AirDate,
		Runtime:        cloneIntPtr(e.Runtime),
		StillURL:       e.StillURL,
	}
}

// SeasonFromProvider converts a provider.TemporadaExterna to its wire form.
func SeasonFromProvider(s provider.TemporadaExterna) Season {
	return Season{
		Ordering:     s.Ordering,
		SeasonNumber: s.SeasonNumber,
		Name:         cloneStringMap(s.Name),
		Year:         s.Year,
		PosterURL:    s.PosterURL,
		Episodes:     convertSlice(s.Episodios, EpisodeFromProvider),
	}
}

// ToProvider converts the wire season back to provider.TemporadaExterna.
func (s Season) ToProvider() provider.TemporadaExterna {
	return provider.TemporadaExterna{
		Ordering:     s.Ordering,
		SeasonNumber: s.SeasonNumber,
		Name:         cloneStringMap(s.Name),
		Year:         s.Year,
		PosterURL:    s.PosterURL,
		Episodios:    convertSlice(s.Episodes, Episode.ToProvider),
	}
}

// SeriesTreeFromProvider converts a provider.SerieArvore to its wire form.
func SeriesTreeFromProvider(t provider.SerieArvore) SeriesTree {
	return SeriesTree{
		DefaultSeasonType: t.DefaultSeasonType,
		SeasonTypes:       cloneStrings(t.SeasonTypes),
		Seasons:           convertSlice(t.Temporadas, SeasonFromProvider),
		Groups:            convertSlice(t.Groups, EpisodeGroupFromProvider),
	}
}

// ToProvider converts the wire tree back to provider.SerieArvore.
func (t SeriesTree) ToProvider() provider.SerieArvore {
	return provider.SerieArvore{
		DefaultSeasonType: t.DefaultSeasonType,
		SeasonTypes:       cloneStrings(t.SeasonTypes),
		Temporadas:        convertSlice(t.Seasons, Season.ToProvider),
		Groups:            convertSlice(t.Groups, EpisodeGroup.ToProvider),
	}
}

// ExternalIDs mirrors provider.ExternalIDs: the external ids an item carries.
type ExternalIDs struct {
	Tmdb  string `json:"tmdb,omitempty"`
	Imdb  string `json:"imdb,omitempty"`
	Tvdb  string `json:"tvdb,omitempty"`
	Mbid  string `json:"mbid,omitempty"`
	Imvdb string `json:"imvdb,omitempty"`
}

// ExternalIDsFromProvider converts provider.ExternalIDs to its wire form.
func ExternalIDsFromProvider(ids provider.ExternalIDs) ExternalIDs {
	return ExternalIDs{
		Tmdb:  ids.Tmdb,
		Imdb:  ids.Imdb,
		Tvdb:  ids.Tvdb,
		Mbid:  ids.Mbid,
		Imvdb: ids.Imvdb,
	}
}

// ToProvider converts the wire external ids back to provider.ExternalIDs.
func (ids ExternalIDs) ToProvider() provider.ExternalIDs {
	return provider.ExternalIDs{
		Tmdb:  ids.Tmdb,
		Imdb:  ids.Imdb,
		Tvdb:  ids.Tvdb,
		Mbid:  ids.Mbid,
		Imvdb: ids.Imvdb,
	}
}

// Artwork mirrors provider.Arte: one art item in a provider inventory.
type Artwork struct {
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Lang     string `json:"lang"`
	Likes    int    `json:"likes"`
	DiscType string `json:"disc_type"`
	Disc     int    `json:"disc"`
	Season   string `json:"season"`
}

// ArtworkFromProvider converts a provider.Arte to its wire form.
func ArtworkFromProvider(a provider.Arte) Artwork {
	return Artwork{
		Kind:     a.Kind,
		URL:      a.URL,
		Lang:     a.Lang,
		Likes:    a.Likes,
		DiscType: a.DiscType,
		Disc:     a.Disc,
		Season:   a.Season,
	}
}

// ToProvider converts the wire artwork back to provider.Arte.
func (a Artwork) ToProvider() provider.Arte {
	return provider.Arte{
		Kind:     a.Kind,
		URL:      a.URL,
		Lang:     a.Lang,
		Likes:    a.Likes,
		DiscType: a.DiscType,
		Disc:     a.Disc,
		Season:   a.Season,
	}
}

// ArtworksFromProvider converts a slice of provider arts to wire form.
func ArtworksFromProvider(in []provider.Arte) []Artwork {
	return convertSlice(in, ArtworkFromProvider)
}

// ArtworksToProvider converts a slice of wire artworks to provider form.
func ArtworksToProvider(in []Artwork) []provider.Arte {
	return convertSlice(in, Artwork.ToProvider)
}
