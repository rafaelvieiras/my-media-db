package scanner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/library"
	"github.com/rafaelvieiras/my-media-db/internal/provider/imvdbplugin"
)

func TestScanPluginLibraryTypeBothLayouts(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	// Folder-per-clip with two versions of the same work.
	escrever(t, filepath.Join(root, "ABBA - Mamma Mia (1975)", "ABBA - Mamma Mia (1975) - 1080p.mkv"))
	escrever(t, filepath.Join(root, "ABBA - Mamma Mia (1975)", "ABBA - Mamma Mia (1975) - 720p.mp4"))
	// Loose files: one clips with embedded id, one distinct clip.
	escrever(t, filepath.Join(root, "Queen - Bohemian Rhapsody (1975) [imvdb-42].mp4"))
	escrever(t, filepath.Join(root, "Other - Song (1999).mkv"))

	svc := library.New(d)
	svc.RegisterType("music_video")
	src, err := svc.Criar(context.Background(), root, "music_video", "music_video", nil, nil)
	if err != nil {
		t.Fatalf("Criar music_video: %v", err)
	}
	src, err = svc.Obter(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("Obter source: %v", err)
	}

	h := imvdbplugin.NewHandler(nil)
	desc, err := h.Describe(context.Background())
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	m := managerFake(t, d)
	m.ConfigurarTipoDeBiblioteca(desc, h)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scanSync: %v", err)
	}

	if got := contar(t, d, `SELECT COUNT(*) FROM entity WHERE type = 'music_video'`); got != 3 {
		t.Fatalf("music_video entities = %d, want 3", got)
	}
	if got := contar(t, d, `SELECT COUNT(*) FROM media_file WHERE entity_id IN (SELECT id FROM entity WHERE type = 'music_video')`); got != 4 {
		t.Fatalf("media_file rows = %d, want 4", got)
	}
	if got := contar(t, d, `SELECT COUNT(*) FROM entity WHERE type = 'music_video' AND status = 'draft'`); got != 3 {
		t.Fatalf("draft entities = %d, want 3", got)
	}
	var ext string
	if err := d.Read.QueryRowContext(context.Background(), `SELECT extension_data_json FROM entity WHERE title = 'Mamma Mia'`).Scan(&ext); err != nil {
		t.Fatalf("read Mamma Mia extension_data: %v", err)
	}
	if !strings.Contains(ext, `"group_key":"ABBA - Mamma Mia (1975)"`) || !strings.Contains(ext, `"artist":"ABBA"`) {
		t.Errorf("extension_data = %s", ext)
	}
	if got := contar(t, d, `SELECT COUNT(*) FROM entity WHERE title = 'Bohemian Rhapsody' AND external_ids_json LIKE '%"imvdb":"42"%'`); got != 1 {
		t.Errorf("embedded imvdb id entity count = %d, want 1", got)
	}

	// Re-scanning the same files must be idempotent (the group_key lookup finds
	// the existing entities and no duplicate is created).
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("rescan: %v", err)
	}
	if got := contar(t, d, `SELECT COUNT(*) FROM entity WHERE type = 'music_video'`); got != 3 {
		t.Errorf("entities after rescan = %d, want 3", got)
	}
	if got := contar(t, d, `SELECT COUNT(*) FROM media_file WHERE entity_id IN (SELECT id FROM entity WHERE type = 'music_video')`); got != 4 {
		t.Errorf("media_file after rescan = %d, want 4", got)
	}
}

func TestScanPluginLibraryTypeRejectsUnknownContentType(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "x.mp4"))
	svc := library.New(d)
	svc.RegisterType("music_video")
	src, err := svc.Criar(context.Background(), root, "music_video", "music_video", nil, nil)
	if err != nil {
		t.Fatalf("Criar: %v", err)
	}
	m := managerFake(t, d)
	if err := scanSync(t, m, src); err == nil {
		t.Fatal("scan without a registered type plugin should fail")
	}
}

func TestPluginExternalIDsOnlyOwnSource(t *testing.T) {
	got := pluginExternalIDs("plugin.imvdb@1", map[string]string{"imvdb": "123", "tmdb": "603"})
	if got != `{"imvdb":"123"}` {
		t.Fatalf("pluginExternalIDs = %s, want only own source", got)
	}
	if got := pluginExternalIDs("plugin.imvdb@1", map[string]string{"tmdb": "603"}); got != "" {
		t.Fatalf("foreign-only ids = %q, want empty", got)
	}
}
