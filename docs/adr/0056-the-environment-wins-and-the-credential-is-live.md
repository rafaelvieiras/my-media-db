# 0056 — The environment wins, and the credential is live

Status: accepted (2026-12-13)

## Context

[ADR-0023](0023-integration-config-through-the-ui-wins-over-env.md) made every provider
credential configurable through the Integrations screen, with the **database winning** over
the environment variable. Two problems showed up in practice, both reported by the owner:

1. **The value was frozen at boot.** `provedoresReais` (`cmd/mymediadb/main.go`) resolved
   each credential once, built the clients with it, and — worse — only REGISTERED a
   provider when its key was non-empty. Pasting the fanart.tv key in the screen therefore
   changed nothing until the container was recreated, and clearing a key did not turn the
   provider off at all.
2. **The database silently shadowed the deployment.** An operator who defines the key in
   the container environment (the normal case for a homelab: the secret lives in the
   compose file, not in the application database) would save a key in the screen and see
   nothing change, with no explanation anywhere.

## Decision

1. **The environment wins.** Precedence is now `environment variable → database → absent`
   (the inverse of ADR-0023 on this point; everything else of ADR-0023 stands). The
   deployment is the machine's truth; the database is the convenience for a machine with no
   environment (a local run, a test, an operator who prefers the screen).

2. **The screen says when it is being ignored.** `GET/PUT /integrations/{slug}` reports
   `sobrescrito_pelo_ambiente: true` on a field that BOTH sources define, and the form
   renders it as a warning ("what you save here is ignored: the `MYMEDIADB_…` environment
   variable defines this key"). Silence was the actual defect — not the precedence.

3. **The credential is LIVE.** Every provider is registered UNCONDITIONALLY and receives a
   credential SOURCE (`ComFonteDeCredencial`) resolved on each call. Consequences:
   - a key saved in the screen works on the next request, with no restart;
   - a provider that boots without a key still exists, and answers "nothing" (no request
     leaves the process) instead of being absent from the registry forever;
   - a missing credential is never an error: `Buscar` returns no candidates and
     `BuscarArtes` returns no artwork, so a search or a sweep degrades instead of failing.
   The TVDB JWT cache is keyed by the credential it was obtained with, so rotating the key
   invalidates the token instead of authenticating with the previous one.

4. **What still needs a restart:** nothing in the credential path. Any future setting that
   changes the SHAPE of a provider (a different base URL, a new client) would, and must say
   so in its own help text.

## Consequences

- An operator edits the environment and the screen agrees with it instead of fighting it.
- Pasting a key in the screen works immediately; the success message says "applies on the
  next request", not "restart the server".
- A deployment with the key in the environment and a stale value in the database shows the
  warning instead of quietly using the wrong one.
- Cost: one `integration_config` read per provider call. It is a single indexed row on the
  read pool, already cached by SQLite; measured on the sweep path it is negligible next to
  the HTTP request that follows it.
- Non-goal: per-field precedence mixing (e.g. env for secrets, database for the rest). One
  rule for every field keeps the screen's warning unambiguous.
