package server

import (
	"context"
	"net/http"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
)

// libraryTypeLister is the optional capability of the plugin manager that
// exposes the library types declared by running plugins. The pluginapi.Manager
// contract stays unchanged so fakes and management-only implementations do not
// need to carry the type registry.
type libraryTypeLister interface {
	LibraryTypes(ctx context.Context) []librarytype.Descriptor
}

// libraryTypeListDTO is the response of GET /api/v1/library/types.
type libraryTypeListDTO struct {
	Items []librarytype.Descriptor `json:"items"`
}

// listLibraryTypes handles GET /api/v1/library/types: the core library types
// (movie, tv) plus the types declared by enabled plugin hosts. Plugin
// descriptors override a core entry with the same Type, and duplicates are
// dropped so the registration UI never shows the same type twice.
func (s *Server) listLibraryTypes(w http.ResponseWriter, r *http.Request) {
	byType := make(map[string]librarytype.Descriptor)
	order := make([]string, 0)
	for _, descriptor := range librarytype.Builtins() {
		byType[descriptor.Type] = descriptor
		order = append(order, descriptor.Type)
	}
	if lister, ok := s.plugins.(libraryTypeLister); ok {
		for _, descriptor := range lister.LibraryTypes(r.Context()) {
			if descriptor.Type == "" {
				continue
			}
			if _, isBuiltin := byType[descriptor.Type]; isBuiltin {
				// A plugin never replaces a core library type.
				continue
			}
			if _, exists := byType[descriptor.Type]; exists {
				continue
			}
			order = append(order, descriptor.Type)
			byType[descriptor.Type] = descriptor
		}
	}
	items := make([]librarytype.Descriptor, 0, len(order))
	for _, typeName := range order {
		items = append(items, byType[typeName])
	}
	writeJSON(w, http.StatusOK, libraryTypeListDTO{Items: items})
}
