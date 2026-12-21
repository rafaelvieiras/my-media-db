# 0058 — Recently added is the arrival of the file

Status: accepted (2026-12-21)

## Context

The home screen shows one "Adicionados recentemente" carousel per type (movie, tv,
artista). The rail queries `GET /api/v1/entities?type=<t>&owned=true&sort=-created_at&limit=10`,
and `-created_at` is `ORDER BY e.created_at DESC, e.id` — the moment the **entity row** was
created in the catalog, with the id (a random UUID) breaking ties.

An entity row is created when the work first enters the catalog: by a scan that drafts a
folder it cannot identify, or by an import that resolves it. That is NOT when a file
arrives in the library, and the two diverge all the time. Measured on production
(21/dez/2026):

| Work | `entity.created_at` | file first seen |
|---|---|---|
| `007 Contra GoldenEye` | 17/nov 14:03 | **10/dez 04:05** |
| `Resident Evil 3 - A Extinção` | 17/nov 14:20 | **25/nov 04:05** |
| `Mortal Kombat` (1995) | **06/dez 14:56** | 17/nov |

The rail led with `Mortal Kombat` while GoldenEye — the file that actually arrived last —
was nowhere near the front, because the work was already in the catalog (the same external
id, the same entity). Within one scan batch every item shares the same minute, so the
`e.id` tie-break orders them by a random UUID. On top of that the filter is only `owned`
(present file), so a `draft` still waiting in review shows up in the rail.

## Decision

1. **`-added_at` is a first-class sort** of `GET /api/v1/entities`: `ORDER BY` the
   `MAX(media_file.created_at)` over every PRESENT file that belongs to the item —
   attached directly (`media_file.entity_id`), through the junction (`media_file_entity`),
   or to a descendant of the item's tree (`arvore`) — the same three paths the `owned`
   column already unions. A series counts its episodes, an artist counts its tracks.
2. **Ties fall back to `entity.created_at`, then to `id`** — the page stays stable and
   never depends on insertion order.
3. **The home rail switches to `sort=-added_at`.** `-created_at` keeps its meaning (when
   the entity was created) and is not redefined: a name that says `created_at` must not
   start meaning "arrival".
4. **The entity row is not touched.** `entity.created_at` keeps being the catalog birth
   date; a work that gains a file does not change its own history.

## Consequences

- The rail answers the question it is named after: the newest FILE that landed in the
  library is first, whatever the entity's age.
- One query per sort mode, as before (`sqlc` cannot bind a parameter inside `ORDER BY`):
  `ListarEntityCardsAdicionados` is the fourth sibling, with the same columns so the
  server converts it to the same card row.
- The query is heavier than `-created_at` because it unions three file paths per row; on
  the production library the `movie` rail answers in ~2 s and the `tv` rail in ~3 s — the
  same order of magnitude as the existing `owned=true` query, which was already ~5 s on
  `tv` and ~5 s on `artista` because of the recursive `arvore` closure.
- Not covered: `draft` items still show in the rail when they own a file (they carry the
  review badge) — hiding them is a separate decision about what the home should say.
