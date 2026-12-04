# 0051 — The year is an invariant of the attach, not only of the score

Status: accepted (04/dec/2026)

## Context

Three entities in the production catalog own the files of **two different shows** or of two
different films, and every one of those files carries `match_confidence = 100`, so the wrong
attach is indistinguishable from a correct one:

| folder on disk | year the folder states | entity it was attached to | entity's year | files |
| --- | --- | --- | --- | --- |
| `Series/Batman` (1966) | none | *Batman* (2004, tmdb 2022 / tvdb 73180) | 2004 | 121 |
| `Series Infantis/A Família Addams (1992)` | 1992 | *A Família Addams* (1964, tmdb 14009 / tvdb 77137) | 1964 | 21 |
| `Filmes/Mortal Kombat - O Filme (1995)` | 1995 | *Mortal Kombat A Jornada Começa* (animated, tmdb 72886) | 1995 | 3 |

The year gate that already existed (`internal/matching`, `ajustarPorAnoComTolerancia`) only
runs while **scoring provider candidates**. It never ran on the two paths that answer by
**name alone**:

1. `acharSerieResolvidaPorTitulo` (`internal/scanner/serie.go`) — a series folder whose name
   equals a catalogued series' title is attached to it without a provider call. That shortcut
   exists to save a round-trip on every already-known folder, and it compared nothing.
2. `acharOuCriarDraftSerie` → `acharSeriePorTitulo` — the review fallback looked the draft up
   by title **without a status filter**, so when the resolution failed it handed back a
   catalogue series as the anchor. That is how the 1992 folder reached the 1964 series: the
   first shortcut had already been taught to refuse it, and this one gave the same answer.

## Decision

**A folder's year is an invariant of the ATTACH, not only an input of the score.** Whatever
door an entity is reached through — scoring, find-by-title, find-or-create of the draft — the
result must satisfy the same year rule the scorer uses (`matching.ToleranciaAnoSerie`, 2 years
for series), or the attach does not happen.

1. The find-by-title shortcut compares the folder's year with the entity's year and refuses
   when they contradict. The caller falls through to the provider search, which does compare
   years and can find the right show. A series with **no** year on the entity side still
   matches (nothing contradicts it), and so does a folder with **no** year (nothing to compare);
   the shortcut keeps its value.
2. The review fallback reuses a **draft** only. A draft has no identity, so it can never
   contradict a folder; a catalogued series is not a draft anchor by definition. This is the
   rule that was missing, and it is what made the first fix insufficient on its own.
3. The rule lives in **one function** (`anoCompativel`) so it cannot drift from the scorer's
   slack: a guard stricter than the scorer would reject correct folders, a looser one would
   let the contradiction back in.

What this decision does **not** claim: an attach that passes it is necessarily right. A folder
that states no year cannot contradict anything, and two works of the same year and similar
titles (`Batman` 1966 vs `The Batman` 2004 without a year on disk; a live-action and an
animated film of 1995) stay out of reach of a year rule by construction. Those need the
evidence to be **recorded** rather than only scored — a finding the owner can see — and that is
a separate piece of work.

## Consequences

- The 1992 folder stops feeding the 1964 series on the next scan and falls through to the
  provider search, which is the path that compares years.
- A folder that cannot be resolved no longer anchors on a same-titled catalogue entity: it
  creates (or reuses) a draft, which is what the review queue is for.
- `ObterEntityPorTituloTipo` (a single row) could not express the choice when two shows share a
  title; `ListarEntitiesPorTituloTipo` returns all of them and the caller picks by year.
- Two of the three measured shapes still need work: the yearless folder (Batman) and the
  same-year different work (Mortal Kombat). Their files keep `match_confidence = 100` until the
  evidence gap is persisted.

## Alternatives rejected

- **Require a year on every folder**: refuses to attach anything the owner named without a
  year, which is most of the library (measured: `Series/Batman` has none).
- **Trust the provider search first, the catalog second**: correct more often, but it costs one
  search per folder on every scan, which is exactly what the shortcut exists to avoid.
- **Widen the tolerance until the cases pass**: the measured contradictions are 28 years apart;
  no tolerance that keeps a remake out would ever accept them.
