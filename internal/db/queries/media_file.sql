-- CRUD for media_file + the DERIVED OWNERSHIP query (ADR-0009) + the
-- scanner queries: content_hash dedupe, re-find (rename/move) and
-- missing marking per datasource.
-- Comments in ASCII and explicit columns -- see the note in entity.sql.

-- name: CriarMediaFile :one
INSERT INTO media_file (
    id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, library_source_id, version_label
) VALUES (
    ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
)
RETURNING id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label;

-- name: ObterMediaFile :one
SELECT id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label
FROM media_file
WHERE id = ?;

-- name: ObterMediaFilePorPath :one
-- Incremental scan: looks up the media_file already stored for this
-- SAME path (UNIQUE, indexed) BEFORE re-hashing/re-extracting mediainfo --
-- if mtime+size match what is already here, the scanner reuses content_hash/
-- mediainfo_json instead of reopening the file. sql.ErrNoRows for a new file
-- (never seen at this path).
SELECT id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label
FROM media_file
WHERE path = ?;

-- name: ObterMediaFilePorContentHash :one
-- Scanner dedupe: finds the file by content hash (stable across rename/move).
-- content_hash is NOT UNIQUE (a real collision is astronomical with the partial
-- hash), hence LIMIT 1. If found, the scanner updates the path instead of a new row.
SELECT id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label
FROM media_file
WHERE content_hash = ?
LIMIT 1;

-- name: ListarMediaFilesPorEntity :many
SELECT id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label
FROM media_file
WHERE entity_id = ?
ORDER BY created_at, id;

-- name: AtualizarMediaFileState :one
-- Lifecycle transition: marks present/missing and stamps last_seen.
UPDATE media_file
SET state = ?,
    last_seen = ?,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = ?
RETURNING id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label;

-- name: AtualizarMediaFileVisto :one
-- Re-find on a scan: the file was found by content_hash. Updates the path
-- (covers rename/move -- idempotent, does not create another row), the size/mtime,
-- goes back to present and stamps last_seen with the scan timestamp (used later to
-- decide who became missing). It also pins the origin source.
UPDATE media_file
SET path = ?,
    size = ?,
    mtime = ?,
    version_label = ?,
    state = 'present',
    last_seen = ?,
    library_source_id = ?,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = ?
RETURNING id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label;

-- name: AtualizarMediaFileConteudoMudou :one
-- The path already had a row, but the freshly computed content_hash does NOT match
-- it (file replaced/re-encoded in place, or the provider mtime/size
-- (e.g. rclone/Drive) drifted enough to invalidate the
-- short-circuit of ObterMediaFilePorPath -- see mediaFileInalteradoPorPath in
-- internal/scanner/scan.go). Without this query, gravarArquivo would fall into an INSERT
-- that hits the UNIQUE(path) of the existing row. Updates ALL the
-- fields derived from the content (hash/size/mtime/mediainfo/edition/part/
-- confidence), preserving id/entity_id -- same spirit as
-- AtualizarMediaFileVisto, but the trigger here is the PATH matching, not the hash.
UPDATE media_file
SET content_hash = ?,
    size = ?,
    mtime = ?,
    edition = ?,
    part_no = ?,
    version_label = ?,
    match_confidence = ?,
    mediainfo_json = ?,
    state = 'present',
    last_seen = ?,
    library_source_id = ?,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = ?
RETURNING id, entity_id, path, content_hash, size, mtime, edition, part_no,
    match_confidence, mediainfo_json, state, last_seen, created_at, updated_at, library_source_id, version_label;

-- name: MarcarMediaFilesNaoVistosMissing :execrows
-- Lifecycle closure (ADR-0012): when a COMPLETE scan finishes with the source
-- reachable, every 'present' media_file of that source whose last_seen is NOT the
-- stamp of this scan (that is, it was not reviewed) becomes 'missing'. The entity is
-- preserved; ownership drops. Scoping by library_source_id guarantees that an offline
-- datasource (which does not even reach here) does not affect files of other sources.
UPDATE media_file
SET state = 'missing',
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE library_source_id = ?
  AND state = 'present'
  AND last_seen IS NOT ?;

