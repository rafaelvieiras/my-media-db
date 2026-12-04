-- +goose Up
-- Migration 0032 (issue #152, ADR-0050): the same movie can exist in more than one file.
--
-- The catalog has always stored one `media_file` per file, and a movie folder with two files
-- already produces two rows under one `entity`. What it never did was SAY that they are the same
-- movie in two versions: nothing grouped them, nothing ordered them and nothing carried the label,
-- so the only place "2160p" survived was the raw path.
--
-- `version_label` is the label the file name states, following the Jellyfin convention (#147 row 8):
-- the file name starts with the FOLDER name, and what comes after it -- after `-`, `.`, `_` or
-- `[ ]` -- is the label. `naming.VersaoDoArquivo` reads it; the scanner stores it.
--
-- Why a column and not a read-time derivation: the raw `path` also holds the name, but "is this a
-- version?" needs the LIBRARY ROOT -- a loose file at the root of a source is not a version of a
-- folder called like the source. The scanner knows the root; a reader of `path` alone does not.
--
-- Why NOT `edition`: `edition` is catalog data (the cut a provider says it is -- "Director's Cut",
-- "Theatrical"). A disk-derived label written there would put two sources in one column (issue #94).
--
-- Rank and "default version" are NOT columns: they are derived when the list is read, because a
-- stored rank goes stale the moment a copy is added or removed. The order is the standard's own
-- (resolution descending, then alphabetically, first is the default).
ALTER TABLE media_file ADD COLUMN version_label TEXT;

-- +goose Down
ALTER TABLE media_file DROP COLUMN version_label;
