package scanner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
)

// PluginLibraryType pairs a descriptor declared by a library_type plugin with
// the provider object that answers its classify RPC.
type PluginLibraryType struct {
	Descriptor librarytype.Descriptor
	Provider   librarytype.Provider
}

// TipoImportador is the post-commit auto-match hook for plugin library types.
// Implemented by *Server and reusing the generic auto-match flow.
type TipoImportador interface {
	TentarAutoMatchTipo(ctx context.Context, entityID string) (bool, error)
}

type pluginTypeBinding struct {
	descriptor librarytype.Descriptor
	provider   librarytype.Provider
}

// maxPluginSiblings bounds the sibling list sent per file. Huge flat
// directories keep SiblingCount but omit the list, so one batch cannot send
// megabytes and the plugin cannot become O(N^2) in the directory size.
const maxPluginSiblings = 64

func isBuiltinContentType(contentType string) bool {
	switch contentType {
	case "", "movie", "series", "music":
		return true
	default:
		return false
	}
}

func (m *Manager) pluginTypeFor(contentType string) (pluginTypeBinding, bool) {
	m.pluginTypesMu.RLock()
	defer m.pluginTypesMu.RUnlock()
	binding, ok := m.pluginTypes[contentType]
	return binding, ok
}

func pluginExtensions(descriptor librarytype.Descriptor) map[string]bool {
	if len(descriptor.Extensions) == 0 {
		return nil
	}
	out := make(map[string]bool, len(descriptor.Extensions))
	for _, ext := range descriptor.Extensions {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		out[ext] = true
	}
	return out
}

func (r *scanRun) factsPluginType(filePath string, binding pluginTypeBinding) fileFacts {
	dir := filepath.Dir(filePath)
	base := semExtensao(filepath.Base(filePath))
	return fileFacts{
		path:             filePath,
		folderDir:        dir,
		rawNome:          base,
		poster:           descobrirPoster(dir, base),
		isPluginType:     true,
		pluginNamespace:  binding.descriptor.Namespace,
		pluginEntityType: binding.descriptor.EntityType,
	}
}

// classifyPluginBatch asks the active type plugin once for a whole write batch
// and attaches its classification to the file facts. It returns an error only
// when the plugin call itself failed; missing items fall back to a local draft
// classification so no file is dropped.
func (r *scanRun) classifyPluginBatch(ctx context.Context, fatos []fileFacts) error {
	if len(fatos) == 0 {
		return nil
	}
	hasPlugin := false
	for i := range fatos {
		if fatos[i].isPluginType {
			hasPlugin = true
			break
		}
	}
	if !hasPlugin {
		return nil
	}
	binding, ok := r.m.pluginTypeFor(r.source.ContentType)
	if !ok {
		return fmt.Errorf("scanner: no library type plugin for content_type %q", r.source.ContentType)
	}
	request := make([]librarytype.FileFact, 0, len(fatos))
	rels := make([]string, 0, len(fatos))
	for i := range fatos {
		rel, err := filepath.Rel(r.source.Path, fatos[i].path)
		if err != nil {
			rel = fatos[i].path
		}
		rel = filepath.ToSlash(rel)
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		rels = append(rels, rel)
		siblings := r.siblings[filepath.Dir(fatos[i].path)]
		siblingCount := len(siblings)
		if len(siblings) > maxPluginSiblings {
			siblings = nil
		}
		request = append(request, librarytype.FileFact{
			Path:         rel,
			Name:         fatos[i].rawNome,
			Dir:          dir,
			SiblingCount: siblingCount,
			Siblings:     siblings,
			Size:         fatos[i].size,
		})
	}
	results, err := binding.provider.Classify(ctx, request)
	if err != nil {
		// The classify RPC failed as a whole (timeout/plugin crash): degrade to
		// a local draft classification per file instead of dropping the batch.
		log.Printf("scanner: library type plugin classify failed (degrading to drafts): %v", err)
		results = nil
	}
	byPath := make(map[string]librarytype.ClassifyResult, len(results))
	for _, result := range results {
		byPath[result.Path] = result
	}
	for i := range fatos {
		if !fatos[i].isPluginType {
			continue
		}
		result, ok := byPath[rels[i]]
		if !ok {
			result = librarytype.ClassifyResult{
				Path:     rels[i],
				GroupKey: rels[i],
				Title:    fatos[i].rawNome,
			}
		}
		if result.GroupKey == "" {
			result.GroupKey = rels[i]
		}
		if result.Title == "" {
			result.Title = fatos[i].rawNome
		}
		fatos[i].pluginResult = result
		fatos[i].pluginConfidence = result.Confidence
		fatos[i].folderKey = result.GroupKey
	}
	return nil
}