-- name: CollapseSupersededMissingMediaFiles :execrows
-- Substitution (ADR-0060): a 'missing' row whose SLOT already has a 'present'
-- row is deleted -- the file that arrived replaces the one that vanished
-- (re-encode, another release), it is not a second item. The slot of a linked
-- file is its junction link set (entity_id + kind, episodes and tracks); the
-- slot of a direct file is media_file.entity_id (movie, track). Version
-- identity is (version_label, part_no) normalized: different versions NEVER
-- substitute each other, because dropping one version and keeping another is
-- not a substitution (ADR-0050). A missing row with several links collapses
-- only when ONE present row covers ALL of them (a range file). Scoped to the
-- 'missing' rows of the scanned source.
DELETE FROM media_file
WHERE media_file.state = 'missing'
  AND media_file.library_source_id = ?
  AND EXISTS (
      SELECT 1
      FROM media_file p
      WHERE p.state = 'present'
        AND p.id <> media_file.id
        AND coalesce(p.version_label, '') = coalesce(media_file.version_label, '')
        AND coalesce(p.part_no, 0) = coalesce(media_file.part_no, 0)
        AND (
            (
                EXISTS (SELECT 1 FROM media_file_entity l WHERE l.media_file_id = media_file.id)
                AND NOT EXISTS (
                    SELECT 1 FROM media_file_entity l
                    WHERE l.media_file_id = media_file.id
                      AND NOT EXISTS (
                          SELECT 1 FROM media_file_entity q
                          WHERE q.media_file_id = p.id
                            AND q.entity_id = l.entity_id
                            AND q.kind = l.kind
                      )
                )
            )
            OR (
                NOT EXISTS (SELECT 1 FROM media_file_entity l WHERE l.media_file_id = media_file.id)
                AND p.entity_id = media_file.entity_id
            )
        )
  );

-- name: ListarMediaFilePathsPorFonte :many
-- Datasource path rebase: only the two columns the rename
-- needs (the rest of the row does not change). The caller swaps the PREFIX in
-- Go (strings.TrimPrefix) -- never SUBSTR/REPLACE in SQL, which would diverge on
-- paths with accents (SQLite counts codepoints, Go counts bytes).
SELECT id, path
FROM media_file
WHERE library_source_id = ?;

-- name: AtualizarMediaFilePath :exec
-- Writes the already rebased path (computed in Go) of ONE media_file. Does not touch
-- the rest of the row (content_hash/entity_id/state stay intact -- the physical file
-- is the SAME, only where it is mounted changed).
UPDATE media_file
SET path = ?,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = ?;

-- name: AtualizarMediaFileEntityID :exec
-- Repointing of orphan children: moves a
-- media_file from a DRAFT/orphan entity to the entity actually resolved
-- afterwards (track or series), also updating the match_confidence of the match
-- that resolved it. The old entity stays without media_file (ownership drops to
-- false, derived) and leaves the review queue without being deleted (principle 5).
UPDATE media_file
SET entity_id = ?,
    match_confidence = ?,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = ?;

-- name: ApagarMediaFile :exec
DELETE FROM media_file
WHERE id = ?;

-- name: ApagarMediaFilesPorFonte :exec
-- Deletes all files of a source (used when removing the datasource, 0035).
-- The media_file_entity cascade (migration 0009, ON DELETE CASCADE on
-- media_file_id) cleans the links along; the catalog entity is preserved.
DELETE FROM media_file
WHERE library_source_id = ?;

-- name: ListarMediaFilesPresentes :many
-- All 'present' media_file (of ANY entity) -- used by
-- EhPastaExclusiva (internal/localmedia) to decide whether a
-- folder has a single video (bare art name) or several (prefixed name).
-- Self-hosted library: full scan tolerated (same spirit as
-- montarPosseAgregada, internal/server/entities.go).
SELECT id, entity_id, path, state
FROM media_file
WHERE state = 'present';

-- name: ListarEntityIDsComMediaFilePresente :many
-- Eligible universe of the `midias_faltantes` job FOR MOVIE/TV
-- DIRECT: every entity that has at least one 'present' media_file pointing
-- its entity_id at it. For a SERIES, media_file.entity_id points at the SERIES (never
-- season/episode, see internal/scanner/serie.go gravarArquivoSerie) -- so
-- this query alone does not reach season/episode (their link is through the
-- media_file_entity junction, kind='tv_episode'). The caller
-- (ListarEntitiesComMediaFilePresente, internal/server/midias_
-- faltantes.go) combines the result of this query with
-- ListarSeasonIDsComEpisodioPresente/ListarEpisodeIDsComMediaFilePresente
-- below -- season still has no NFO of its own (stored in gravarNFOSeFaltante),
-- but episode became eligible (NFO) and season too (season
-- poster).
SELECT DISTINCT entity_id
FROM media_file
WHERE state = 'present'
ORDER BY entity_id;

