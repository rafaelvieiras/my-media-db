# 0049 — A file the catalog cannot accept does not abort the scan

Status: accepted (30/nov/2026) · Issue: [#139](https://github.com/rafaelvieiras/my-media-db/issues/139)

## Context

A scan of a series library stopped part-way and never finished. Every retry froze at the same
`files_seen`, the library's `last_scan` was never stamped (so the screen showed a stale but
"online" library) and the only trace was an in-memory `last_error` that a container restart
erased. Two production libraries were stuck that way: `/media/videos/Series` at 2875 of 4348 files
since 30/nov, and `/media/antigo/Videos/Documentarios` at 175 of 345 since 25/nov. The error was
`SQLITE_CONSTRAINT_UNIQUE on media_file.path`.

Two defects met. The first was local: `upsertMediaFileSerie` looked the row up **only** by
`content_hash` and then INSERTed, while `media_file.path` is UNIQUE — a path that changed content
(or two rows sharing one content) made the INSERT collide. The movie flow (`match.go`) and the
music flow (`musica.go`) already fell back to `ObterMediaFilePorPath`; the series flow, the only
one that writes several files per entity, did not.

The second was the shape of the failure: one error inside the batch of 25 rolled the batch back
**and returned up**, so `executarScan` left before closing the lifecycle. One file took the whole
library down, and there was no place where the owner could see which file it was.

## Decision

**A file is the unit of failure. A library is not.**

1. **The path is the identity of a `media_file` row.** The lookup now asks the path first and the
   content hash second: path + same hash = unchanged file; path + different hash = content
   replaced in place (updated preserving id/entity, and preserving `edition`/`part_no`, which the
   series flow never writes); path unknown + hash known = rename, the row follows; neither = new
   file. No branch reaches a raw INSERT over an occupied path. This mirrors the movie and music
   flows instead of inventing a third rule.
2. **Per-file isolation.** When the batch transaction fails, it is rolled back and rewritten file
   by file in its own transactions, on a copy of the run with **empty caches** — the ids the
   aborted batch memoized were never committed, so reusing them would only turn one failure into a
   foreign key failure. Only a transaction-level error (no write connection, cancelled context)
   still stops the scan.
3. **The failure is reported, and it survives a restart.** Every file that does not enter the
   catalog — unreadable facts, or a write that failed — becomes one `error` event in the persisted
   trail of the queue item (ADR-0040), which is what `GET /api/v1/library/{id}/scan/problems`
   reads, plus the `failed` counter of the scan status. The run itself ends as **success** and
   stamps `last_scan`: a scan that indexed 4347 of 4348 files did its job.
4. **The owner can free a path without touching SQLite.** `POST /api/v1/library/{id}/scan/forget`
   drops the `media_file` row that occupies a path inside that library (and the
   `media_file_entity` links cascade away) so the next scan inserts a clean row. A row that points
   at a path is a cache of the disk state, not owner data — the entity, its overrides and its
   artwork stay. The path must live inside the source; anything else is refused.

The pre-pass that would mark every nonexistent path `missing` before walking was **not**
implemented: it does not prevent this class (the collision was a path that exists with a different
content), and a complete walk already marks the unseen files `missing` when it closes the
lifecycle.

## Consequences

- A rename, an in-place re-encode or a leftover row from an aborted run no longer stops a scan. The
  two stuck libraries are the regression test, driven end to end by
  `TestScanSerieSobreviveTrocaDeNomes`.
- The batch fast path is unchanged; the per-file retry only pays when something fails.
- The report is bounded by the trail cap (200 events per item), so a pathological library answers
  with its most recent problems, newest first. A dedicated table was not created for it; the
  observability layer of the queue already had the shape.
- Deleting the `media_file` row is the only deletion here, and only the owner triggers it. The
  catalog is not repaired automatically: the scan that follows rebuilds the row.
- Related: [ADR-0010](0010-sqlite-wal-concurrency-single-writer.md) (short batches), [ADR-0012](0012-non-destructive-lifecycle.md)
  (`missing` lifecycle), [ADR-0040](0040-queue-observability.md) (the trail this report reads).
