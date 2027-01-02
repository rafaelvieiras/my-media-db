# 07 — Enrichment and providers

> **Status of this doc:** scoped stub. Locked decisions are listed; the deeper
> design detail lives in the [ADRs](adr/).

## Principles

- **Pull > Sync.** Nothing syncs on its own. The owner **pulls** from the external
  source when they want to ([scenario F](01-vision-and-use-cases.md)).
- **Local-first.** Searching queries the database first; only then the external
  source, whose results show up marked as **"não salvos"** until an explicit
  import.
- **Explicit import.** The owner decides what to persist. What is pulled becomes
  the `media_external` layer (base), **without touching** the override.
- **Local cache.** Pulled payloads and images are cached locally (see
  [08](08-artwork-and-assets.md)) so as not to depend on the source afterwards.

## Provider abstraction

A **provider** encapsulates an external source: search, detail fetch, mapping to
the `Entity`/`extension_data`. Providers are pluggable and declared by
**capability**, not by a fixed name.

- **Capabilities** are **optional** interfaces discovered by type assertion, on
  top of a minimal core (`Nome/Buscar/BuscarDetalhe/MapearDetalhe`):
  `SerieProvider` (season/episode tree), `SerieRicoProvider` (cross enrichment of
  the series node), `ColecaoProvider`, and future ones (`ArteProvider` for
  fanart.tv, trailer, theme). A provider that does not implement a capability is
  degraded in silence.
- **Provider independence** (principle, see [AGENTS.md](../AGENTS.md) §6): the
  media survives **any** registered provider. TMDB only → it searches and imports
  **both** movie **and** series through TMDB; TVDB only → the same through TVDB;
  both → they cross and enrich. A field one source does not model stays empty, it
  **never** blocks the vertical. Implementation state and gaps: out of scope here
  — this doc settles only the principle.
- **N-provider registry** with order = priority; multiple providers coexist and
  compose in the resolver (`override ⟵ externo ⟵ arquivo`, external layers
  ordered by priority).
- **Vision (multi-vertical):** TVDB, IMVDB (music videos), MusicBrainz (music),
  ScreenScraper (games), fanart.tv (art) and others — each one as a provider.

### Provider plugins

A provider can run outside the process as a JSON-RPC 2.0 stdio plugin: the
binary bundles the TMDB and fanart.tv plugins as the subcommands
`mymediadb plugin tmdb` and `mymediadb plugin fanarttv`, and third-party plugins
are directories under `<data>/plugins/<id>/` with a `manifest.json` and a binary.
The **Plugins** page
(`/dashboard/plugins`, [ADR-0062](adr/0062-plugin-management-permissions-and-third-party-plugins.md))
lists discovered, installed, enabled and failed plugins, shows declared
permissions, configuration and runtime status, and installs/uninstalls/pins the
binary checksum. One process serves each plugin, isolated from the server: a
crash fails only that plugin. Installing, uninstalling, enabling or disabling a
plugin takes effect after an in-app restart (`POST /api/v1/system/restart`); a
config save applies live through `configure` (secrets only over the pipe, never
argv/env/logs). Both built-in rows start enabled on a fresh database; after
that the database is the only lifecycle authority (ADR-0063).

The same plugin host serves the search registry **and** the codec registry of
ADR-0024, so parse of cached payloads (`MapearDetalhe`, `Similares`,
`TvdbIDDoDetalheSerie`) travels through the plugin too. There is no in-process
TMDB or fanart.tv implementation in the server: if a built-in child cannot
answer, its provider is absent and cached TMDB parsing is unavailable until the
child recovers. Plugin manifests declare `capabilities` and `permissions`
(`network`, `secrets`); `secrets` gates secret config fields and capabilities cap
the provider interfaces exposed. The `artwork` capability carries
`provider.ArteProvider`, `provider.ArteProviderAtivo`, `provider.ArtworkTypeProvider`
and `provider.ArtworkAvailabilityProvider` over the wire (`artwork` and
`artwork_available`, the latter accepting an optional `{type}` so the plugin's
configured types are honored). Plugins run with the application's OS user;
the host does not sandbox the filesystem or network in this phase. See
[ADR-0061](adr/0061-a-provider-can-run-as-a-bundled-stdio-plugin.md),
[ADR-0062](adr/0062-plugin-management-permissions-and-third-party-plugins.md) and
[ADR-0063](adr/0063-tmdb-and-fanart-tv-are-bundled-plugins.md).
Legacy integrations (`/dashboard/integrations`) remain for TheTVDB and AcoustID
and accept no new integrations.

