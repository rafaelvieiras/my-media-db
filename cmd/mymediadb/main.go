// Command mymediadb: entrypoint of the single HTTP server that serves the API and
// the SPA embedded in the same origin. It reads the port from env/flag, starts the
// server and performs a graceful shutdown on SIGINT/SIGTERM.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/fingerprint"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/job/backup"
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

// migrateTimeout caps how long the migrations may take at boot.
const migrateTimeout = 30 * time.Second

// tmdbPluginCallTimeout bounds the pure provider methods that carry no caller
// context (MapearDetalhe, Similares, TvdbIDDoDetalheSerie). They run in the
// plugin child without network and the handler caches repeated payloads, so
// 10s is generous and below the pluginhost 15s default.
const tmdbPluginCallTimeout = 10 * time.Second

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
	addr := ":" + resolvePort()

	// Opens the database and applies the migrations BEFORE accepting traffic. A
	// failure to open or to migrate aborts the boot (fail-fast — ADR-0017).
	database, err := openAndMigrate()
	if err != nil {
		return err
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
		return err
	}
	// The plugin child is closed on every exit path after it was created: a
	// graceful SIGINT/SIGTERM shutdown (after the HTTP server drains), a
	// ListenAndServe error, or any later boot failure. Close is idempotent.
	defer closeProviderCloser(pluginCloser)
	opts = append(opts, server.WithExecQueue(fila))
	srv := server.New(version, database, opts...)
	// srv.Jobs() is never nil here — database (above) is always non-nil when
	// the boot reaches this point, and opcoesServer always includes
	// WithJobHandlers (backup_vacuum), which builds the jobs Manager.
	srv.Jobs().ConfigurarFila(fila)

	handler, err := srv.Handler()
	if err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr:    addr,
		Handler: handler,
	}

	// Termination signal (SIGINT/SIGTERM) — the SAME ctx stops the queue
	// worker (fila.Run, below), the jobs scheduler (RunScheduler) and the
	// HTTP shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Sequential worker of the unified queue (ADR-0028): consumes scan and job
	// in FIFO order, concurrency 1. It starts BEFORE the RunScheduler below
	// (which only ENQUEUES through job.Manager.Executar from this layer on --
	// the one that actually runs the Handler is this worker) -- both Runners
	// (scan and job) were already registered above (WithExecQueue /
	// ConfigurarFila), so there is no race between "worker starts processing"
	// and "runner is registered".
	go fila.Run(ctx)

	// Embedded jobs scheduler: it fires BEFORE ListenAndServe, so the HTTP boot
	// does not delay the first tick. It exits on its own when ctx is canceled
	// (the same signal as the HTTP shutdown).
	go srv.Jobs().RunScheduler(ctx)

	// Optional per-source filesystem watch: registers the fsnotify watcher of
	// each library_source with watch_enabled=1 BEFORE ListenAndServe (the same
	// spirit as RunScheduler above — it does not delay the HTTP boot;
	// best-effort, it never aborts because of ONE source).
	// FecharWatchers on the graceful shutdown, below.
	srv.IniciarWatchers(context.Background())
	defer srv.FecharWatchers()

	// Channel to propagate a ListenAndServe error to the main flow.
	serverErr := make(chan error, 1)

	go func() {
		log.Printf("mymediadb: iniciando (versão=%s) escutando em %s", version, addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		stop() // restores the default signal behavior
		log.Printf("mymediadb: sinal recebido, encerrando (graceful shutdown, timeout=%s)", shutdownTimeout)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return err
		}
		log.Printf("mymediadb: encerrado com sucesso")
		return nil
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

// opcoesServer assembles the server options: the external search/enrich, the
// assets directory, the seed jobs backup_vacuum, saude_biblioteca and
// midias_faltantes + filesystem watch. It only errors while creating the
// directories (assets/backups).
func opcoesServer(database *db.DB) ([]server.Option, providerCloser, error) {
	return montarOpcoesServer(database, provedoresReais)
}

// montarOpcoesServer assembles the server options with an injectable provider
// builder (provedoresReais in production). It returns the plugin closer so the
// caller owns the child lifecycle, and closes it itself when a later boot step
// fails after the provider was created.
func montarOpcoesServer(database *db.DB, provedores provedoresBuilder) ([]server.Option, providerCloser, error) {
	search, err := buildSearchOptions(database, provedores)
	if err != nil {
		closeProviderCloser(search.closer)
		return nil, nil, err
	}
	pluginCloser := search.closer
	fail := func(err error) ([]server.Option, providerCloser, error) {
		closeProviderCloser(pluginCloser)
		return nil, nil, err
	}
	opts := search.options

	// Foundation of integrations configurable through the UI/database
	// (ADR-0023): registers the field schema of every provider that takes a
	// credential in the Registry consumed by GET/PUT /api/v1/integrations --
	// TMDB, TheTVDB, fanart.tv and AcoustID. Before this, TVDB and fanart.tv
	// read os.Getenv directly at boot, so the Integrations screen could not see
	// them nor override them: the owner had to edit the container environment to
	// change a key the UI already documents for TMDB. The Integrations UI
	// inherits each entry "for free" through the generic dynamic form, with no
	// dedicated screen code.
	opts = append(opts, server.WithIntegrations(
		tmdb.NovoDescriptorIntegracao(),
		tvdb.NovoDescriptorIntegracao(),
		fanarttv.NovoDescriptorIntegracao(),
		acoustid.NovoDescriptorIntegracao(),
	))

	// CODEC registry (ADR-0024): always populated, regardless of credential, it
	// only enables the capability of INTERPRETING an already cached payload
	// (never a live search), so that cataloged data survives the absence or
	// revocation of a key. It REUSES the instances already registered for
	// search: with MYMEDIADB_TMDB_PLUGIN=1 the parse path then travels through
	// the same plugin host (one child, one live config) instead of a second
	// TMDB implementation. OUTSIDE fake mode (E2E): there the search registry
	// (fake.New, in opcoesBusca) already answers for "tmdb" on its own --
	// registering the real tmdb codec here as well would make codecPara
	// prioritize it over the fake and break the parsing of the fixtures.
	if os.Getenv("MYMEDIADB_FAKE_PROVIDER") != "1" {
		opts = append(opts, server.WithCodecRegistry(codecProviders(search.providers)...))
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

	return opts, pluginCloser, nil
}

// opcoesBusca assembles the option for the external sources: it REGISTERS each
// configured provider in the multi-provider registry. TMDB and TheTVDB can COEXIST (the
// search queries both and merges; the rest picks the source by name).
//
// - TMDB: MYMEDIADB_TMDB_TOKEN (Read Access Token v4, preferred) or MYMEDIADB_TMDB_API_KEY (v3).
// - TheTVDB: MYMEDIADB_TTDB_API_KEY (project apikey, v4 login).
//
// Providers are registered UNCONDITIONALLY since ADR-0056 (a missing credential makes
// them answer "nothing", it does not remove them), so the empty-registry branch here
// only protects a custom builder. It NEVER logs the credential value, only on/off.
//
// MYMEDIADB_TMDB_PLUGIN=1 swaps only the TMDB implementation for the bundled plugin
// subprocess; the name "tmdb", the priority order, the integration descriptor and the
// live credential source (ADR-0056) stay the same.
//
// MYMEDIADB_FAKE_PROVIDER=1 takes PRECEDENCE and injects the deterministic fixtures
// provider, EXCLUSIVELY: the binary runs the whole flow with no real source and no
// secret, for the E2E tests (Layer 2) and manual inspection. The images come from
// MYMEDIADB_FAKE_IMAGE_BASE (a fixtures server); empty => no poster.
func buildSearchOptions(database *db.DB, provedores provedoresBuilder) (searchOptions, error) {
	if os.Getenv("MYMEDIADB_FAKE_PROVIDER") == "1" {
		log.Printf("mymediadb: PROVIDER FAKE de fixtures habilitado (E2E; sem fonte real)")
		// The music fake runs alongside the movie/series fake under
		// Nome()="musicbrainz" — the same fixed data source that
		// internal/e2e uses in Layer 1, now also reachable from the real
		// binary that Layer 2 (Playwright) drives.
		return searchOptions{options: []server.Option{server.WithSearchProvider(
			fake.New(os.Getenv("MYMEDIADB_FAKE_IMAGE_BASE")),
			fake.NewMusicbrainz(),
		)}}, nil
	}
	provs, pluginCloser, err := provedores(context.Background(), integration.NovoResolver(database))
	if err != nil {
		// The builder may have opened a child before failing: hand the closer
		// back so the caller reaps it.
		return searchOptions{closer: pluginCloser}, err
	}
	if len(provs) == 0 {
		log.Printf("mymediadb: busca externa desabilitada (sem credencial)")
		return searchOptions{closer: pluginCloser}, nil
	}
	return searchOptions{
		providers: provs,
		options:   []server.Option{server.WithSearchProvider(provs...)},
		closer:    pluginCloser,
	}, nil
}

// tmdbPluginEnabled reports whether TMDB is served by the bundled plugin
// subprocess. Opt-in only: unset (or any value other than "1") keeps the
// in-process client.
func tmdbPluginEnabled() bool {
	return os.Getenv("MYMEDIADB_TMDB_PLUGIN") == "1"
}

// minimalPluginEnv builds the child environment explicitly: PATH/HOME/TZ are
// enough for the runtime and os.Executable, and the host's environment (which
// may hold MYMEDIADB_* credentials) is not dumped into the child. Proxy and
// TLS trust settings ARE forwarded (upper and lower case forms) because the
// child's TMDB HTTP client reads them from the environment like the
// in-process client does; stripping them would break proxied or private-CA
// deployments. None of these carry credentials. The slice is non-nil even
// when empty so plugin.Client does not fall back to os.Environ().
func minimalPluginEnv() []string {
	keys := []string{
		"PATH", "HOME", "TZ", "TMPDIR",
		"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY",
		"https_proxy", "http_proxy", "no_proxy", "all_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func tmdbCredentialSource(resolver *integration.Resolver) func() tmdb.Credencial {
	desc := tmdb.NovoDescriptorIntegracao()
	return func() tmdb.Credencial {
		ef := resolver.Valores(context.Background(), desc.Slug(), desc.Campos())
		return tmdb.Credencial{Token: ef["token"], APIKey: ef["api_key"]}
	}
}

// tmdbPluginConfig returns the live configuration supplier for the plugin.
// pluginhost sends the returned JSON as ConfigureParams.Config whenever its
// digest changes; the handler parses the same {token, api_key} shape.
func tmdbPluginConfig(source func() tmdb.Credencial) func() json.RawMessage {
	return func() json.RawMessage {
		cred := source()
		raw, err := json.Marshal(tmdbplugin.Config{Token: cred.Token, APIKey: cred.APIKey})
		if err != nil {
			return nil
		}
		return raw
	}
}

func tmdbPluginHostOptions(executable string, env []string, config func() json.RawMessage) pluginhost.Options {
	return pluginhost.Options{
		Path:        executable,
		Args:        []string{"plugin", tmdbplugin.Name},
		Env:         env,
		Config:      config,
		CallTimeout: tmdbPluginCallTimeout,
	}
}

// pluginProvider is the provider surface plus Close needed by the boot to reap
// the plugin child. pluginhost.Host satisfies it; tests use a stub.
type pluginProvider interface {
	provider.Provider
	Close() error
}

// providerCloser is the optional lifecycle handle returned alongside providers
// that own a child process; nil means there is nothing to close (the default
// in-process client).
type providerCloser interface {
	Close() error
}

// provedoresBuilder builds the real providers and returns the optional closer
// for any child process they own.
type provedoresBuilder func(context.Context, *integration.Resolver) ([]provider.Provider, providerCloser, error)

// searchOptions is the assembled external-source setup: the providers created, the
// server option that registers them for search, and the optional closer of a plugin
// child (nil in-process).
type searchOptions struct {
	providers []provider.Provider
	options   []server.Option
	closer    providerCloser
}

// closeProviderCloser closes the plugin child when one was opened, logging a
// failure without overriding the caller's outcome. nil is a no-op and
// pluginhost.Close is idempotent, so it is safe on every exit path.
func closeProviderCloser(c providerCloser) {
	if c == nil {
		return
	}
	if err := c.Close(); err != nil {
		log.Printf("mymediadb: erro ao fechar plugin tmdb: %v", err)
	}
}

func openTMDBPluginHost(ctx context.Context, config func() json.RawMessage) (pluginProvider, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve plugin executable: %w", err)
	}
	host, err := pluginhost.Open(ctx, tmdbPluginHostOptions(executable, minimalPluginEnv(), config))
	if err != nil {
		return nil, fmt.Errorf("start tmdb plugin: %w", err)
	}
	return host, nil
}

// tmdbProviderFor selects the TMDB provider implementation. pluginMode is the
// testable seam; tmdbProvider derives it from MYMEDIADB_TMDB_PLUGIN. The
// returned closer is non-nil only for the plugin host, whose child must be
// closed by the caller.
func tmdbProviderFor(ctx context.Context, resolver *integration.Resolver, pluginMode bool, open func(context.Context, func() json.RawMessage) (pluginProvider, error)) (provider.Provider, providerCloser, error) {
	source := tmdbCredentialSource(resolver)
	if pluginMode {
		log.Printf("mymediadb: provider TMDB registrado como plugin (MYMEDIADB_TMDB_PLUGIN=1)")
		host, err := open(ctx, tmdbPluginConfig(source))
		if err != nil {
			return nil, nil, err
		}
		return host, host, nil
	}
	log.Printf("mymediadb: provider TMDB registrado (credencial resolvida a cada chamada)")
	return tmdb.New(tmdb.Credencial{}, nil, "").ComFonteDeCredencial(source), nil, nil
}

func tmdbProvider(ctx context.Context, resolver *integration.Resolver) (provider.Provider, providerCloser, error) {
	return tmdbProviderFor(ctx, resolver, tmdbPluginEnabled(), openTMDBPluginHost)
}

// provedoresReais builds the real providers in the default priority order. EVERY
// credential resolves through integration.Resolver on each call (ADR-0056): the
// environment variable wins, the database (integration_config) is the fallback, and
// nothing is frozen at boot -- a key saved in the Integrations screen applies without a
// restart. The providers are ALWAYS registered; a missing credential makes them answer
// "nothing" instead of turning them into an error.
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
	tmdbProvider, pluginCloser, err := tmdbProvider(ctx, resolver)
	if err != nil {
		return nil, nil, err
	}
	provs = append(provs, tmdbProvider)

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

	return provs, pluginCloser, nil
}

// codecProviders builds the codec registry (ADR-0024): the providers used ONLY
// for the PARSE capability of an already cached payload
// (MapearDetalhe/Similares/TvdbCruzadoProvider), never for a live search. A
// provider ALREADY registered for search is reused as the same instance, so with
// MYMEDIADB_TMDB_PLUGIN=1 the parse path travels through the same plugin host as
// every other TMDB call (one child, one live config); with the default
// in-process client nothing changes. A plugin-backed TMDB is wrapped in
// parseFallback so a dead child never makes cached data unreadable (ADR-0061).
// Any name still missing gets an in-process instance with an EMPTY credential, so
// the registry is always populated regardless of configured keys and already
// cataloged data survives the absence or revocation of a credential.
func codecProviders(registered []provider.Provider) []provider.Provider {
	// Last registration wins, matching provider.Registry.Registrar.
	byName := make(map[string]provider.Provider, len(registered))
	for _, p := range registered {
		if p == nil {
			continue
		}
		byName[p.Nome()] = p
	}
	known := []struct {
		name  string
		build func() provider.Provider
	}{
		{"tmdb", func() provider.Provider { return tmdb.New(tmdb.Credencial{}, nil, "") }},
		{"tvdb", func() provider.Provider { return tvdb.New(tvdb.Credencial{}, nil, "") }},
		{"fanarttv", func() provider.Provider { return fanarttv.New(fanarttv.Credencial{}, nil, "") }},
	}
	out := make([]provider.Provider, 0, len(known))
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
	return out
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
