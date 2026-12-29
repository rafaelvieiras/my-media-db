# 0060 — A missing file superseded in the same slot is dropped

Status: accepted (2026-12-29)

## Context

A file that disappears from disk becomes `missing` and its record is kept with `last_seen`
(MD5, ADR-0012): the entity is preserved, ownership drops and the row is reversible if the
file returns. The scanner already re-finds a file that was MOVED or RENAMED with the same
content: `ObterMediaFilePorContentHash` finds the row and `reencontrar` updates its path,
keeping row and entity (`internal/scanner/match.go`, `internal/scanner/serie.go`,
`internal/scanner/musica.go`).

Measured in production (29/dez/2026): **509 `media_file` rows in state `missing`**, all with
`last_seen` 2026-12-22, across 14 entities (the largest: 89, 84, 83, 63, 44). The data says
what they are:

- only **2 of 509** have a `present` row with the same `content_hash` — a duplicate-content
  pair in two different episodes of the same show (S01E01 ≡ S01E02, S01E09 ≡ S01E11); zero
  share a hash across entities. The move/rename case did not leak rows.
- the other **507** are files replaced by a different release or re-encode: the content
  changed, so the new file has a different `content_hash` and gets a row of its own; the old
  row is marked `missing` and **nothing ever removes it**.

Consequences of the accumulation: `file_count` counts present and missing by design
(`internal/db/queries/entity.sql`), the daily sweep only prints the count, and the rows grow
with every library reorganization.

Alternatives considered: age retention (delete missing rows older than N days) was rejected
because time does not prove a substitution happened; hiding `missing` in the UI was rejected
because the count in the database would still lie.

## Decision

At the end of a COMPLETE scan, after the not-seen files of the source are marked `missing`,
**a missing row whose SLOT already has a `present` row is deleted** (`CollapseSupersededMissingMediaFiles`).

1. **Slot of a linked file** (junction `media_file_entity`, e.g. `tv_episode` for an episode):
   the set of `(entity_id, kind)` links. A missing file collapses only when ONE present row
   covers ALL of its links — a range file (E01–E03) is not replaced by a file covering only
   E01.
2. **Slot of a direct file** (`media_file.entity_id`, the movie and the track): the entity
   itself.
3. **Version identity is `(version_label, part_no)`**, normalized (NULL as empty/0). A
   different label or part never substitutes: deleting one version (1080p) while keeping
   another (2160p) is NOT a substitution (ADR-0050). A file without a label is the plain
   file of its slot.
4. **Scope is the scanned source** (`library_source_id`), and the closure runs only when the
   walk was complete — the same condition that marks `missing` today.

The entity, its identity and the owner's work are untouched: only the stale `media_file` row
(and its junction links, by cascade) is removed. A missing row with no present substitute
stays `missing` — e.g. an episode that was not replaced, or a duplicate content that lives
under another episode.

## Consequences

- A replaced file leaves one row, the present one; `file_count` stops carrying ghosts of
  replaced releases.
- Measured on the production snapshot: 500 of the 509 rows would collapse on the next
  complete scan of their sources; 9 stay (no present file in the same slot: an unreplaced
  episode, five episodes of one show without a corresponding new file, two duplicate-content
  pairs, one missing episode).
- The `missing` state keeps its meaning (MD5): file gone, entity preserved, reversible — a
  file that returns is re-linked to the same entity by the normal scan path.
- The file that collapses is gone from the catalog history: the row carried no ownership,
  no content and no identity, only the fact that a file once existed at that path.