## The search term

What the app sends to the provider is not the raw title of the item: it is a list of
**attempts**, tried in order, stopping at the first one that reaches the auto-match
threshold ([ADR-0037](adr/0037-search-term-from-the-catalog-too.md)):

| type                             | attempts, in order                                                                                                                                                                                                                                                               |
| -------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| movie                            | the **folder name** (the convention writes the work there: as-is, then up to the subtitle dash, then without a trailing genre tag), then the **catalog title**, then the **release name** of the file and its trimmed form ([ADR-0039](adr/0039-release-name-is-not-a-title.md)) |
| series                           | the **series folder** (`tituloAnoDaPastaDaSerie`), then the entity title when the file is loose at the library root -- the name is sent WITHOUT the year, and the year is scored, never filtered ([ADR-0046](adr/0046-series-identity-is-title-year-and-shape.md))               |
| artist                           | the entity title, without a year (an artist has no file of its own, [ADR-0027](adr/0027-music-model-artist-album-track.md))                                                                                                                                                      |
| any other type with its own file | the release name of the file                                                                                                                                                                                                                                                     |

The two movie attempts are not redundant. The scan gives a movie two very different
strings — the folder (`A Clean Title`, `A Title - The Subtitle (2011)`) and the file
(`ACleanTitle.91.BD1080p.SomeGROUP.mkv`) — and the provider only recognizes the first. Measured on a production library: of 25 random movies
with no external id, **21 reach the threshold** when searched by the catalog title and
about **0** when searched by the release name. The release name is still tried second,
because a draft named `Draft` in the database has nothing better than its file.

An entity with **no file at all** has no attempts: manual drafts and orphans are never
searched on their own.

Attempts whose titles are the same once normalized (`A Title: Subtitle` vs `A Title
Subtitle`) collapse into one — the provider is not asked twice for the same text.

The **folder is the authority**: it is where the Kodi convention puts the work, and the entity
title is only a cleaned copy of it — so the raw folder name is searched before the stored copy,
and the release name of one file comes last.

What the attempts are made of matters as much as how many there are. `naming.Parse` treats a
**release name** as a title that ends where the release section begins: the title stops at the
first technical token (`WEB-DL`, `1080p`, a glued `BD1080p`, `DualÁudio`) and the year is read
from the tail of that section, including the 2-digit form older releases use (`Predador.86`).
Without that cut the search string was the whole tail with year 0 — measured, that was the case
for **46 of 67** unmatched movies in a production library. The trailing genre tag of the folder
style gets its own attempt (`101 Dálmatas O Filme` → `101 Dálmatas`), tried **last** so the
literal title always goes first.

### How the series identity is decided

The name is compared against **every title the source knows**: the translated title, the
**original** title (free in the search payload) and, for the three closest candidates only, the
alternative/translated titles (`/tv/{id}?append_to_response=translations`). A leading article is
ignored on both sides — `O Show` and `Show` are the same name, and that difference alone costs
17 points of Jaro-Winkler.

The year the folder states is a **score** input with a **2-year slack**, never a filter: a folder
marked `(1990)` was measured against the 1992 show, so a 1-year gate would discard the only
correct candidate. A candidate outside the slack is discarded, which is what keeps a remake out.

Before anything is written, the **shape** of the tree is checked: the provider's tree must be able
to host at least **half** the folder's video files, and an entry with zero episodes is always
refused. The shape gate reads the tree the import was going to fetch anyway, so it costs no extra
request. Two candidates within 5 points of each other are a tie and go to review.

## When the match is useless

A match can succeed at the source and still be worthless locally. Three reasons reach the
owner as the same warning on the item screen
([ADR-0035](adr/0035-suggested-match-hint.md), [ADR-0038](adr/0038-match-alerts-beyond-the-typo.md)),
and none of them is ever applied automatically:

| `reason`        | what it means                                                             | how it is found                                                                                                                                 |
| --------------- | ------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| `name`          | the name on disk finds nothing; a cheaper variant of it finds a candidate | on the first open of a series or a movie with no identity (the cheaper variants cost up to four queries, so a scan never fires them in a burst) |
| `empty_tree`    | the matched entry **has no episodes** in the source                       | when the tree is fetched: zero episodes across all seasons                                                                                      |
| `tree_mismatch` | the tree exists but **does not fit the files**                            | post-scan census: at least 5 draft episodes **holding a file**, and at least as many as cataloged episodes holding one                          |