-- name: ListarSeasonIDsComEpisodioPresente :many
-- Seasons eligible for the `midias_faltantes` job: every
-- season with at least one DESCENDANT episode with a 'present' media_file. The
-- series->season->episode link is entity_relation (kind='tv_episode', see
-- internal/enrich/serie.go relacaoEpisodio -- er.parent_id=season,
-- er.child_id=episode); the episode<->file link is the generic
-- media_file_entity junction (same kind, ADR-0021). Season still has no NFO of its own
-- (stored in gravarNFOSeFaltante) -- this query only enables the job to
-- materialize the season POSTER (season0N-poster.jpg) at the series root.
SELECT DISTINCT er.parent_id AS entity_id
FROM entity_relation er
WHERE er.kind = 'tv_episode'
  AND EXISTS (
      SELECT 1
      FROM media_file_entity mfe
      JOIN media_file mf ON mf.id = mfe.media_file_id
      WHERE mfe.entity_id = er.child_id
        AND mfe.kind = 'tv_episode'
        AND mf.state = 'present'
  )
ORDER BY entity_id;

-- name: ListarEpisodeIDsComMediaFilePresente :many
-- Episodes eligible for the `midias_faltantes` job: every
-- episode with a 'present' media_file linked through the generic
-- media_file_entity junction (kind='tv_episode') -- media_file.entity_id points at
-- the SERIES, never at the episode (see ListarEntityIDsComMediaFilePresente above),
-- so this query covers the path the other one does not reach. It enables the job to
-- write the episode NFO (kind already supported by nomeRaizNFO/raizEpisode,
-- it was just never reached); episode artwork (still) stays OUT
-- (kindsMidiasFaltantes does not gain still -- lazy/manual).
SELECT DISTINCT mfe.entity_id
FROM media_file_entity mfe
JOIN media_file mf ON mf.id = mfe.media_file_id
WHERE mfe.kind = 'tv_episode' AND mf.state = 'present'
ORDER BY mfe.entity_id;

-- name: ListarEntitiesMusicaComFaixaPossuida :many
-- Eligible universe of the `midias_faltantes` job FOR MUSIC: every entity
-- artist/album with at least one descendant (track, via artist->album->track or
-- album->track directly) with a 'present' media_file. For music, media_file.entity_id
-- ALWAYS points at the track (ADR-0027), never at the album/artist --
-- ListarEntityIDsComMediaFilePresente above never reaches artist/album, so it needs
-- the SAME recursive entity_relation tree already used by the `owned` field of the
-- listings (entity.sql, WITH RECURSIVE arvore) and by EntityTemPosseNaArvore above.
-- Without it, album cover/artist photo were never materialized by the job/toggle
-- of auto-download (they only covered movie/tv).
WITH RECURSIVE arvore(ancestor_id, descendant_id) AS (
    SELECT parent_id, child_id FROM entity_relation
    UNION
    SELECT a.ancestor_id, er.child_id FROM arvore a JOIN entity_relation er ON er.parent_id = a.descendant_id
)
SELECT DISTINCT e.id AS entity_id
FROM entity e
JOIN arvore t ON t.ancestor_id = e.id
JOIN media_file m ON m.entity_id = t.descendant_id AND m.state = 'present'
WHERE e.type IN ('artista', 'album')
ORDER BY entity_id;

