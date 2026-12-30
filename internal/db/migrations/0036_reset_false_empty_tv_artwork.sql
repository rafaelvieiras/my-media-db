-- Reset false-empty TV artwork checks (artwork inventory follow-up).
--
-- +goose Up
-- A TV entity without a usable tvdb id cannot be queried on fanart.tv, which
-- requires the TVDB id. The previous sweep marked those entities empty even
-- though no provider could be queried. Clear the false empty status so the
-- next sweep can recover the tvdb cross-id from cached TMDB detail and fetch
-- the real artwork. Rows with a tvdb keep their status.
UPDATE entity
SET artwork_checked_at = NULL,
    artwork_status = NULL
WHERE type = 'tv'
  AND artwork_status = 'empty'
  AND COALESCE(TRIM(external_id_tvdb), '') = '';

-- +goose Down
-- Data-only repair: restoring the false empty rows would reintroduce the bug.
SELECT 1;
