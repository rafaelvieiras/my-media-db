// Package librarytype defines the plugin SPI for LIBRARY TYPES: a plugin can
// declare a new kind of library (a top-level entity type plus how the host
// classifies its files) without the core scanner knowing the type by name.
//
// The host keeps ownership of filesystem walking, hashing, ffprobe, database
// writes, the queue, assets and the UI. A type plugin only describes the type
// and turns local file facts into grouping/identity candidates (ADR-0065).
package librarytype

import "context"

// Descriptor is the public description of a library type. Type is the value
// accepted as library_source.type (and for plugin types also the content_type
// used by the scanner); EntityType is the entity.type created for the works of
// this library. Namespace is the extension_data namespace owned by the plugin.
type Descriptor struct {
	Type        string            `json:"type"`
	ContentType string            `json:"content_type"`
	EntityType  string            `json:"entity_type"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Namespace   string            `json:"namespace"`
	Labels      map[string]string `json:"labels,omitempty"`
	Extensions  []string          `json:"extensions,omitempty"`
}

// FileFact is one local file handed to a type plugin for classification. The
// host computed these facts already; the plugin never touches the filesystem
// or the database. SiblingCount is the total number of media files in the
// whole directory; Siblings lists their base names (without extension) only
// when the directory is small enough (the host omits the list for huge flat
// directories to keep the RPC payload bounded).
type FileFact struct {
	Path         string            `json:"path"`
	Name         string            `json:"name"`
	Dir          string            `json:"dir,omitempty"`
	SiblingCount int               `json:"sibling_count,omitempty"`
	Siblings     []string          `json:"siblings,omitempty"`
	Size         int64             `json:"size,omitempty"`
	DurationMS   int64             `json:"duration_ms,omitempty"`
	Tags         map[string]string `json:"tags,omitempty"`
}

// ClassifyResult is the plugin's pure classification of one FileFact. Path
// echoes the input FileFact.Path. GroupKey groups versions of the same work
// (an empty GroupKey means the file is its own work). Confidence uses the same
// 0-100 scale as the scanner (100 embedded external id, 70 title+year/artist,
// 40 title only, 0 unidentified); learning which local signals deserve which
// score is the plugin's job. ExternalIDs seeds external_ids_json (the
// deterministic identity path); Extra is optional type-specific metadata copied
// into the entity extension_data namespace.
type ClassifyResult struct {
	Path        string            `json:"path"`
	GroupKey    string            `json:"group_key,omitempty"`
	Title       string            `json:"title,omitempty"`
	Artist      string            `json:"artist,omitempty"`
	Album       string            `json:"album,omitempty"`
	Year        string            `json:"year,omitempty"`
	Confidence  float64           `json:"confidence,omitempty"`
	ExternalIDs map[string]string `json:"external_ids,omitempty"`
	Extra       map[string]any    `json:"extra,omitempty"`
}

// Provider is the host-side view of a type plugin. Describe is called once
// when the registry is built; Classify is called in batches by the scanner.
type Provider interface {
	Describe(ctx context.Context) (Descriptor, error)
	Classify(ctx context.Context, files []FileFact) ([]ClassifyResult, error)
}

// Builtins returns the descriptors of the library types implemented by the
// core. They are returned alongside plugin types by GET /api/v1/library/types
// so clients do not hardcode the list.
func Builtins() []Descriptor {
	return []Descriptor{
		{
			Type:        "movie",
			ContentType: "movie",
			EntityType:  "movie",
			Name:        "Movies",
			Description: "Movie library",
			Namespace:   "core.movie@1",
			Labels:      map[string]string{"en": "Movies", "pt-BR": "Filmes", "es": "Películas"},
		},
		{
			Type:        "tv",
			ContentType: "series",
			EntityType:  "tv",
			Name:        "Series",
			Description: "TV series library",
			Namespace:   "core.series@1",
			Labels:      map[string]string{"en": "Series", "pt-BR": "Séries", "es": "Series"},
		},
	}
}

// Binding pairs a type descriptor with the provider that answers its RPCs. The
// server uses it to register the type in the library service and to configure
// the scanner.
type Binding struct {
	Descriptor Descriptor
	Provider   Provider
}
