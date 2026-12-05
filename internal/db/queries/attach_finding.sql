-- Queries of the ATTACH FINDING (migration 0033, issue #155): the attach that happened with
-- too little evidence to be sure. It is not an error and not a decision -- it is a row the
-- review queue reads, so the owner knows where to look. Comments in ASCII, explicit columns.

-- name: UpsertAttachFinding :exec
-- One row per (entity, folder). A new scan REPLACES the evidence (detail may have changed: the
-- folder year, the titles) and increments `attempts`; `first_seen` is kept, because it answers
-- "since when is this folder in this state?".
INSERT INTO attach_finding (entity_id, dir, reason, detail)
VALUES (?, ?, ?, ?)
ON CONFLICT (entity_id, dir) DO UPDATE SET
    reason    = excluded.reason,
    detail    = excluded.detail,
    last_seen = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'),
    attempts  = attempts + 1;

-- name: DeletarAttachFinding :exec
-- The evidence stopped being missing (the folder gained a year, the identity was corrected, the
-- files moved): the row disappears. A finding is state, not a decision -- there is no dismissal.
DELETE FROM attach_finding WHERE entity_id = ? AND dir = ?;

-- name: DeletarAttachFindingsSemArquivos :exec
-- A finding names a FOLDER; when that folder no longer holds a 'present' file of the entity
-- (renamed, moved, deleted, the files re-anchored on the right identity), the row is stale and
-- goes. `substr(...) = dir || '/'` instead of LIKE on purpose: a folder name is data, and `%`
-- or `_` in it must not act as a wildcard.
DELETE FROM attach_finding AS af
WHERE af.entity_id = ?
  AND NOT EXISTS (
    SELECT 1 FROM media_file mf
    WHERE mf.entity_id = af.entity_id
      AND mf.state = 'present'
      AND substr(mf.path, 1, length(af.dir) + 1) = af.dir || '/'
  );

-- name: ListarAttachFindingsDoEntity :many
SELECT entity_id, dir, reason, detail, first_seen, last_seen, attempts
FROM attach_finding WHERE entity_id = ? ORDER BY dir;

-- name: ContarAttachFindings :one
SELECT count(*) FROM attach_finding;

-- name: DeletarAttachFindingDoMotivo :exec
-- Same as DeletarAttachFinding, but scoped by reason: the two reasons of the attach finding are
-- repaired by DIFFERENT owners (the scan fixes "the folder gained a year"; the repair pass fixes
-- "the folder and the entity now agree"), and one must never erase the other's evidence.
DELETE FROM attach_finding WHERE entity_id = ? AND dir = ? AND reason = ?;

-- name: ListarAttachFindingsPorMotivo :many
-- Every finding of one reason, for the pass that reconciles that reason against the disk and the
-- catalog. Small by construction (a finding is the exception, not the rule).
SELECT entity_id, dir, reason, detail, first_seen, last_seen, attempts
FROM attach_finding WHERE reason = ? ORDER BY entity_id, dir;
