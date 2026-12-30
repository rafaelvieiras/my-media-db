# 0064 — Artwork inventory status and a dedicated sweep job

- **Status:** Accepted
- **Date:** 2026-12-30

## Context

`saude_biblioteca` spent 55 minutes on its last production run and also ran the artwork
inventory sweep. The sweep's guard (`TemArteProviderAtivo`) counted MusicBrainz as an active
`ArteProvider`, but MusicBrainz only serves albums (Cover Art Archive) and the sweep excludes
albums. With no fanart.tv key, the sweep still walked the library and stamped 1 442
movie/tv/artist entities through `last_external_match_attempt_at`, burning the 15-day
metadata-retry window so fanart.tv art would not be fetched when a key was configured later.

Artwork inventory status was also indistinguishable from "never checked": an entity whose
art was empty or failed looked the same as one that had never been queried. And the sweep
belonged to the daily library-health pipeline, making the health job long and preventing
newly identified items from getting their art quickly without visiting the whole due set.

## Decision

1. **Dedicated artwork columns (migration 0035).** `entity` gains nullable
   `artwork_checked_at TEXT` and `artwork_status TEXT` with the check
   `NULL | 'found' | 'empty' | 'error'`. The artwork path never touches
   `last_external_match_attempt_at`; that column stays exclusively for metadata match
   attempts.
2. **Provider type capability and type-aware availability.** `provider.ArtworkTypeProvider`
   adds the optional `SupportsArtworkType(entityType string) bool`. The fanart.tv client
   serves `movie`, `tv`, and `artista`; the MusicBrainz/Cover Art Archive client serves
   `album` only. `provider.ArtworkAvailabilityProvider` adds
   `ArtworkAvailableForType(entityType string) bool`, a single-call check that the provider
   has a usable credential AND serves that type right now (honoring the fanart.tv `tipos`
   configuration from ADR-0057). Over the plugin boundary, `artwork_available` accepts an
   optional `{type}` and answers `available=true` only when the plugin has a configured key
   AND `Credencial.Habilita(type)` accepts the requested type; an empty type keeps the
   generic "key configured" meaning of `ArtesDisponiveis`. The pluginhost artwork adapter
   delegates `SupportsArtworkType` and `ArtworkAvailableForType` to that RPC, so it honors
   the configured types instead of accepting every type generically. A provider without the
   optional capabilities is treated as supporting every type and enabled, the same
   conservative default as `ArteProviderAtivo`.
   The single filtering helper (`activeArtworkProvidersForType`) uses
   `ArtworkAvailabilityProvider` when present (one call per provider/type, avoiding two
   RPCs behind the plugin boundary) and falls back to the type/availability capabilities
   otherwise; it is reused by enrichment and by the sweep. MusicBrainz cannot count as an
   active artwork provider for movies/series/artists, and a fanart.tv plugin configured
   with `tipos="movie"` cannot mark a tv/artist entity as checked.
3. **Status marked by the shared artwork path.** The existing artwork fetch
   (`enriquecerArtes` / `AtualizarInventarioArtes`) writes `artwork_checked_at=now` and
   `artwork_status` after a real attempt: `found` when at least one provider returned and
   persisted an inventory envelope, `empty` when active providers answered with no art,
   and `error` when no art was persisted and at least one provider failed. With no usable
   external ids or no active provider for the type, the entity is left unmarked so it stays
   eligible when a provider or key appears. Existing `media_external` inventory persistence
   and best-effort behavior stay unchanged.
4. **Dedicated `artwork_sweep` job.** Migration 0035 seeds `job_definition` id
   `artwork_sweep`, enabled by default, schedule `30 4 * * *` (after the now faster health
   job at 04:00 and before `midias_faltantes` at 05:00), with `next_run_at` set to the next
   04:30 UTC via SQLite `strftime`/`CASE` so the scheduler query (`next_run_at <= now`)
   sees it once due instead of leaving it unschedulable with `next_run_at IS NULL`.
   `internal/job/artworksweep` implements a `job.HandlerComProgresso` that calls the same
   server artwork refresh code. `ReprocessarArtesFaltantes` leaves `saude_biblioteca` and
   its `Matcher` interface (`passosSaude` becomes 7); no artwork logic is duplicated.
5. **Due selection.** Both due queries (`ListarElegiveisReprocessamentoArtes` and
   `ContarElegiveisReprocessamentoArtes`) are restricted to the sweep-supported top-level
   types (`movie`, `tv`, `artista`): identified, not sub-nodes, not draft, present
   media/ownership, AND `artwork_checked_at IS NULL`, OR (`artwork_status='error'` and
   checked more than 1 day ago), OR checked before the retry cutoff from the enrichment
   retry days with the per-library minimum, reusing the existing
   `retroactive_enrichment_days` override. Restricting the type list keeps `collection`
   and other unserved types out of the due count, so they cannot keep it positive forever
   and trigger an enqueue after every scan. Active type availability is precomputed once
   per sweep run; per row, if no active provider supports the row type, it is skipped
   without marking. The 300 ms politeness pause is preserved. The result counts
   processed/found/empty/error and narrates progress.
6. **Fast path and post-scan trigger.** Enrichment/import already calls the artwork path,
   so new movies/series/music are marked immediately. At the end of
   `server.ProcessarPosScan`, when `artwork_sweep` exists and is enabled, at least one
   entity is due, and an active provider serves a sweep type, the job is enqueued
   best-effort (ignoring `job.ErrJobEmExecucao`, logging failures). The daily schedule
   covers the rest.

## Consequences

- A library without a fanart.tv key is skipped without marking any entity, so configuring
  the key later makes the whole backlog eligible at once instead of waiting out a burned
  retry window.
- `saude_biblioteca` is shorter and focused on scan/curation; artwork inventory runs on its
  own schedule and after scans for newly due items.
- Empty and failed artwork checks are distinguishable and retry on the right cadence
  (`empty` follows the retry days, `error` retries after one day).
- The metadata retry throttle (`last_external_match_attempt_at`) is no longer corrupted by
  artwork sweeps.
- A provider that only serves artwork for types outside the sweep (MusicBrainz albums)
  never triggers an artwork sweep for movies/series/artists.
- Related decisions: [ADR-0056](0056-the-environment-wins-and-the-credential-is-live.md),
  [ADR-0057](0057-ask-the-provider-only-about-the-types-it-serves.md),
  [ADR-0030](0030-generic-top-types-library-and-search.md),
  [ADR-0027](0027-music-model-artist-album-track.md).
