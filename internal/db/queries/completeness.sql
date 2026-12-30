-- Queries for the batch recalculation of catalog completeness
-- (RecalcularCompletudeCatalogacao, internal/server/completeness_recalc.go).
-- The sweep evaluates and persists only the entity types present in the configured
-- catalog completeness ruler, and cleans up cached rows that no longer match an
-- active configured entity (types that left the ruler, entities that became drafts,
-- or orphan rows).

-- name: ListNonDraftEntitiesByType :many
-- Paged sweep for ONE configured entity type. Returns only the columns the sweep needs
-- (id, type, title): the resolver reloads the full entity by id, so shipping every
-- entity column here would be waste. Stable order for LIMIT/OFFSET paging.
SELECT id, type, title
FROM entity
WHERE type = ? AND status != 'draft'
ORDER BY created_at DESC, id
LIMIT ? OFFSET ?;

-- name: CountNonDraftEntitiesByType :one
-- Denominator of the progress bar for ONE configured type: the sweep reports position
-- over the non-draft entities of the types present in the catalog completeness settings.
SELECT COUNT(*) AS total FROM entity WHERE type = ? AND status != 'draft';

-- name: DeleteStaleEntityCatalogCompleteness :exec
-- Removes cached catalog completeness rows that no longer correspond to a non-draft
-- entity of a configured type: rows of a type removed from the ruler, rows of an
-- entity that became a draft, and orphan rows whose entity no longer exists. Any such
-- row would keep showing a stale cached result (for example an old incomplete badge)
-- in the listing, which reads entity_catalog_completeness through a LEFT JOIN.
DELETE FROM entity_catalog_completeness
WHERE entity_id NOT IN (
    SELECT id FROM entity
    WHERE status != 'draft'
      AND type IN (sqlc.slice('configured_types'))
);

-- name: DeleteAllEntityCatalogCompleteness :exec
-- Removes every cached catalog completeness row. Used when the configured ruler has no
-- types at all: the slice-based stale cleanup above cannot express NOT IN with an empty
-- list.
DELETE FROM entity_catalog_completeness;