func (r *scanRun) gravarArquivoPlugin(ctx context.Context, q *sqlcgen.Queries, f fileFacts) error {
	if f.hash != "" {
		if existente, err := q.ObterMediaFilePorContentHash(ctx, nsOpt(f.hash)); err == nil {
			if err := r.reencontrar(ctx, q, existente, f); err != nil {
				return err
			}
			r.cache[f.folderKey] = existente.EntityID
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if porPath, err := q.ObterMediaFilePorPath(ctx, f.path); err == nil {
		if _, err := q.AtualizarMediaFileConteudoMudou(ctx, sqlcgen.AtualizarMediaFileConteudoMudouParams{
			ContentHash:     nsOpt(f.hash),
			Size:            niInt(f.size),
			Mtime:           nsOpt(f.mtime),
			VersionLabel:    nsOpt(pluginVersion(f)),
			MatchConfidence: nfFloat(f.pluginConfidence),
			MediainfoJson:   nsBytes(f.mediainfo),
			LastSeen:        nsOpt(r.scanTS),
			LibrarySourceID: nsOpt(r.source.ID),
			ID:              porPath.ID,
		}); err != nil {
			return err
		}
		r.cache[f.folderKey] = porPath.EntityID
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	entityID, criada, err := r.resolverPluginEntity(ctx, q, f)
	if err != nil {
		return err
	}
	_, err = q.CriarMediaFile(ctx, sqlcgen.CriarMediaFileParams{
		ID:              r.m.novoID(),
		EntityID:        entityID,
		Path:            f.path,
		ContentHash:     nsOpt(f.hash),
		Size:            niInt(f.size),
		Mtime:           nsOpt(f.mtime),
		VersionLabel:    nsOpt(pluginVersion(f)),
		MatchConfidence: nfFloat(f.pluginConfidence),
		MediainfoJson:   nsBytes(f.mediainfo),
		State:           "present",
		LastSeen:        nsOpt(r.scanTS),
		LibrarySourceID: nsOpt(r.source.ID),
	})
	if err != nil {
		return err
	}
	if criada {
		r.registrarNovo(entidadeNova{id: entityID, tipo: f.pluginEntityType, conf: f.pluginConfidence})
	}
	return nil
}

func pluginVersion(f fileFacts) string {
	if v, ok := f.pluginResult.Extra["version"].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func (r *scanRun) resolverPluginEntity(ctx context.Context, q *sqlcgen.Queries, f fileFacts) (string, bool, error) {
	if id, ok := r.cache[f.folderKey]; ok {
		return id, false, nil
	}
	if f.pluginNamespace != "" && f.folderKey != "" {
		existing, err := q.ObterEntityPorExtensionData(ctx, sqlcgen.ObterEntityPorExtensionDataParams{
			Type:      f.pluginEntityType,
			JsonPath:  jsonGroupKeyPath(f.pluginNamespace),
			JsonValue: nsOpt(f.folderKey),
		})
		if err == nil {
			r.cache[f.folderKey] = existing.ID
			return existing.ID, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", false, err
		}
	}

	id := r.m.novoID()
	title := strings.TrimSpace(f.pluginResult.Title)
	if title == "" {
		title = f.rawNome
	}
	releaseDate := pluginReleaseDate(f.pluginResult.Year)
	extIDs := pluginExternalIDs(f.pluginNamespace, f.pluginResult.ExternalIDs)
	extData, err := pluginExtensionDataJSON(f.pluginNamespace, f.pluginResult, f.folderKey)
	if err != nil {
		return "", false, err
	}
	if _, err := q.CriarEntity(ctx, sqlcgen.CriarEntityParams{
		ID:                id,
		Type:              f.pluginEntityType,
		Title:             title,
		ReleaseDate:       releaseDate,
		ExternalIdsJson:   nsOpt(extIDs),
		ExtensionDataJson: nsOpt(extData),
	}); err != nil {
		return "", false, err
	}
	// Plugin-typed works start as drafts: the auto-match/enrich step promotes
	// them when IMVDb (or another provider) confirms the identity.
	if _, err := q.AtualizarEntity(ctx, sqlcgen.AtualizarEntityParams{
		ID:                id,
		Type:              f.pluginEntityType,
		Title:             title,
		ReleaseDate:       releaseDate,
		Status:            "draft",
		ExternalIdsJson:   nsOpt(extIDs),
		ExtensionDataJson: nsOpt(extData),
	}); err != nil {
		return "", false, err
	}
	r.cache[f.folderKey] = id
	if f.poster != "" {
		if _, err := q.CriarAsset(ctx, sqlcgen.CriarAssetParams{
			ID:        r.m.novoID(),
			EntityID:  id,
			Kind:      "poster",
			Origin:    "local",
			PathOrUri: f.poster,
		}); err != nil {
			return "", false, err
		}
	}
	return id, true, nil
}

// pluginExternalIDs keeps only the declaring plugin's own source key. A
// library_type plugin must not be able to inject another provider's identity
// (for example tmdb) into external_ids_json and its generated columns.
func pluginExternalIDs(namespace string, ids map[string]string) string {
	owner := pluginNamespaceOwner(namespace)
	if owner == "" || len(ids) == 0 {
		return ""
	}
	value := strings.TrimSpace(ids[owner])
	if value == "" {
		return ""
	}
	raw, err := json.Marshal(map[string]string{owner: value})
	if err != nil {
		return ""
	}
	return string(raw)
}

func pluginNamespaceOwner(namespace string) string {
	ns := strings.TrimSpace(namespace)
	ns = strings.TrimPrefix(ns, "plugin.")
	if i := strings.Index(ns, "@"); i >= 0 {
		ns = ns[:i]
	}
	if i := strings.Index(ns, "."); i >= 0 {
		ns = ns[:i]
	}
	return ns
}

func jsonGroupKeyPath(namespace string) string {
	escaped := strings.ReplaceAll(namespace, `"`, `\"`)
	return fmt.Sprintf(`$."%s"."group_key"`, escaped)
}

func pluginReleaseDate(year string) sql.NullString {
	year = strings.TrimSpace(year)
	if len(year) != 4 {
		return sql.NullString{}
	}
	if _, err := strconv.Atoi(year); err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: year + "-01-01", Valid: true}
}

func pluginExtensionDataJSON(namespace string, result librarytype.ClassifyResult, groupKey string) (string, error) {
	ns := map[string]any{}
	if groupKey != "" {
		ns["group_key"] = groupKey
	}
	if result.Artist != "" {
		ns["artist"] = result.Artist
	}
	if result.Album != "" {
		ns["album"] = result.Album
	}
	if result.Year != "" {
		ns["year"] = result.Year
	}
	for k, v := range result.Extra {
		if k == "" || k == "group_key" || k == "artist" || k == "album" || k == "year" {
			continue
		}
		ns[k] = v
	}
	if namespace == "" {
		namespace = "plugin.unknown@1"
	}
	raw, err := json.Marshal(map[string]any{namespace: ns})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (r *scanRun) dispararAutoMatchTipo(ctx context.Context, entityID string) bool {
	if r.m.pluginMatcher == nil {
		return false
	}
	matched, err := r.m.pluginMatcher.TentarAutoMatchTipo(ctx, entityID)
	if err != nil {
		log.Printf("scanner: auto-match do tipo de plugin para %q falhou (%v) -- entity permanece em revisão", entityID, err)
		return false
	}
	return matched
}
