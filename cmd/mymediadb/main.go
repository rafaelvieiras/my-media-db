// Command mymediadb: entrypoint of the single HTTP server that serves the API and
// the SPA embedded in the same origin. It reads the port from env/flag, starts the
// server and performs a graceful shutdown on SIGINT/SIGTERM.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/fingerprint"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/job/backup"
	"github.com/rafaelvieiras/my-media-db/internal/pluginmgr"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/acoustid"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fake"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fanarttv"
	"github.com/rafaelvieiras/my-media-db/internal/provider/musicbrainz"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdbplugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tvdb"
	"github.com/rafaelvieiras/my-media-db/internal/server"
	"github.com/rafaelvieiras/my-media-db/internal/ytdlp"
)

// defaultDBPath is the default database path in development: inside tmp/,
// ignored by git. In production, set MYMEDIADB_DB_PATH.
const defaultDBPath = "tmp/mymediadb.sqlite"

// version is the binary version. Defaults to "dev"; overridden at build time
// with -ldflags "-X main.version=<v>".
var version = "dev"

// shutdownTimeout caps how long the server waits to drain in-flight connections
// during shutdown.
const shutdownTimeout = 10 * time.Second

// workerShutdownTimeout bounds how long the cleanup waits for the queue and
// scheduler workers to stop before logging a warning and continuing, so an
// in-app restart can never hang forever on a stuck worker.
const workerShutdownTimeout = 5 * time.Second

// migrateTimeout caps how long the migrations may take at boot.
const migrateTimeout = 30 * time.Second

func main() {
	subcommand, err := parseSubcommand(os.Args[1:])
	if err != nil {
		log.Fatalf("mymediadb: erro fatal: %v", err)
	}
	if subcommand == tmdbplugin.Name {
		// `mymediadb plugin tmdb`: serve the plugin over stdio. This branch
		// runs before the server boot: it reads no server env, opens no
		// database and binds no port.
		if err := tmdbplugin.Serve(context.Background(), tmdbplugin.ServeConfig{Version: version}); err != nil {
			log.Fatalf("mymediadb: plugin %s: %v", subcommand, err)
		}
		return
	}
	if err := run(); err != nil {
		log.Fatalf("mymediadb: erro fatal: %v", err)
	}
}

// parseSubcommand recognizes multi-call subcommands before the server boot.
// Today the only one is `plugin tmdb`. An empty result means "not a
// subcommand, boot the server".
func parseSubcommand(args []string) (string, error) {
	if len(args) == 0 || args[0] != "plugin" {
		return "", nil
	}
	if len(args) == 2 && args[1] == tmdbplugin.Name {
		return tmdbplugin.Name, nil
	}
	return "", fmt.Errorf("unknown plugin subcommand: %v (want: plugin %s)", args[1:], tmdbplugin.Name)
}

func run() error {
	for {
		restart, err := runOnce()
		if err != nil {
			return err
		}
		if !restart {
			return nil
		}
		log.Printf("mymediadb: restarting application in-process")
	}
}

