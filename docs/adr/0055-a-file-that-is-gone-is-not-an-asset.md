# 0055 — A file that is gone is not an asset

Status: accepted (2026-12-05)

## Context

The scan writes an `asset` row of `origin='local'` when it finds `poster.jpg` /
`folder.jpg` inside the folder of a movie or series (`scanner.descobrirPoster`). Nothing
ever removes that row when the file disappears. Moving a folder, renaming it, deleting the
artwork or unmounting a share all leave the database claiming an image that only exists in
the database.

The serving precedence (`escolherAssetServido`) is `preferred → user → local → external →
base`, and it was a pure decision over the rows: it never asked whether the file could be
opened. A stale `local` row therefore beat a healthy `external` one, and the route answered
`404` while the good image sat in the assets dir.

Measured in production on 13/dec/2026, on the database BACKUP taken right before the
first run of the corrected sweep:

- The catalog holds 4 488 `poster` rows: 1 485 `origin='local'` and 3 003
  `origin='external'`. Every `external` row is a readable file, and **1 483 of the 1 485
  `local` rows are readable too** — only **2** pointed at a file that no longer existed
  (`007 Contra GoldenEye` and `Resident Evil 3 - A Extinção`, both from the legacy tree).
- Both of those 2 still had a live `origin='external'` poster, so the screen was broken by
  PRECEDENCE while the good image sat in the assets dir — that is the defect this ADR
  fixes, and the reason the fallback is worth having.
- The daily job's `17 falhas` were NOT 17 dead posters: the first one was the ghost
  rename (this ADR), the rest were the destination findings of ADR-0049/#168 (a folder
  that is a library root, or a work split across sibling folders).

A correction worth recording: the first measurement of this ADR claimed 776 dead rows and
913 affected screens. It was wrong — the check mapped `/media/antigo/…` to
`/mnt/user/media/antigo/…` on the host, while the container mounts `/media/antigo` FROM
`/mnt/user/media`. Every legacy path therefore looked missing. **Map the container path to
the host path the container actually uses before counting**, and prefer counting on a
backup when the answer justifies a change.
- The daily `midias_faltantes` job reported, every day, `0 artes materializadas, 22 NFOs
gravados, 17 falhas (primeira: … poster: rename /media/antigo/…/poster.jpg
/media/videos/…/poster.jpg: no such file or directory)`: it was trying to **rename** the
  ghost into the current folder.

## Decision

1. **Servability is a property checked against the disk, not a property of the row.** An
   asset is servable when its `path_or_uri` is a remote URL (`http`/`https` — the image
   proxy resolves it) or when it is a regular file that exists. `assetServivel` /
   `assetsServiveis` / `escolherAssetServivel` implement it; the precedence itself stays
   pure (`escolherAssetServido` and its unit tests are untouched).

2. **The decision and the binary serving use the same rule.** `poster_url`, `backdrop_url`,
   `still`, `has_poster` and the byte-serving routes all ask the servable question, so the
   screen never requests an image the route will refuse.

3. **Serving falls through, it does not fall over.** `servirCandidatos` walks the ordered
   layers (`candidatosOrdenados`: preferred → user → local → external → base) and serves the
   first one that opens. Only when none opens is the answer `404`.

4. **The path-traversal guard still speaks first on the top candidate.** A row pointing
   outside the trusted roots is `403`, never a silent `404`: a poisoned row must be visible,
   not swallowed. On the deeper (fallback) candidates a forbidden path is skipped.

5. **The sweep deletes what it cannot write.** `descartarArtesLocaisMortas` removes the
   `origin='local'` rows whose file no longer exists, before the winner is chosen, so the
   materialization writes the candidate that still has bytes. Only `origin='local'` is
   dropped: `origin='user'` is the owner's own decision and `origin='external'` is a
   re-downloadable cache — both are the job's to REFILL, never to forget.

6. **A rename of a vanished source becomes a write.** `convergirNomeCanonico` no longer
   calls `os.Rename` on a source that does not exist: it rewrites the binary at the CURRENT
   canonical destination from the internal cache and updates `local_path`.

## Consequences

- A folder that moves, a share that unmounts or an artwork deleted by hand no longer turn
  the cover of the item into a broken image while the downloaded copy is on disk.
- The daily job stops failing on ghosts: it either writes the artwork that still exists or
  reports honestly that there is nothing to write.
- The database keeps no dead `local` rows once the sweep (or the scan touch) visited the
  entity; a dead `external` row stays as a cache marker and is refilled on the next run.
- Cost: one `os.Stat` per candidate in the paths that decide "has artwork" (typically 1–3
  per entity, 0 when the row is a remote URL).
- Not covered here: an `origin='local'` row whose file exists but whose CONTENT belongs to
  another work — that is the identity problem of ADR-0051/ADR-0052, not a servability one.
