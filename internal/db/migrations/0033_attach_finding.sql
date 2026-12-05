-- +goose Up
-- Migration 0033 (issue #155): the ATTACH FINDING.
--
-- The year became an invariant of the attach (ADR-0051), which closes the door where a
-- folder stating 1992 used to be attached to a 1964 series. Two shapes stay out of reach of
-- any year rule, though:
--
--   1. a folder that states NO year cannot contradict anything (a `Batman` folder with no
--      year against a catalogued *Batman* of 2004), and
--   2. two different works of the SAME year with similar titles (a live-action film and an
--      animated one, both 1995).
--
-- Runtime is not a valid divisor for the second shape: a director's cut is legitimately an
-- hour longer, so a runtime gate would reject correct versions. What is left is EVIDENCE: the
-- attach records that it had too little of it, and the owner sees the item in the review
-- queue. The attach is never undone here -- the finding says where to look.
--
-- One row per (entity, folder), replaced on a new attempt: only the latest scan says anything
-- about the folder as it is now. ON DELETE CASCADE: purging the entity purges the finding.
CREATE TABLE attach_finding (
    entity_id   TEXT NOT NULL REFERENCES entity(id) ON DELETE CASCADE,
    -- the folder the files of the attach live in (the folder is the authority, ADR-0021)
    dir         TEXT NOT NULL,
    -- 'pasta_sem_ano'      the folder states no year and the entity does (nothing contradicted
    --                      it because there was nothing to compare)
    -- 'obra_divergente'    the folder title and the entity title differ beyond the article
    --                      noise while the year does not separate them
    reason      TEXT NOT NULL,
    -- the numbers that explain the finding (folder year, entity year, similarity), so the
    -- owner does not have to re-measure; free text on purpose, never parsed
    detail      TEXT,
    first_seen  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    last_seen   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    -- how many scans have seen this folder in this state (a folder that keeps coming back
    -- unchanged is not noise: it means the resolution has no better answer)
    attempts    INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (entity_id, dir)
);

CREATE INDEX attach_finding_reason ON attach_finding(reason);

-- +goose Down
DROP INDEX attach_finding_reason;
DROP TABLE attach_finding;