// runOnce performs one complete boot: open/migrate the database, assemble the
// server and its plugin manager, start the queue, scheduler, watchers and HTTP
// listener and wait for a termination signal, an in-process restart request or
// a listener error. Every resource opened here is released by its defers before
// returning. The restart flag asks run to boot a fresh instance in the same
// process (ADR-0062).
func runOnce() (restart bool, err error) {
	addr := ":" + resolvePort()

	// Opens the database and applies the migrations BEFORE accepting traffic. A
	// failure to open or to migrate aborts the boot (fail-fast — ADR-0017).
	database, err := openAndMigrate()
	if err != nil {
		return false, err
	}
	defer func() {
		if cerr := database.Close(); cerr != nil {
			log.Printf("mymediadb: erro ao fechar o banco: %v", cerr)
		}
	}()

	// Unified execution queue for scan and jobs (ADR-0028, the final LAYER 3):
	// ONE single shared *execqueue.Manager, over the SAME *db.DB the other
	// managers already receive. Built BEFORE server.New
	// (server.WithExecQueue, below, needs it to wire the scanner) and BEFORE
	// srv.Jobs().ConfigurarFila (wires the job) -- both wirings (which register
	// the Runners through RegistrarRunner) must happen before `go
	// fila.Run(ctx)` starts processing items, further below, otherwise an item
	// that arrived too early would hit the "no runner registered" path
	// (execqueue already handles that without blocking the worker, but it is
	// wasteful and confuses the log).
	fila := execqueue.NewManager(database)

	opts, pluginCloser, err := opcoesServer(database)
	if err != nil {
		return false, err
	}
	// The plugin manager and any provider closer are closed on every exit path
	// after creation: a graceful signal shutdown (after the HTTP server
	// drains), an in-process restart, a ListenAndServe error or a later boot
	// failure. Close is idempotent.
	defer closeProviderCloser(pluginCloser)

	// Channel for POST /api/v1/system/restart to ask this boot loop to restart.
	// Buffered so the HTTP handler never blocks on the callback and repeated
	// requests coalesce into one pending restart.
	restartCh := make(chan struct{}, 1)
	opts = append(opts,
		server.WithExecQueue(fila),
		server.WithRestartRequest(newRestartTrigger(restartCh)),
		server.WithBootID(newBootID()),
	)
	srv := server.New(version, database, opts...)
	// srv.Jobs() is never nil here — database (above) is always non-nil when
	// the boot reaches this point, and opcoesServer always includes
	// WithJobHandlers (backup_vacuum), which builds the jobs Manager.
	srv.Jobs().ConfigurarFila(fila)

	handler, err := srv.Handler()
	if err != nil {
		return false, err
	}

	httpServer := &http.Server{
		Addr:    addr,
		Handler: handler,
	}

	// Termination signal (SIGINT/SIGTERM) — the SAME ctx stops the queue
	// worker (fila.Run, below), the jobs scheduler (RunScheduler) and the
	// HTTP shutdown. The derived cancel lets the restart path stop the same
	// workers without delivering a process signal.
	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	// Workers started for this boot; waited on before the database and plugin
	// resources are released so a restart never overlaps two instances.
	var workers sync.WaitGroup
	workers.Add(2)

	// Sequential worker of the unified queue (ADR-0028): consumes scan and job
	// in FIFO order, concurrency 1. It starts BEFORE the RunScheduler below
	// (which only ENQUEUES through job.Manager.Executar from this layer on --
	// the one that actually runs the Handler is this worker) -- both Runners
	// (scan and job) were already registered above (WithExecQueue /
	// ConfigurarFila), so there is no race between "worker starts processing"
	// and "runner is registered".
	go func() {
		defer workers.Done()
		fila.Run(ctx)
	}()

	// Embedded jobs scheduler: it fires BEFORE ListenAndServe, so the HTTP boot
	// does not delay the first tick. It exits on its own when ctx is canceled
	// (the same signal as the HTTP shutdown).
	go func() {
		defer workers.Done()
		srv.Jobs().RunScheduler(ctx)
	}()

	// Optional per-source filesystem watch: registers the fsnotify watcher of
	// each library_source with watch_enabled=1 BEFORE ListenAndServe (the same
	// spirit as RunScheduler above — it does not delay the HTTP boot;
	// best-effort, it never aborts because of ONE source).
	// FecharWatchers on the graceful shutdown, below.
	srv.IniciarWatchers(ctx)
	// Single cleanup registered after IniciarWatchers so it runs before the
	// plugin manager and database are released: close the filesystem watchers
	// first, then cancel the boot context and wait a bounded time for the queue
	// and scheduler workers. If the workers do not stop within the bound, return
	// an error so run() exits the process instead of booting a second instance
	// over a worker that is still running.
	defer func() {
		srv.FecharWatchers()
		cancel()
		if !waitGroupTimeout(&workers, workerShutdownTimeout) {
			log.Printf("mymediadb: error: background workers did not stop within %s; aborting boot loop", workerShutdownTimeout)
			err = fmt.Errorf("background workers did not stop within %s", workerShutdownTimeout)
			restart = false
		}
	}()

	// Channel to propagate a ListenAndServe error to the main flow.
	serverErr := make(chan error, 1)
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		log.Printf("mymediadb: iniciando (versão=%s) escutando em %s", version, addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	shutdown := func() error {
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancelShutdown()
		return httpServer.Shutdown(shutdownCtx)
	}

	event, err := awaitBootEvent(serverErr, restartCh, ctx.Done())
	if err != nil {
		return false, err
	}
	switch event {
	case bootEventServerStopped:
		return false, nil
	case bootEventRestart:
		if sigCtx.Err() != nil {
			// A termination signal raced with the restart request: the signal wins.
			stop()
			log.Printf("mymediadb: sinal recebido, encerrando (graceful shutdown, timeout=%s)", shutdownTimeout)
			if err := shutdown(); err != nil {
				return false, err
			}
			<-serverDone
			log.Printf("mymediadb: encerrado com sucesso")
			return false, nil
		}
		log.Printf("mymediadb: restart requested; shutting down for in-process restart (graceful shutdown, timeout=%s)", shutdownTimeout)
		cancel()
		if err := shutdown(); err != nil {
			return false, err
		}
		<-serverDone
		if sigCtx.Err() != nil {
			// A termination signal arrived during the restart shutdown: do not
			// boot another instance.
			stop()
			log.Printf("mymediadb: signal received during restart shutdown; exiting")
			return false, nil
		}
		log.Printf("mymediadb: shutdown complete; restarting application")
		return true, nil
	default: // bootEventSignal
		stop() // restores the default signal behavior
		log.Printf("mymediadb: sinal recebido, encerrando (graceful shutdown, timeout=%s)", shutdownTimeout)
		if err := shutdown(); err != nil {
			return false, err
		}
		<-serverDone
		log.Printf("mymediadb: encerrado com sucesso")
		return false, nil
	}
}

// waitGroupTimeout waits up to timeout for wg to reach zero. It reports true
// when every worker finished in time and false when the timeout expired, so
// shutdown can warn and continue without blocking forever.
func waitGroupTimeout(wg *sync.WaitGroup, timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// bootIDFallbackCounter keeps the fallback boot id unique within a process if
// crypto/rand ever fails.
var bootIDFallbackCounter atomic.Uint64

// newBootID returns a fresh identifier for one application boot: 16 random
// bytes as lowercase hex, with a time-and-counter fallback. It is passed to
// server.WithBootID so the UI can discard a pre-restart health response.
func newBootID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("boot-%d-%d", time.Now().UnixNano(), bootIDFallbackCounter.Add(1))
}

// bootEvent is the reason a boot loop iteration stopped waiting.
type bootEvent int

const (
	bootEventServerStopped bootEvent = iota
	bootEventRestart
	bootEventSignal
)

// awaitBootEvent is the testable select of runOnce: it waits for the HTTP
// listener error, an in-process restart request or the cancellation of the
// signal context.
func awaitBootEvent(serverErr <-chan error, restartCh <-chan struct{}, ctxDone <-chan struct{}) (bootEvent, error) {
	select {
	case err := <-serverErr:
		return bootEventServerStopped, err
	case <-restartCh:
		return bootEventRestart, nil
	case <-ctxDone:
		return bootEventSignal, nil
	}
}

// newRestartTrigger returns the non-blocking callback installed through
// server.WithRestartRequest: POST /api/v1/system/restart asks the boot loop to
// restart and never blocks on a slow or already-signaled consumer.
func newRestartTrigger(ch chan<- struct{}) func() {
	return func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// openAndMigrate opens the database at the configured path and applies the pending
// migrations. On success, it logs the schema version. An error aborts the boot.
//
// The order matters and is the whole point of an unattended host (a NAS upgrading the
// image on a schedule): read the plan, REFUSE a database newer than this binary, copy
// the database, and only then migrate. The copy is what makes an upgrade reversible.
func openAndMigrate() (*db.DB, error) {
	database, err := db.Open(db.Config{Path: resolveDBPath()})
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), migrateTimeout)
	defer cancel()

	atual, alvo, err := database.PlanoDeMigracao(ctx)
	if err != nil {
		_ = database.Close()
		return nil, err
	}
	// Downgrade: the owner rolled the image back after an automatic upgrade. Refusing to
	// start is the only safe answer -- code from before the migration does not know the
	// columns it would now read and write.
	if err := db.VerificarDowngrade(atual, alvo); err != nil {
		_ = database.Close()
		return nil, err
	}
	if err := copiarAntesDeMigrar(database, ctx, atual, alvo); err != nil {
		_ = database.Close()
		return nil, err
	}

	if err := database.Migrate(ctx); err != nil {
		_ = database.Close()
		return nil, err
	}
	if v, verr := database.SchemaVersion(ctx); verr == nil {
		log.Printf("mymediadb: banco aberto e migrado (schema=%d)", v)
	}
	return database, nil
}

