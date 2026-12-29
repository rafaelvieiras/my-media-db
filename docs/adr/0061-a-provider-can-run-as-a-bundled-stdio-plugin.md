# 0061 — A provider can run as a bundled stdio plugin (and is the only TMDB implementation when the flag is on)

Status: accepted (2026-12-29). Decision items 4–6 are superseded by
[ADR-0063](0063-tmdb-and-fanart-tv-are-bundled-plugins.md): TMDB is always a
bundled plugin and there is no in-process TMDB fallback.

## Context

Providers are in-process Go types registered in a `provider.Registry`
([ADR-0002](0002-priority-between-external-sources.md)). Moving a provider out of
that process — for crash isolation, an independent release or another language —
must not touch the resolver, the capability interfaces or the enrichment paths.
The working precedent is the stdio JSON-RPC stack of the Tinyfin project; gRPC or
`go-plugin` would add dependencies and a code generator to a binary that is
otherwise one file and one image.

The work was delivered in phases. Phase 1 added the generic JSON-RPC 2.0 stdio
contract and host (`internal/plugin`, `internal/provider/pluginwire`,
`internal/provider/pluginhost`). Phase 2 bundled the TMDB provider as the
multi-call subcommand `mymediadb plugin tmdb`, selected by the opt-in flag
`MYMEDIADB_TMDB_PLUGIN=1`. Two problems remained: (a) the flag only swapped the
search registry, while the codec registry
([ADR-0024](0024-external-cache-survives-without-a-live-provider.md)) still
registered an in-process TMDB client, so the same process ran two TMDB
implementations; (b) the risk that context-less pure parse methods
(`MapearDetalhe`, `Similares`, `TvdbIDDoDetalheSerie`), invoked at read time for
every `media_external` row, would cost too much over the pipe.

Cost was measured on 29/dez/2026 with real payloads from a production copy, 60
repetitions, cache hot: the parse pair adds +0.16 ms on a 2.8 KB payload, +3.2 ms
on an 82 KB payload and +9.8 ms on a 440 KB payload (first call with a cold cache:
+31.6 ms). Production endpoints with the flag on versus off: entity read
unchanged (108 ms), TMDB network search unchanged (160/380 ms), artwork worst
case +4–10 ms.

## Decision

1. **Contract:** newline-delimited JSON-RPC 2.0 over stdin/stdout. `initialize`
   returns `{name, version, protocol, capabilities}`; the capability list is the
   manifest of optional provider interfaces the plugin serves (no type assertion
   across the wire). Numeric ids, multiplexed and out-of-order responses, a
   `cancel` notification when the caller context ends, `shutdown` last. Logs go
   to stderr; stdout is protocol only.
2. **Live config:** `configure` is pushed after every `initialize` and re-pushed
   when the config digest changes. Secrets travel only over the pipe, never in
   argv, env or logs
   ([ADR-0056](0056-the-environment-wins-and-the-credential-is-live.md)). The
   child gets a minimal environment (`PATH`, `HOME`, `TZ`, `TMPDIR` plus proxy
   and TLS trust variables) with no `MYMEDIADB_*` entry.
3. **Error mapping:** `-32001` not found becomes `provider.ErrNaoEncontrado`
   (`errors.Is` works), `-32002` is a provider error, `-32010` a protocol
   mismatch, `-32011` a config error, `-32090` a host-synthesized transport
   fault. Secrets are redacted from messages crossing the wire. A 16 MiB line
   guard bounds a malformed payload.
4. **Default stays in-process:** `MYMEDIADB_TMDB_PLUGIN=1` swaps the TMDB
   implementation for the bundled subcommand; without it the in-process client is
   byte-for-byte unchanged. The fake-provider mode is untouched. No plugin
   manager, no external artifact, no new dependency (stdlib only).
5. **One host serves BOTH registries (phase 3):** with the flag on, the codec
   registry reuses the provider instance already registered for search
   (`codecProviders`), so cached-payload parse travels through the same plugin
   child. A name not registered for search gets an in-process client with an
   empty credential, keeping ADR-0024 true: the codec registry is always
   populated (outside the `MYMEDIADB_FAKE_PROVIDER=1` mode, where it is
   intentionally skipped), and `configure` with an empty credential is accepted,
   so the parse path never needs a key or the network. The child is closed on
   every boot exit path.
6. **Parse falls back in-process when the child cannot answer:** a plugin-backed
   `tmdb` in the codec registry is wrapped (`parseFallback`). The pure methods
   (`MapearDetalhe`, `Similares`, `TvdbIDDoDetalheSerie`) try the plugin first
   and answer with the in-process client on any failure, so a dead or unstartable
   child never makes cached TMDB data unreadable (ADR-0024). Live calls
   (`Buscar`, `BuscarDetalhe`) never fall back: the plugin remains their only
   implementation.
7. **Cost guard:** the handler caches pure mapping results in a bounded LRU (64
   entries, key = method + SHA-256 of the payload) with a 10 s call timeout. The
   payload still crosses the pipe on each call. In plugin mode each pure call
   also re-resolves the credential supplier (two SQLite reads plus the digest
   check) to keep the live credential rule of ADR-0056.

## Consequences

- A provider can move out of the process without touching the resolver, matching
  or enrichment; with the flag on the plugin is the only TMDB implementation
  (search, detail, parse, similar, cross IDs).
- The parse round trip is measurable only on large payloads; typical entity reads
  stay within noise (the production measurements above already include the
  per-call credential resolution). One extra child process (~13 MB RSS) runs
  while the flag is on.
- With the plugin child unavailable, read-time parse silently degrades to the
  in-process TMDB parser instead of losing the cached fields; live search/enrich
  keeps failing until the child recovers.
- Left out: no plugin discovery/manager, no third-party plugins, no sandbox
  beyond the container user (PUID/PGID), no runtime hot-swap of the plugin
  binary, and TheTVDB/fanart.tv remain in-process.
- Related: [ADR-0024](0024-external-cache-survives-without-a-live-provider.md),
  [ADR-0056](0056-the-environment-wins-and-the-credential-is-live.md),
  [ADR-0057](0057-ask-the-provider-only-about-the-types-it-serves.md).
