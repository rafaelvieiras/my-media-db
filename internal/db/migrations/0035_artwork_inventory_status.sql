-- Artwork inventory status and dedicated sweep job (ADR-0064).
--
-- +goose Up
-- The artwork inventory used to share `last_external_match_attempt_at` with the
-- metadata match attempts, so "never checked for artwork" was indistinguishable
-- from "never matched" and the sweep could burn the metadata retry window. These
-- two columns record the artwork check independently: when it happened and what
-- came out of it (`found`, `empty`, or `error`).
ALTER TABLE entity ADD COLUMN artwork_checked_at TEXT;
ALTER TABLE entity ADD COLUMN artwork_status TEXT
    CHECK (artwork_status IS NULL OR artwork_status IN ('found', 'empty', 'error'));

-- Dedicated artwork sweep job, enabled by default: it runs after the (now much
-- faster) library health job at 04:00 and before midias_faltantes at 05:00.
-- next_run_at is seeded to the next 04:30 UTC (today when the migration runs
-- before 04:30 UTC, tomorrow otherwise): the scheduler query requires
-- next_run_at <= now, so a NULL here would leave the job unschedulable.
INSERT INTO job_definition (id, nome, descricao, enabled, schedule_cron, config_json, next_run_at)
VALUES (
    'artwork_sweep',
    'Artwork inventory sweep',
    'Fetches the artwork inventory of identified entities that are due for a check, using the active artwork providers for each entity type.',
    1,
    '30 4 * * *',
    '{}',
    CASE
        WHEN strftime('%H:%M', 'now') < '04:30'
            THEN strftime('%Y-%m-%dT04:30:00Z', 'now')
        ELSE strftime('%Y-%m-%dT04:30:00Z', 'now', '+1 day')
    END
);

-- +goose Down
DELETE FROM job_definition WHERE id = 'artwork_sweep';
ALTER TABLE entity DROP COLUMN artwork_status;
ALTER TABLE entity DROP COLUMN artwork_checked_at;