// copiarAntesDeMigrar writes the pre-migration copy and logs where it went. Skipping is
// allowed through MYMEDIADB_SKIP_PRE_MIGRATION_BACKUP=1 (a disk with no room, or a
// throwaway instance), but it is LOUD: the migration is then irreversible.
func copiarAntesDeMigrar(database *db.DB, ctx context.Context, atual, alvo int64) error {
	if atual == 0 || atual >= alvo {
		return nil
	}
	if os.Getenv("MYMEDIADB_SKIP_PRE_MIGRATION_BACKUP") == "1" {
		log.Printf("mymediadb: AVISO banco sera migrado de %d para %d SEM copia de seguranca (MYMEDIADB_SKIP_PRE_MIGRATION_BACKUP=1)", atual, alvo)
		return nil
	}
	dir, err := resolveBackupDir()
	if err != nil {
		return err
	}
	manter := 0
	if v := os.Getenv("MYMEDIADB_PRE_MIGRATION_BACKUPS"); v != "" {
		if n, convErr := strconv.Atoi(v); convErr == nil {
			manter = n
		}
	}
	caminho, err := database.BackupAntesDeMigrar(ctx, dir, atual, alvo, manter)
	if err != nil {
		// No copy, no migration: an upgrade nobody is watching must be reversible.
		return err
	}
	if caminho != "" {
		log.Printf("mymediadb: copia do banco antes da migracao (%d -> %d) em %q", atual, alvo, caminho)
	}
	return nil
}

