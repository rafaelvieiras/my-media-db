# 0054 — The artwork lives inside one library source

Status: accepted (06/dec/2026)

## Context

Materializing artwork and NFO needs a destination: the folder of the work inside the real
library. `localmedia.DiretorioDestino` answers it with the **common path prefix** of the folders
of every present `media_file` of the target, and the series-root rule (ADR-0021) fixes the
season-folder case on top of it. For a work confined to one tree that is exactly right.

The library, however, is not one tree. Two shares hold video (`/media/videos/...`, the current
one, and `/media/antigo/Videos/...`, the legacy one), and three entities legitimately live in
both — the same work catalogued twice, which the catalog accepts (a `media_file` row per copy).
Measured on 06/dec/2026: `Beavis & Butt-Head` has 302 files under
`/media/antigo/Videos/Seriados/Beavis & Butt-Head/` and 12 under `/media/videos/Series/`.

The common prefix of those two folders is `/media` — the **mount root**, the folder that
contains the three shares and belongs to the image. The prefix is *above* every library source,
so:

- `VerificarGravavel` correctly refused it (`permission denied`), and the entity failed on every
  run of the `midias_faltantes` job;
- the reason the owner read was "permission denied" on `/media`, which describes a mount
  permission problem — not the real one, which is "this work's files are in two trees, and a
  single `poster.jpg` cannot go in two folders".

The run of 06/dec/2026 counted **13 failures, all with destination exactly `"/media"`**: one
series, its 10 seasons (a season resolves its destination through the series), and two entities
that at the time still had files under both trees (`Mortal Kombat`, `Halloween`, both repaired by
hand the same morning).

A prefix is a **geometric** answer to a question that is not geometric: it is above every source
whenever the work spans two of them, and the further apart the trees are, the higher — and less
meaningful — the answer becomes.

The same prefix rule had a second, quieter failure. Two works **merged by mistake** into one
entity have files in two sibling folders of the SAME source, so the prefix is the source root —
which is writable, and the writer used it. Measured on the same server, 06/dec/2026: 6 files
(`poster.jpg`, `fanart.jpg`, `season01..03-poster.jpg`, `tvshow.nfo`) in
`/media/videos/Series Infantis`, and 9 in `/media/videos` (the share root, above every source),
both left by entities whose files spanned two folders. Twelve entities of the catalog still have
that shape today (wrong merges such as "Loucademia de Polícia 4" holding files of parts 4 and 6).

## Decision

**The destination has to sit inside ONE library source, and the source is the one holding the
file that names the artwork.**

1. **The source list is an input.** `DiretorioDestino` receives the registered `library_source`
   roots (`server.raizesDeBiblioteca`). The rule lives in `localmedia` as a pure function so it
   can be tested without a database or a disk.
2. **Prefix inside a source → unchanged.** When the common prefix is inside exactly one source,
   nothing changes: the prefix (plus the series-root bump for `tv`/`season`) is the destination.
   The longest source wins, so a source registered inside another one answers for its own tree.
3. **Prefix above every source → reduce to the primary one.** The work lives in more than one
   tree; the destination is recomputed with only the files inside the source of the **oldest
   present `media_file`** — the same file `resolverDestino` already uses to name the assets
   (`NomeBaseVideo`), so name and folder come from the same file. This is the invariant that
   makes the choice deterministic and explainable: *the artwork is named after a file and lives
   next to it*.
4. **A destination that belongs to no source is an ERROR** (`ErrDestinoForaDaBiblioteca`), never
   a silent no-op: the library says the file exists and no source claims it (a share removed from
   the configuration while its files stayed behind). The message carries the computed folder, the
   file it came from and the sources compared — and the job summary adds the work's title, so the
   owner reads "work + folder", not "permission denied on the mount". The HTTP layer answers
   `409 destino_fora_da_biblioteca`.
5. **A destination that IS a source root is an ERROR too** (`ErrDestinoEhRaizDaFonte`,
   `409 destino_na_raiz_da_fonte`) — with one exception. The root of a library is not a work's
   folder; it is where the prefix lands when an entity mixes files from two sibling folders, a
   catalog problem the message names instead of painting the library root with one work's
   artwork. The exception is the **flat library**: when the files themselves live in the root
   (`Movie (1999).mkv` after `Movie (1998).mkv`), the root IS the work's folder and the artwork
   belongs next to the video. The two cases are told apart by the directories the prefix came
   from, never by the shape of the path — and the check runs AFTER the season bump, so a source
   registered on a season or series folder is caught too.
6. **No source list → the old rule, untouched.** An empty list means the caller could not read
   the sources (database unavailable); a degraded configuration must not start refusing every
   folder of the library.

Out of scope, deliberately: **writing the same artwork into every source of a multi-source
work**. One artwork file belongs in one folder; duplicating the art across the two trees of the
same work is a separate decision (which duplicates the owner has been cleaning by hand, and it
would multiply every write by the number of copies). The work keeps its secondary tree without
artwork until the owner merges or removes it.

## Consequences

- The `midias_faltantes` job stops failing on a legitimate library shape: the 13 failures of
  06/dec/2026 become 0, and the artwork lands in the legacy folder of `Beavis & Butt-Head` — the
  one holding the oldest file, which is also the file that names `poster.jpg`.
- A destination can no longer be a folder that no library source owns: the class of bug where
  the app writes *above* the library (or refuses with an unrelated reason) is closed by an
  invariant, not by a list of known paths.
- `/media` shows up in a message only as the computed folder of a file that no source claims —
  with the sources listed next to it — or as a source root that an entity wrongly spans.
- The 12 entities that mix two folders of one source stop writing into the library root and start
  failing with the root and the file in the message: the wrong merge becomes visible in the job
  summary instead of quietly polluting the library.
- Multi-source works get their artwork in the primary tree only; the secondary copy keeps the
  bare video files. Merging the copies stays an owner decision (`#163` makes the two folders
  visible in the entity detail, one folder per source, so the choice is informed).
