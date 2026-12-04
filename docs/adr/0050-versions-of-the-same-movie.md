# 0050 — Versions of the same movie: a label from the disk, an order from the reader

Status: accepted (04/dec/2026)

## Context

A movie can exist in more than one file in the same folder — a 4K copy and a 1080p one, a
theatrical cut and a director's cut. The Jellyfin standard has a convention for that (row 8 of the
index in #147):

> same folder, file name **starting exactly with the folder name**, the label after `-`, `.`, `_` or
> `[ ]`; sorted by resolution descending, otherwise alphabetically; the first one is the default.

The catalog had nothing of it. `media_file` stored `edition` and `part_no`, filled by the scanner
from the name, and **nothing read them**: nothing grouped two files as one movie, nothing ordered
them, nothing carried the label. The only place "2160p" survived was the raw path.

Measured on production (schema 31, 03/dec/2026): `edition` on **12** rows (`Theatrical`,
`REMASTERED`, `Extended`, `EXTENDED` — two spellings of the same cut), `part_no` on **0**; of the
1 532 entities with more than one present `media_file`, 718 pairs are TV entities whose files are
episodes, and **1** is a movie with two files in one folder. The gap was a matter of correctness,
not of volume.

## Decision

**A version is a property of the file, not an entity.** Two files in one folder are one movie —
`entity_relation` with two entities would break the catalog's own principle.

**The label is read from the name and STORED; the rank is NOT stored.**

1. `naming.VersaoDoArquivo(folder, name)` reads the label (pure, no I/O). The scanner is what
   decides that a label is really a version, because it holds the whole name parsed: a label that
   is an EXTRA (`- trailer`, `localmedia.ExtraWords`) or a PART (`- CD1`, already `PartNo`) is not a
   version of the work.
2. The scanner stores it in `media_file.version_label` (migration 0032). A column, not a read-time
   derivation, because "is this a version?" needs the **library root**: a loose file at the root of
   a source is not a version of a folder that happens to be called like the source. The scanner
   knows the root; a reader of `path` alone does not.
3. Rank, total and "default version" are **derived on every read** (`internal/server/versoes.go`):
   resolution descending (from the stored mediainfo), then alphabetically, first one is the
   default. A stored rank goes stale the moment a copy is added or removed, and the order has
   exactly one source: the rows themselves.

**The label never goes into `edition`.** `edition` is catalog data — the cut a provider declares.
A disk-derived label written there would put two sources in one column (issue #94).

**The NFO does not change.** Kodi has no Jellyfin version model; the only hook would be `<edition>`,
which already means the cut. Multi-version is a concept of this catalog and of its API.

**A version does not participate in the naming authority.** `localmedia.ArquivoMaisAntigo` (the
oldest non-extra file) still decides which file names the artwork on disk — otherwise adding a 4K
copy would rename the artwork that is already there (#96 in reverse).

## Consequences

`GET /api/v1/entities/{id}/files` answers `version_label`, `version_rank`, `version_total` and
`is_default_version`, and the entity screen reads them as one movie in N versions instead of N
unrelated file rows. The scan keeps one row per file, as always: a version is a reading of the
collection, not a new kind of row.

What this does **not** solve: parts (`part_no`, `cd1`) still have no consumer, and a part is a
different question — one movie split across files that must be joined, not two complete
alternatives. Tracked separately (#147 row 10). A version of an EPISODE is also out of scope here
(#148).