// opcoesServer assembles the server options: the plugin manager, the external
// search/enrich, the assets directory, the seed jobs backup_vacuum,
// saude_biblioteca and midias_faltantes + filesystem watch. It errors when the
// plugins directory, the plugin manager or the other data directories cannot
// be created.
func opcoesServer(database *db.DB) ([]server.Option, providerCloser, error) {
	return montarOpcoesServer(database, provedoresReais)
}

// montarOpcoesServer assembles the server options with an injectable provider
// builder (provedoresReais in production). It creates the plugin manager that
// owns plugin discovery, boot and provider instances (ADR-0062) and returns a
// combined closer for the manager and any builder-owned child so the caller
// owns the lifecycle. Any later failure closes both before returning.
func montarOpcoesServer(database *db.DB, provedores provedoresBuilder) ([]server.Option, providerCloser, error) {
	pluginsDir, err := resolvePluginsDir()
	if err != nil {
		return nil, nil, err
	}
	log.Printf("mymediadb: plugin directory at %q", pluginsDir)

	resolver := integration.NovoResolver(database)
	fakeMode := fakeProviderEnabled()
	mgr, err := pluginmgr.New(context.Background(), pluginmgr.Config{
		DB:               database,
		Dir:              pluginsDir,
		Version:          version,
		Resolver:         resolver,
		LegacyTMDBPlugin: tmdbPluginEnabled() && !fakeMode,
	})
	if err != nil {
		return nil, nil, err
	}

	search, err := buildSearchOptions(database, provedores, resolver)
	if err != nil {
		// The builder may have opened a child before failing: reap both it and
		// the manager, and return no closer (the caller has nothing to close).
		closeProviderCloser(search.closer)
		closeProviderCloser(mgr)
		return nil, nil, err
	}
	closers := &closerGroup{closers: []providerCloser{mgr, search.closer}}
	fail := func(err error) ([]server.Option, providerCloser, error) {
		closeProviderCloser(closers)
		return nil, nil, err
	}
	opts := make([]server.Option, 0, 16)
	opts = append(opts, server.WithPluginManager(mgr))

	// Plugin providers are the ONLY source of plugin-backed sources: the
	// built-in TMDB when enabled (replacing the in-process client in place) and
	// external enabled plugins in manager order (builtin first, external sorted).
	// Without a plugin-backed TMDB the in-process fallback built by
	// provedoresReais stays in place. Fake mode keeps its fake-only search
	// registry (E2E fixtures) without merging manager providers.
	merged := searchProvidersFor(search, mgr.Providers())
	if len(merged) > 0 {
		opts = append(opts, server.WithSearchProvider(merged...))
	} else if !search.fake {
		log.Printf("mymediadb: external search disabled (no provider)")
	}

	// Foundation of integrations configurable through the UI/database
	// (ADR-0023): registers the field schema of the remaining in-process
	// providers that take a credential in the Registry consumed by GET/PUT
	// /api/v1/integrations -- TheTVDB, fanart.tv and AcoustID. TMDB config now
	// lives in the Plugins page/API (ADR-0062), backed by integration_config
	// under the built-in tmdb plugin, so it is no longer listed here.
	opts = append(opts, server.WithIntegrations(
		tvdb.NovoDescriptorIntegracao(),
		fanarttv.NovoDescriptorIntegracao(),
		acoustid.NovoDescriptorIntegracao(),
	))

	// CODEC registry (ADR-0024): always populated, regardless of credential, it
	// only enables the capability of INTERPRETING an already cached payload
	// (never a live search), so that cataloged data survives the absence or
	// revocation of a key. It REUSES the instances already registered for
	// search, including a plugin-backed TMDB (wrapped by parseFallback) and
	// external plugin providers. OUTSIDE fake mode (E2E): there the search
	// registry (fake.New) already answers for "tmdb" on its own -- registering
	// the real tmdb codec here as well would make codecPara prioritize it over
	// the fake and break the parsing of the fixtures.
	if !search.fake {
		opts = append(opts, server.WithCodecRegistry(codecProviders(merged)...))
	}

	dir, err := resolveAssetsDir()
	if err != nil {
		return fail(err)
	}
	log.Printf("mymediadb: diretório de assets em %q", dir)
	opts = append(opts, server.WithAssetsDir(dir))

	backupDir, err := resolveBackupDir()
	if err != nil {
		return fail(err)
	}
	log.Printf("mymediadb: diretório de backups em %q (job backup_vacuum)", backupDir)
	opts = append(opts, server.WithJobHandlers(backup.New(database.Write, backupDir)))

	// Manager for the yt-dlp binary (ADR-0025): foundation for the trailer and
	// the theme music. Data directory following the same pattern as
	// resolveAssetsDir/resolveBackupDir; the admin's custom path (env
	// MYMEDIADB_YTDLP_PATH) is resolved HERE and passed in ready-made -- the
	// internal/ytdlp package never reads os.Getenv by itself (it stays
	// testable). The override through the database (app_settings, Integrations
	// UI) takes precedence and is synced afterwards, at Server boot
	// (montarServicos).
	ytdlpDir, err := resolveYtdlpDir()
	if err != nil {
		return fail(err)
	}
	log.Printf("mymediadb: diretório do yt-dlp em %q", ytdlpDir)
	opts = append(opts, server.WithYtdlp(ytdlp.Novo(ytdlpDir, os.Getenv("MYMEDIADB_YTDLP_PATH"))))

	// saude_biblioteca job: registered through a DEDICATED option (not
	// WithJobHandlers) because the Handler needs scanner.Manager and
	// library.Service, internal to the Server — see the comment on
	// WithLibraryHealthJob in internal/server/server.go.
	opts = append(opts, server.WithLibraryHealthJob())

	// midias_faltantes job + optional per-source filesystem watch: the same
	// reason for a DEDICATED option as saude_biblioteca above — both need
	// dependencies internal to the Server. The effective boot of the watch
	// (listing the sources with watch_enabled=1 and registering each one)
	// happens in srv.IniciarWatchers, called from run() after server.New (see
	// the comment there).
	opts = append(opts, server.WithMidiasFaltantesJob(), server.WithIdentidadesJob(), server.WithWatch())

	// trailer_tema_faltantes job (ADR-0026): the same reason for a DEDICATED
	// option -- the Handler needs the *Server itself as
	// EntityLister/TrailerTemaBaixador.
	opts = append(opts, server.WithTrailerTemaJob())

	return opts, closers, nil
}

