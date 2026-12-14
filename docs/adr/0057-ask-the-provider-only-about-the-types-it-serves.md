# 0057 — Ask the provider only about the types it serves

Status: accepted (2026-12-13)

## Context

The artwork sweep (`ReprocessarArtesFaltantes`) had two problems that only show up with real
numbers:

1. **A hard ceiling of 15 items per run**, copied from the orphan-reconciliation throttle.
   Measured on the production library: **1 663 eligible entities** (1 356 movies, 255
   series, 52 artists — with an external id and a present file, directly or through the
   tree). Fifteen a day is **111 days** to touch the library once.
2. **A question without an answer.** Nothing stopped the sweep from asking a provider about
   a type it does not serve. Verified against the fanart.tv API v3 contract: it has
   `movie/{imdb|tmdb}`, `tv/{tvdb}` and `music/{musicbrainz artist}`. There is **no episode
   resource and no track resource**, and the season artwork (`seasonposter`, `seasonthumb`,
   `seasonbanner`) and the album artwork (`albumcover`, `cdart`) arrive **inside** the
   series/artist answer — asking for them separately would refetch the same payload.

## Decision

1. **The provider declares which types it accepts.** fanart.tv gets a `tipos`
   multi-selection field in the Integrations screen (ADR-0023/0056 form), default
   `movie,tv,artista`. Season and album are deliberately NOT options: they are not
   requests, they are part of the parent answer.

2. **The gate lives in the CLIENT, not in the sweep.** `Credencial.Habilita(tipo)` is
   consulted by `BuscarArtes` before anything leaves the process, so the rule covers every
   caller — the periodic sweep, the retroactive step, the per-item import and the manual
   "download missing artwork" button — with one line of truth. An empty `tipos` means the
   documented default, so a fresh install that never opened the screen keeps working.

3. **The sweep has no cap.** It counts the eligible universe (`ContarElegiveis…`) and walks
   all of it. Politeness replaces the cap: **300 ms between items** (~3 requests/second,
   the pace community clients use), cancellable by the job's context. fanart.tv publishes no
   hard limit and answers `429` with `Retry-After` when pushed; the pause is what keeps us
   away from it.

4. **A type the provider does not serve is never a choice in the UI.** Offering "episode"
   would be a knob that does nothing: the form shows only the three options above.

## Consequences

- One run covers the whole backlog: 1 663 items at 300 ms ≈ **8 minutes** of work, once,
  instead of a quarter of waiting.
- The library stops spending requests on types fanart.tv cannot answer, and the extra kinds
  it does have (logo, clearart, disc, banner, thumb) start arriving for movies and series
  instead of never arriving at all.
- Season and album artwork keeps being routed to the season/album entities by the existing
  `persistirInventarioArtes` — no extra request, no new code path.
- The knob is dynamic: it is a normal integration field, so the environment wins over the
  screen (ADR-0056) and a change applies on the next run.
- Not covered here: the sweep's ORDER is still "never checked first, then oldest check" —
  a fair queue, not a priority queue. Fine for a one-shot catch-up; if a future source has
  a real quota, that is where a budget belongs.