The two tree signals come from the same component, `internal/enrich/alertas.go`, and share
the row with the typo hint (migration 0029 adds `reason` and the file counts). The
difference is what the row points at: `name` and `empty_tree` carry a **real candidate**
(another item of the same name — measured, a phantom entry #14383 with 0 episodes has the real
one #2745 next to it, under the translated title), while `tree_mismatch` initially
carries the **current identity**, because that is the thing under suspicion. The API reflects
that in `can_apply`, so the screen never offers to reapply what the item already is.

### The job that fills `tree_mismatch` with a real candidate

An alert that only says "this is wrong" is a chore; the owner asked why no job fixes the
items by itself, and the answer was that none did — the retroactive enrichment only fills
items **without** an identity, the post-scan only signals, and the media sweep only fills
what is missing. The `sugerir_identidades` job (migration 0031, off by default) closes the
gap without touching a single identity:

1. it takes the series that **carry an active `tree_mismatch` alert** — the alert, not the
   census: the census lists only series _without_ a row (it is the post-scan's INSERT input), so
   asking it for work returns exactly the series the post-scan already worked on. Measured on the
   job's first production run: "0 series signalled" while 14 alerts were on screen;
2. re-scores each series with the evidence above — the name of the FOLDER (derived from one
   file of the tree, because a series has no `media_file` of its own), the year the folder
   states, and how many present files the tree holds;
3. only accepts a candidate that is **not** the identity the item already has, that reaches
   `LimiarSugestao` (80 — a suggestion is a question the owner answers, not a decision the
   app takes) and whose tree can host at least **half** those files;
4. rewrites the hint with that candidate, keeping the `reason` and the file counts the census
   had already measured. `can_apply` then comes out true by itself, because the candidate
   differs from the current identity.

Nothing is applied: the owner still clicks once per series. That keeps ADR-0038 intact and
turns 14 alerts that said "this is wrong" into 14 alerts that say which identity to use — the
folder name, an arrow, and the candidate it points at with the score and the episode/file count
(`score 100, 91 episodes for 78 files`).

**The identity is kept when the tree is empty on purpose.** Revoking it would make the next
scan try the same name, pick the same broken entry and revoke it again — a loop with a tree
fetch per scan and a series that never leaves draft. The warning is the way out, and it is
dismissible.

Measured on a production library (19/nov/2026), after enabling the retroactive enrichment:
1355 items in review, of which 1351 were episode drafts. The census behind the warning
selected **10 series**, all genuine (a folder of another show, a source that numbers seasons
differently); loosening the cut to "half as many provisional as cataloged" would pull in
series whose extra files are legitimate specials — 430 matched episodes and 290 specials.

## Credential configuration

**API key** management — never hardcoded in the code (alert in
[11](11-open-decisions.md); the IMVDB incident in the old repo). Since
[ADR-0023](adr/0023-integration-config-through-the-ui-wins-over-env.md), each
provider's credential is configurable through a dedicated UI
(`/dashboard/integrations`): the value written to the database is used when the
environment variable is empty, through the `internal/integration` package
(`Descriptor`+`Registry`, capability-optional, the same mold as `provider.Registry`).
The ENVIRONMENT WINS over the screen (ADR-0056, which inverted ADR-0023 on this point),
and the screen warns when a value saved there is being ignored.

Every provider that takes a credential has a UI: TMDB and fanart.tv are
configured from their pages under `/dashboard/plugins` (ADR-0063), while TheTVDB
and AcoustID remain on `/dashboard/integrations`. The environment wins over the
database everywhere (ADR-0056). The credential is **live**: providers resolve
their key on each call, and plugin configuration is pushed through `configure`,
so a saved value applies on the next request without a restart.

### Which types an artwork provider is asked about

fanart.tv serves **movies** (`/movies/{imdb|tmdb}`), **series** (`/tv/{tvdb}`) and **music
artists** (`/music/{musicbrainz}`). It has no episode and no track resource, and the season
and album artwork arrives INSIDE the series/artist answer. So the fanart.tv plugin field `tipos`
offers exactly those three, and the season/album art is routed to the child entities by the
existing import — no extra request ([ADR-0057](adr/0057-ask-the-provider-only-about-the-types-it-serves.md)).
The gate is checked by the client (`Credencial.Habilita`) before any request leaves the
process, so the sweep, the retroactive step and a manual download obey the same rule.

The sweep itself is the dedicated `artwork_sweep` job (ADR-0064): it has no cap and walks
only the due artwork universe with a 300 ms pause between items, which is the politeness
fanart.tv asks for instead of a published quota. Providers declare the entity types they
serve through the optional `provider.ArtworkTypeProvider` capability (fanart.tv:
movie/tv/artista; MusicBrainz/Cover Art Archive: album only), so MusicBrainz never counts
as an active artwork provider for movies, series, or artists. The plugin boundary is
type-aware too: `artwork_available` accepts an optional `{type}` and honors the configured
`tipos` list, exposed to enrich through `provider.ArtworkAvailabilityProvider` (one call
per provider/type). Only `movie`, `tv`, and `artista` entities are due for the sweep;
`collection` and other unserved types never keep the due count positive. Each real check
records `entity.artwork_checked_at` and `entity.artwork_status` (`found`, `empty`, or
`error`) without touching the metadata match throttle.

## Open decisions (see [11](11-open-decisions.md))

- Rate-limit/cache strategy per provider.
- ~~Universal scraper (combining sources) vs explicit choice of the source~~ →
  **closed**: single base source per item + the remaining providers enrich by
  capability (provider independence).


## Library type plugins (ADR-0065)

A plugin can declare a new library type through the optional `library_type`
capability. The host owns the filesystem walk, hashing, ffprobe, database,
queue, assets and UI; the plugin only describes the type and classifies local
file facts.

- `library_type_describe` (no params) returns a descriptor:
  `{type, content_type, entity_type, name, description, namespace, labels,
  extensions}`. `type` is the value accepted by `POST /api/v1/library`; the
  `namespace` must live under `plugin.<plugin-id>` and the type cannot collide
  with a core type (`movie`, `tv`, `series`, `music`).
- `library_type_classify` takes `{files: [{path, name, dir, sibling_count,
  siblings, size, duration_ms, tags}]}` and returns `{items: [{path, group_key, title, artist,
  album, year, confidence, external_ids, extra}]}`. `group_key` groups versions
  of the same work (for example a folder-per-clip layout); an empty key makes
  the file its own work. The call is pure: no filesystem, database or network
  access.
- A provider that serves only specific entity types advertises the optional
  `entity_type` capability and answers `supports_entity_type` (`{type}` ->
  `{supported}`). Type-filtered search, auto-match and default import-source
  selection only ask providers that answer true; without the capability the
  host returns false, keeping core providers (TMDB, fanart.tv) untouched for
  plugin types.
- `GET /api/v1/library/types` lists the built-in descriptors plus the types
  declared by enabled plugins. The server registers accepted types with the
  library service and the scanner uses `content_type` to dispatch to the
  plugin. The host applies a bounded timeout and caches each successful
  descriptor per process.

The bundled `imvdb` plugin is the first consumer: it declares `music_video`
(namespace `plugin.imvdb@1`) and also serves the IMVDb provider (search,
detail, canonical mapping, poster still). Its `api_key` arrives through the
plugin config (environment `MYMEDIADB_IMVDB_API_KEY` or the Plugins page) and is
sent in the `IMVDB-APP-KEY` header. Search/detail answer only `music_video`
(`provider.EntityTypeProvider`), the scanner creates draft entities, and the
generic auto-match promotes them after the IMVDb candidate is applied (or the
owner imports one from search). Existing media keep working if the plugin is
disabled: entities stay in the catalog and the type is only hidden from new
library creation while the plugin is off.

When IMVDb search is unavailable, the keyless MusicBrainz search complements
`music_video` auto-match: `GET /recording?query=...` returns recordings with
their credited artists, and the host filters candidates by the artist stored in
`plugin.imvdb@1`. Enriching with a recording MBID stores the title, first
release date, genres/tags and an `extension_data` namespace
`core.musicbrainz@1` (artist, album, `recording_mbid`, ISRCs) plus the MusicBrainz
external link. Detail and search requests respect the client's 1 request/s
rate limit, retry, and circuit breaker.