// buildSearchOptions assembles the external-source providers. In normal mode the
// provider builder supplies the in-process providers (TMDB, TheTVDB, fanart.tv,
// MusicBrainz, AcoustID); plugin providers are merged later by montarOpcoesServer
// from the plugin manager (ADR-0062). The empty-provider case only protects a
// custom builder.
//
// MYMEDIADB_FAKE_PROVIDER=1 takes PRECEDENCE and injects the deterministic fixtures
// provider, EXCLUSIVELY: the binary runs the whole flow with no real source and no
// secret, for the E2E tests (Layer 2) and manual inspection. The images come from
// MYMEDIADB_FAKE_IMAGE_BASE (a fixtures server); empty => no poster.
func buildSearchOptions(database *db.DB, provedores provedoresBuilder, resolver *integration.Resolver) (searchOptions, error) {
	if fakeProviderEnabled() {
		log.Printf("mymediadb: PROVIDER FAKE de fixtures habilitado (E2E; sem fonte real)")
		// The music fake runs alongside the movie/series fake under
		// Nome()="musicbrainz" — the same fixed data source that
		// internal/e2e uses in Layer 1, now also reachable from the real
		// binary that Layer 2 (Playwright) drives.
		return searchOptions{
			providers: []provider.Provider{
				fake.New(os.Getenv("MYMEDIADB_FAKE_IMAGE_BASE")),
				fake.NewMusicbrainz(),
			},
			fake: true,
		}, nil
	}
	provs, pluginCloser, err := provedores(context.Background(), resolver)
	if err != nil {
		// The builder may have opened a child before failing: hand the closer
		// back so the caller reaps it.
		return searchOptions{closer: pluginCloser}, err
	}
	return searchOptions{providers: provs, closer: pluginCloser}, nil
}

// tmdbPluginEnabled reports whether the legacy bootstrap seed enables the bundled
// TMDB plugin when its row is first created (ADR-0062). Once the plugin row exists
// the database is authoritative; the plugin manager owns booting the plugin.
func tmdbPluginEnabled() bool {
	return os.Getenv("MYMEDIADB_TMDB_PLUGIN") == "1"
}