-- name: ObterCaminhoDescendentePresente :one
-- Returns the path of ANY 'present' media_file that is a descendant (via the SAME
-- entity_relation tree) of the `entity_id` entity -- used by the discovery
-- of LOCAL artist/album artwork for music: the canonical folder of an
-- album is the directory of the track file; the artist's, one level up. Artist/
-- album NEVER has a DIRECT media_file (ADR-0027, only the track links), so only the
-- tree reaches it. sql.ErrNoRows when the entity has no owned descendant at all (it
-- should not happen for whoever came through ListarEntitiesMusicaComFaixaPossuida,
-- but the caller treats it as "nothing to do", not an error).
--
-- The recursion is ANCHORED AT THE ENTITY on purpose (issue #73): the previous shape
-- seeded the CTE with ALL of entity_relation (every pair, both directions) and filtered
-- by entity afterwards, so SQLite materialized the transitive closure of the whole tree
-- to answer a question about ONE album. Measured on the production database: 860 ms
-- before, 86 ms after -- and this query runs several times per album/artist, which was
-- 70 % of the whole `midias_faltantes` run.
WITH RECURSIVE arvore(descendant_id) AS (
    SELECT r.child_id FROM entity_relation r WHERE r.parent_id = sqlc.arg('entity_id')
    UNION
    SELECT er.child_id FROM arvore a JOIN entity_relation er ON er.parent_id = a.descendant_id
)
SELECT m.path
FROM arvore t
JOIN media_file m ON m.entity_id = t.descendant_id AND m.state = 'present'
LIMIT 1;

-- name: EntityTemPosse :one
-- DERIVED OWNERSHIP (ADR-0009): true if, and only if, there is at least one
-- 'present' media_file for the entity. Ownership is NOT a column (a generated column
-- cannot see another table) -- it is computed here.
SELECT EXISTS (
    SELECT 1 FROM media_file
    WHERE entity_id = ? AND state = 'present'
) AS tem_posse;

-- name: EntityTemPosseNaArvore :one
-- DERIVED OWNERSHIP in the DESCENDANT tree: true if there is a
-- 'present' media_file in ANY descendant of this entity via entity_relation, at
-- any depth -- covers artist->album->track (ADR-0027: media_file.entity_id
-- only points at the track, never at the album/artist). Same transitive closure CTE
-- already used by the listings (entity.sql, ObterEntityCard/ListarEntityCards*), here
-- isolated because each sqlc query compiles its own WITH RECURSIVE. Used by the single
-- detail (resolverEntity, internal/server/entities.go) to complete the resolver's Owned
-- when EntityTemPosse (DIRECT file) is false -- without this, music artist/album
-- always showed owned=false in the detail even with a track owned (the listings had
-- already been fixed before; the detail used a separate path, ListarMediaFilesPorEntity,
-- which never descends the tree).
--
-- Anchored at the entity for the same reason as ObterCaminhoDescendentePresente (issue
-- #73): this runs on EVERY entity detail request, and the whole-tree seed cost ~860 ms
-- per request on the production database.
WITH RECURSIVE arvore(descendant_id) AS (
    SELECT r.child_id FROM entity_relation r WHERE r.parent_id = ?
    UNION
    SELECT er.child_id FROM arvore a JOIN entity_relation er ON er.parent_id = a.descendant_id
)
SELECT EXISTS (
    SELECT 1 FROM arvore t
    JOIN media_file m ON m.entity_id = t.descendant_id AND m.state = 'present'
) AS tem_posse;

-- name: ListarNomesPresentesNaPasta :many
-- The file names that sit DIRECTLY in one folder (issue #96). resolverDestino needs more
-- than a count: the exclusivity rule must ignore extra material (a movie plus its trailer
-- is still the movie's own folder), and only the names can tell one from the other.
--
-- Same indexed range scan as ContarMediaFilesPresentesNaPasta (prefixo = "dir/",
-- prefixo_fim = "dir0", because '0' is the byte after '/'), with a LIMIT so one pathological
-- folder cannot turn a per-entity read into a library scan. A folder with more than 100-odd
-- videos is already not exclusive, so the answer cannot change beyond that point.
SELECT path
FROM media_file
WHERE state = 'present'
  AND path >= sqlc.arg(prefixo)
  AND path < sqlc.arg(prefixo_fim)
  AND instr(substr(path, length(sqlc.arg(prefixo)) + 1), '/') = 0
LIMIT 200;

-- name: ContarMediaFilesPresentesNaPasta :one
-- Answers "does this folder hold exactly one present media file?" for ONE folder, which is
-- the only thing resolverDestino needed from the whole library (issue #73).
--
-- It replaced ListarMediaFilesPresentes there: that query loaded all 20.075 present rows
-- into Go structs, took ~150 ms, and resolverDestino runs 2 to 5 times per entity -- about
-- 50.000 full scans of the table in one midias_faltantes run.
--
-- The range `path >= prefixo AND path < prefixo_fim` (prefixo = "dir/", prefixo_fim =
-- "dir0", because '0' is the byte after '/') uses the UNIQUE index on path as a range scan.
-- `instr(substr(path, ...), '/') = 0` then keeps only the files DIRECTLY inside the folder,
-- which is what filepath.Dir(path) == dir meant. The LIMIT 2 stops at the second hit: the
-- answer is a boolean, not a number.
SELECT count(*) FROM (
    SELECT 1
    FROM media_file
    WHERE state = 'present'
      AND path >= sqlc.arg(prefixo)
      AND path < sqlc.arg(prefixo_fim)
      AND instr(substr(path, length(sqlc.arg(prefixo)) + 1), '/') = 0
    LIMIT 2
);

-- name: ContarMediaFilesEmEstadoMissing :one
-- Informative count for the midias_faltantes job summary: a 'missing'
-- media_file is a sign of instability of the remote mount
-- (rclone/gdrive), which may have silently excluded some entity from
-- the eligible universe of that execution (ListarEntityIDsComMediaFilePresente
-- requires state='present'). Read only, it changes no behavior.
SELECT COUNT(*) FROM media_file WHERE state = 'missing';

-- name: ObterMediaFileDoEpisodio :one
-- The 'present' media_file of ONE episode, through the media_file_entity junction
-- (media_file.entity_id points at the SERIES, never at the episode -- ADR-0021). It is the
-- FILE that owns the .nfo: Kodi names the episode NFO after the video, so the writer needs
-- the file, not the entity (issue #80).
SELECT mf.id, mf.path
FROM media_file_entity mfe
JOIN media_file mf ON mf.id = mfe.media_file_id
WHERE mfe.entity_id = sqlc.arg('entity_id')
  AND mfe.kind = 'tv_episode'
  AND mf.state = 'present'
ORDER BY mfe.ordinal, mf.path
LIMIT 1;

-- name: ListarEpisodiosDoMediaFile :many
-- Every episode that lives in ONE video file, with the season/episode numbers taken from the
-- entity_relation tree (series->season sort_index = season number, season->episode
-- sort_index = episode number, ADR-0021). A multi-episode file (S02E01-E02-E03) has one
-- entity per episode and therefore ONE .nfo shared by all of them: the document needs one
-- <episodedetails> block per row (Kodi/Jellyfin convention, issue #80). 0 means "no number
-- in the tree" (a special without a season/episode link).
SELECT mfe.entity_id AS id,
       COALESCE(ep_rel.sort_index, 0) AS episodio,
       COALESCE(se_rel.sort_index, 0) AS temporada
FROM media_file_entity mfe
LEFT JOIN entity_relation ep_rel ON ep_rel.child_id = mfe.entity_id AND ep_rel.kind = 'tv_episode'
LEFT JOIN entity_relation se_rel ON se_rel.child_id = ep_rel.parent_id AND se_rel.kind = 'tv_season'
WHERE mfe.media_file_id = sqlc.arg('media_file_id')
ORDER BY mfe.ordinal, episodio, mfe.entity_id;

-- name: ContarArquivosDaSerie :one
-- How many PRESENT video files belong to a SERIES: the ones linked to an episode that hangs on
-- the series, or on one of its seasons (series -> season -> episode, ADR-0021), plus a file linked
-- straight to the series through the legacy column. It is the "size of the folder" the identity
-- match compares against: an entry with 3 episodes cannot host 26 files, and telling that apart
-- from a legitimate partial library is the whole point of the shape gate (ADR-0046).
--
-- Not recursive on purpose: the tree this app builds has exactly these two levels (see ADR-0021),
-- and a recursive CTE inside a counting SELECT keeps the sqlc parser unhappy for no gain.
SELECT count(DISTINCT mf.id) AS total
FROM media_file mf
WHERE mf.state = 'present'
  AND (
      mf.entity_id = sqlc.arg('id')
      OR mf.id IN (
          SELECT mfe.media_file_id
          FROM media_file_entity mfe
          JOIN entity_relation r ON r.child_id = mfe.entity_id
          WHERE r.parent_id = sqlc.arg('id')
             OR r.parent_id IN (SELECT s.child_id FROM entity_relation s WHERE s.parent_id = sqlc.arg('id'))
      )
  );

-- name: ObterCaminhoDeArquivoDaSerie :one
-- The path of ONE present file of the series tree (episode hanging on the series or on one of its
-- seasons). It exists because a SERIES has no media_file of its own in production: the files hang
-- on the episodes (measured 23/nov/2026: 1,240 episodes carrying a file in the link table and 0 in
-- the legacy column), so ListarMediaFilesPorEntity(serie) comes out empty and any derivation of the
-- FOLDER NAME from a file needs this. sql.ErrNoRows when the tree holds no present file.
SELECT mf.path
FROM media_file mf
WHERE mf.state = 'present'
  AND mf.id IN (
      SELECT mfe.media_file_id
      FROM media_file_entity mfe
      JOIN entity_relation r ON r.child_id = mfe.entity_id
      WHERE r.parent_id = sqlc.arg('id')
         OR r.parent_id IN (SELECT s.child_id FROM entity_relation s WHERE s.parent_id = sqlc.arg('id'))
  )
ORDER BY mf.path
LIMIT 1;

-- name: ApagarMediaFilePorPathDaFonte :execrows
-- "Forget this file" (issue #139): removes the media_file row that occupies a
-- path inside ONE source, so the next scan inserts a clean row for whatever is on
-- disk now. A row pointing at a path is a CACHE of the disk state, not owner
-- data, and only the owner's own action reaches this query -- no job calls it.
-- The media_file_entity cascade (0009) cleans the links; the entities remain.
DELETE FROM media_file
WHERE library_source_id = ? AND path = ?;
