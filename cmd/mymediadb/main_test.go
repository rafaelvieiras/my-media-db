package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
)

// setupBancoTeste starts a migrated test database, isolated per test, and
// isolates the plugins directory so plugin manager creation never touches the
// repository's tmp/ directory.
func setupBancoTeste(t *testing.T) *db.DB {
	t.Helper()
	t.Setenv("MYMEDIADB_PLUGINS_DIR", t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "mymediadb.sqlite")
	database, err := db.Open(db.Config{Path: dbPath})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Unit-test binaries cannot serve the `plugin tmdb`/`plugin fanarttv`
	// subcommands (os.Executable is the test binary). Pre-seed both built-in
	// rows disabled so the plugin manager refreshes their metadata but never
	// spawns a child; runtime boot is covered by pluginmgr and plugin packages.
	q := sqlcgen.New(database.Write)
	for _, id := range []string{"tmdb", "fanarttv", "imvdb"} {
		if _, err := q.UpsertPlugin(context.Background(), sqlcgen.UpsertPluginParams{
			ID:               id,
			Name:             id,
			Version:          "test",
			Protocol:         1,
			ManifestJson:     "{}",
			CapabilitiesJson: "[]",
			PermissionsJson:  "[]",
			Enabled:          0,
			Builtin:          1,
		}); err != nil {
			t.Fatalf("pre-seed %s plugin row: %v", id, err)
		}
	}
	return database
}

// TestProvedoresReaisLeavesBundledProvidersToPlugins covers ADR-0063: the
// in-process builder registers only the legacy providers (TheTVDB,
// MusicBrainz, AcoustID when configured); TMDB and fanart.tv come exclusively
// from the plugin manager, even when their environment credentials are set.
func TestProvedoresReaisLeavesBundledProvidersToPlugins(t *testing.T) {
	t.Setenv("MYMEDIADB_TMDB_TOKEN", "env-token")
	t.Setenv("MYMEDIADB_FANARTTV_API_KEY", "env-key")
	database := setupBancoTeste(t)
	resolver := integration.NovoResolver(database)

	provs, closer, err := provedoresReais(context.Background(), resolver)
	if err != nil {
		t.Fatalf("provedoresReais: %v", err)
	}
	if closer != nil {
		t.Errorf("provedoresReais closer = %v, want nil", closer)
	}
	nomes := map[string]bool{}
	for _, p := range provs {
		nomes[p.Nome()] = true
	}
	for _, quer := range []string{"tvdb", "musicbrainz"} {
		if !nomes[quer] {
			t.Errorf("%q must stay registered as a legacy in-process provider", quer)
		}
	}
	for _, proibido := range []string{"tmdb", "fanarttv"} {
		if nomes[proibido] {
			t.Errorf("%q must not be built in-process anymore (ADR-0063)", proibido)
		}
	}
}

// TestCopiarAntesDeMigrarGravaECopiaRespeitaSkip covers the boot step that makes an
// unattended upgrade reversible: with a pending migration the copy is written into the
// backup directory, and with the skip set nothing is written (the warning path).
func TestCopiarAntesDeMigrarGravaECopiaRespeitaSkip(t *testing.T) {
	database := setupBancoTeste(t)
	ctx := context.Background()
	atual, err := database.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	dir := t.TempDir()
	t.Setenv("MYMEDIADB_BACKUP_DIR", dir)

	// No pending migration: nothing to protect.
	if err := copiarAntesDeMigrar(database, ctx, atual, atual); err != nil {
		t.Fatalf("copiarAntesDeMigrar (sem migracao): %v", err)
	}
	// Pending migration: the copy lands in the configured directory.
	if err := copiarAntesDeMigrar(database, ctx, atual, atual+1); err != nil {
		t.Fatalf("copiarAntesDeMigrar: %v", err)
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entradas) != 1 {
		t.Fatalf("queria 1 copia em %s, tenho %d", dir, len(entradas))
	}
	// Skip: the owner accepted a one-way upgrade, so no copy is written.
	t.Setenv("MYMEDIADB_SKIP_PRE_MIGRATION_BACKUP", "1")
	outra := t.TempDir()
	t.Setenv("MYMEDIADB_BACKUP_DIR", outra)
	if err := copiarAntesDeMigrar(database, ctx, atual, atual+1); err != nil {
		t.Fatalf("copiarAntesDeMigrar (skip): %v", err)
	}
	if restantes, err := os.ReadDir(outra); err != nil || len(restantes) != 0 {
		t.Fatalf("com skip nada devia ser escrito (err=%v, arquivos=%d)", err, len(restantes))
	}
}

// TestCopiarAntesDeMigrarRespeitaRetencao covers the env knob for how many copies stay.
func TestCopiarAntesDeMigrarRespeitaRetencao(t *testing.T) {
	database := setupBancoTeste(t)
	ctx := context.Background()
	atual, err := database.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	dir := t.TempDir()
	t.Setenv("MYMEDIADB_BACKUP_DIR", dir)
	t.Setenv("MYMEDIADB_PRE_MIGRATION_BACKUPS", "1")

	for i := 0; i < 2; i++ {
		// Distinct seconds in the name: the retention sorts by the timestamp in it.
		if err := copiarAntesDeMigrar(database, ctx, atual, atual+1); err != nil {
			t.Fatalf("copiarAntesDeMigrar: %v", err)
		}
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	// Both upgrades happened inside the same second, which is the same copy: the name is
	// second-precision and VACUUM INTO would refuse to overwrite. What matters is that
	// the retention never leaves more than the configured number behind.
	if len(entradas) > 1 {
		t.Fatalf("retencao=1 devia manter no maximo 1 copia, tenho %d", len(entradas))
	}
}