// fakeProviderEnabled reports whether the deterministic fixtures provider mode
// is active (MYMEDIADB_FAKE_PROVIDER=1).
func fakeProviderEnabled() bool {
	return os.Getenv("MYMEDIADB_FAKE_PROVIDER") == "1"
}

// providerCloser is the optional lifecycle handle returned alongside providers
// that own a child process; nil means there is nothing to close (the default
// in-process client).
type providerCloser interface {
	Close() error
}

// closerGroup combines the plugin manager closer and an optional provider
// builder closer so the caller closes both on every boot exit path. It is
// idempotent: the first Close closes every non-nil member and later calls
// return the same aggregated error.
type closerGroup struct {
	once    sync.Once
	closers []providerCloser
	err     error
}

func (g *closerGroup) Close() error {
	if g == nil {
		return nil
	}
	g.once.Do(func() {
		var errs []error
		for _, closer := range g.closers {
			if closer == nil {
				continue
			}
			if err := closer.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		g.err = errors.Join(errs...)
	})
	return g.err
}

// provedoresBuilder builds the in-process providers and returns the optional
// closer for any child process they own.
type provedoresBuilder func(context.Context, *integration.Resolver) ([]provider.Provider, providerCloser, error)

// searchOptions is the assembled external-source setup: the base providers, an
// optional builder closer and whether fake mode is active.
type searchOptions struct {
	providers []provider.Provider
	closer    providerCloser
	fake      bool
}

// closeProviderCloser closes a plugin-host closer, logging a failure without
// overriding the caller's outcome. nil is a no-op and grouped closes are
// idempotent, so it is safe on every exit path.
func closeProviderCloser(c providerCloser) {
	if c == nil {
		return
	}
	if err := c.Close(); err != nil {
		log.Printf("mymediadb: error closing plugin resources: %v", err)
	}
}

// searchProvidersFor picks the effective search provider list: in fake mode the
// fake-only list is returned untouched even if the plugin manager opened
// providers (the Plugins API/UI still uses the manager); otherwise plugin
// providers are merged over the base providers.
func searchProvidersFor(search searchOptions, pluginProviders []provider.Provider) []provider.Provider {
	if search.fake {
		return search.providers
	}
	return mergeProviders(search.providers, pluginProviders)
}

// mergeProviders merges plugin manager providers into the base in-process
// provider list. A plugin provider with the same Nome() replaces the base
// provider in place (the built-in TMDB plugin replaces the in-process TMDB
// client); any other plugin provider is appended in manager order (builtin
// first, external sorted by id). Base providers keep their priority order.
func mergeProviders(base, plugins []provider.Provider) []provider.Provider {
	out := make([]provider.Provider, 0, len(base)+len(plugins))
	index := make(map[string]int, len(base)+len(plugins))
	add := func(p provider.Provider) {
		if p == nil {
			return
		}
		nome := p.Nome()
		if i, ok := index[nome]; ok {
			out[i] = p
			return
		}
		index[nome] = len(out)
		out = append(out, p)
	}
	for _, p := range base {
		add(p)
	}
	for _, p := range plugins {
		add(p)
	}
	return out
}

// provedoresReais builds the in-process providers in the default priority order.
// EVERY credential resolves through integration.Resolver on each call (ADR-0056): the
// environment variable wins, the database (integration_config) is the fallback, and
// nothing is frozen at boot -- a key saved in the Integrations screen applies without a
// restart. The providers are ALWAYS registered; a missing credential makes them answer
// "nothing" instead of turning them into an error. Plugin-backed providers (the
// built-in TMDB plugin when enabled and external plugins) are NOT built here: the
// plugin manager owns them and montarOpcoesServer merges them over this base list
// (ADR-0062). This always builds the in-process TMDB client as the fallback.
func provedoresReais(ctx context.Context, resolver *integration.Resolver) ([]provider.Provider, providerCloser, error) {
	var provs []provider.Provider

	// EVERY provider is registered UNCONDITIONALLY, with a credential SOURCE resolved on
	// each call (ADR-0056). Two consequences, both wanted:
	//
	//   (1) a key saved in the Integrations screen starts working on the NEXT request —
	//       no restart — because nothing is frozen at boot any more;
	//   (2) a provider that boots without a key still exists, and answers "nothing" until
	//       the key appears, instead of being absent from the registry forever.
	//
	// The credential resolves ENVIRONMENT FIRST, database second: the deployment is the
	// machine's truth, and the database is the convenience for a machine with no env.
	descTmdb := tmdb.NovoDescriptorIntegracao()
	fonteTmdb := func() tmdb.Credencial {
		ef := resolver.Valores(context.Background(), descTmdb.Slug(), descTmdb.Campos())
		return tmdb.Credencial{Token: ef["token"], APIKey: ef["api_key"]}
	}
	log.Printf("mymediadb: provider TMDB registrado (credencial resolvida a cada chamada)")
	provs = append(provs, tmdb.New(tmdb.Credencial{}, nil, "").ComFonteDeCredencial(fonteTmdb))

	descTvdb := tvdb.NovoDescriptorIntegracao()
	fonteTvdb := func() tvdb.Credencial {
		return tvdb.Credencial{APIKey: resolver.Valores(context.Background(), descTvdb.Slug(), descTvdb.Campos())["api_key"]}
	}
	log.Printf("mymediadb: provider TheTVDB registrado (credencial resolvida a cada chamada)")
	provs = append(provs, tvdb.New(tvdb.Credencial{}, nil, "").ComFonteDeCredencial(fonteTvdb))

	// fanart.tv: provider DEDICATED TO ARTWORK (never a search source). The PERSONAL key
	// resolves on each call; without a key it answers "no artwork" and nothing leaves the
	// process. It is the ONLY source of the extra kinds (logo, clearart, disc, banner,
	// thumb), so it must not depend on a restart to start working.
	descFanart := fanarttv.NovoDescriptorIntegracao()
	fonteFanart := func() fanarttv.Credencial {
		ef := resolver.Valores(context.Background(), descFanart.Slug(), descFanart.Campos())
		return fanarttv.Credencial{APIKey: ef["api_key"], Tipos: fanarttv.TiposHabilitados(ef)}
	}
	log.Printf("mymediadb: provider fanart.tv registrado (credencial resolvida a cada chamada)")
	provs = append(provs, fanarttv.New(fanarttv.Credencial{}, nil, "").ComFonteDeCredencial(fonteFanart))

	// MusicBrainz + Cover Art Archive (ADR-0027 item 6): BASE provider of the
	// music vertical (search/import of artist->album->track + album cover), with NO
	// API key -- always available, the same role TheTVDB has for series. Registered
	// UNCONDITIONALLY (no credential guard): the music research found that ThemerrDB
	// (the same "no key" pattern, ADR-0025) had ended up implemented but never
	// built/registered here -- do not repeat that gap.
	log.Printf("mymediadb: provider MusicBrainz (musica) habilitado")
	provs = append(provs, musicbrainz.New(nil, ""))

	// AcoustID: provider of the FingerprintProvider capability ONLY (acoustic
	// fingerprint through Chromaprint/fpcalc), the last fallback of the music
	// matching (step 4.5). It only enters the registry when BOTH dependencies are
	// present: the configured client key (database taking precedence over the env
	// var, the same resolver as always) AND the fpcalc binary available in the
	// container (fingerprint.Disponivel(), checked here at BOOT, never at build
	// time). If either one is missing, it DEGRADES (logs a warning, does not
	// register the capability) -- it never takes the boot down; the music scan
	// falls straight through to step 5 (draft) as before.
	descAcoustid := acoustid.NovoDescriptorIntegracao()
	efetivosAcoustid := resolver.Valores(ctx, descAcoustid.Slug(), descAcoustid.Campos())
	credAcoustid := acoustid.Credencial{ClientKey: efetivosAcoustid["client_key"]}
	switch {
	case !credAcoustid.Configurada():
		log.Printf("mymediadb: fingerprint acustico (AcoustID) desabilitado: client key nao configurada")
	case !fingerprint.NewCalculador().Disponivel():
		log.Printf("mymediadb: fingerprint acustico (AcoustID) desabilitado: fpcalc nao encontrado no PATH")
	default:
		log.Printf("mymediadb: fingerprint acustico (AcoustID) habilitado")
		provs = append(provs, acoustid.New(credAcoustid, nil, ""))
	}

	return provs, nil, nil
}

// codecProviders builds the codec registry (ADR-0024): the providers used ONLY
// for the PARSE capability of an already cached payload
// (MapearDetalhe/Similares/TvdbCruzadoProvider), never for a live search. A
// provider ALREADY registered for search is reused as the same instance, so a
// plugin-backed TMDB (from the plugin manager, builtin or merged over the base
// list) parses through the same plugin host as every other TMDB call (one child,
// one live config); with the default in-process client nothing changes. A
// plugin-backed TMDB is wrapped in parseFallback so a dead child never makes
// cached data unreadable (ADR-0061). Any name still missing gets an in-process
// instance with an EMPTY credential, so the registry is always populated
// regardless of configured keys and already cataloged data survives the absence
// or revocation of a credential. Registered providers whose Nome() is not one of
// the fixed tmdb/tvdb/fanarttv codecs (e.g. external plugin providers) are
// appended in registration order WITHOUT the tmdb parseFallback wrapper.
func codecProviders(registered []provider.Provider) []provider.Provider {
	// Last registration wins, matching provider.Registry.Registrar.
	byName := make(map[string]provider.Provider, len(registered))
	knownName := map[string]bool{"tmdb": true, "tvdb": true, "fanarttv": true}
	extraOrder := make([]string, 0)
	extraSeen := make(map[string]bool)
	for _, p := range registered {
		if p == nil {
			continue
		}
		nome := p.Nome()
		byName[nome] = p
		if !knownName[nome] && !extraSeen[nome] {
			extraSeen[nome] = true
			extraOrder = append(extraOrder, nome)
		}
	}
	known := []struct {
		name  string
		build func() provider.Provider
	}{
		{"tmdb", func() provider.Provider { return tmdb.New(tmdb.Credencial{}, nil, "") }},
		{"tvdb", func() provider.Provider { return tvdb.New(tvdb.Credencial{}, nil, "") }},
		{"fanarttv", func() provider.Provider { return fanarttv.New(fanarttv.Credencial{}, nil, "") }},
	}
	out := make([]provider.Provider, 0, len(known)+len(extraOrder))
	for _, k := range known {
		if p, ok := byName[k.name]; ok {
			if k.name == "tmdb" {
				if _, isPlugin := p.(pluginhost.Host); isPlugin {
					p = newParseFallback(p, k.build())
				}
			}
			out = append(out, p)
			continue
		}
		out = append(out, k.build())
	}
	for _, nome := range extraOrder {
		out = append(out, byName[nome])
	}
	return out
}

// resolvePluginsDir determines the plugins directory (ADR-0062): the env
// MYMEDIADB_PLUGINS_DIR takes priority; when absent, it uses
// dirname(DB)/plugins. The path is normalized to an absolute path and the
// directory is created if missing (the plugin manager discovers plugins there
// and the API reports it as plugins_dir).
func resolvePluginsDir() (string, error) {
	dir := os.Getenv("MYMEDIADB_PLUGINS_DIR")
	if dir == "" {
		dir = filepath.Join(filepath.Dir(resolveDBPath()), "plugins")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("plugins dir %q: %w", dir, err)
	}
	if err := os.MkdirAll(absolute, 0o755); err != nil {
		return "", fmt.Errorf("plugins dir %q: %w", absolute, err)
	}
	return absolute, nil
}

// resolveAssetsDir determines the image cache directory: the env
// MYMEDIADB_ASSETS_DIR takes priority; when absent, it uses dirname(DB)/assets.
// It creates the directory if missing (the cache writes binaries there; the poster
// path guard accepts it as a trusted root).
func resolveAssetsDir() (string, error) {
	dir := os.Getenv("MYMEDIADB_ASSETS_DIR")
	if dir == "" {
		dir = filepath.Join(filepath.Dir(resolveDBPath()), "assets")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// resolveBackupDir determines the directory of the backup_vacuum job snapshots:
// the env MYMEDIADB_BACKUP_DIR takes priority; when absent, it uses
// dirname(DB)/backups — the same convention as resolveAssetsDir. It creates the
// directory if missing.
func resolveBackupDir() (string, error) {
	dir := os.Getenv("MYMEDIADB_BACKUP_DIR")
	if dir == "" {
		dir = filepath.Join(filepath.Dir(resolveDBPath()), "backups")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// resolveYtdlpDir determines the data directory of the yt-dlp binary downloaded
// dynamically (ADR-0025): the env MYMEDIADB_YTDLP_DIR takes priority; when
// absent, it uses dirname(DB)/bin -- the same convention as
// resolveAssetsDir/resolveBackupDir, reusing the volume that already exists
// today (no new volume to provision). It creates the directory if missing.
func resolveYtdlpDir() (string, error) {
	dir := os.Getenv("MYMEDIADB_YTDLP_DIR")
	if dir == "" {
		dir = filepath.Join(filepath.Dir(resolveDBPath()), "bin")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// resolvePort determines the listening port: the env PORT takes priority; when
// absent, it uses the default 8080.
func resolvePort() string {
	if p := os.Getenv("PORT"); p != "" {
		return p
	}
	return "8080"
}

// resolveDBPath determines the SQLite file path: the env MYMEDIADB_DB_PATH
// takes priority; when absent, it uses the development default in tmp/.
func resolveDBPath() string {
	if p := os.Getenv("MYMEDIADB_DB_PATH"); p != "" {
		return p
	}
	return defaultDBPath
}
