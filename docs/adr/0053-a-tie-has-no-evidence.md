# 0053 — A tie has no evidence, so it goes to review

Status: accepted (06/dec/2026)

## Context

ADR-0051 made the folder's **year** an invariant of the attach and ADR-0052 made the folder's
**title** the second one. Together they close the folders that *contradict* the entity they were
attached to. Two doors stayed open, and both lead to the same place: a **tie** — two
candidates the rules accept, and nothing that separates them.

1. **By name, in the catalog.** `acharSerieResolvidaPorTitulo` asked the catalog for the series
   with the folder's title and took the first row that survived the year gate. When the folder
   states no year and two catalogued series share the title, the first row is
   `ORDER BY created_at` — the search order, not an answer. Measured in production on
   06/dec/2026: `A Família Addams` exists as the **1964** series and as the **1992** one, so the
   folder `A Família Addams` (no year on disk) was attached to the 1964 series with
   `match_confidence = 100`.
2. **By score, over the candidates.** The auto-match merged into (local) or applied (external)
   the **highest-scored** candidate above `LimiarAutoMatch`, without checking whether another
   candidate also cleared the cut. A merge is the worst possible guess: it is not undone by the
   next scan, it hands the files of one work to the other. Measured on the same day: the
   live-action *Mortal Kombat* (1995) and the animated *Mortal Kombat A Jornada Começa* (1995)
   both accept a folder `Mortal Kombat - O Filme (1995)` — the year gate cannot tell two works of
   the same year apart, and the title rule cannot either.

In both shapes the ranking produces a **plausible** answer from data that has none. A tie is not
a weak match; it is a question.

## Decision

**When two candidates clear the cut, the machine does not choose.**

1. **The by-name door returns the whole list.** `acharSeriesResolvidasPorTitulo` returns every
   resolved series compatible with the folder's year; the single-answer shortcut
   (`acharSerieResolvidaPorTitulo`) survives only for the case of exactly one. Two or more
   candidates stop the resolution there: the folder does **not** go on to the provider search,
   because that would add a third guess to a question the catalog already holds the pieces of.
2. **The tie is recorded where the owner looks.** The files are anchored on the review **draft**
   and the tie becomes an `attach_finding` (`reason = titulo_ambiguo`, migration 0033) whose
   detail names every candidate with its year. The row follows the same state rule as every other
   reason: it is written while the condition holds and swept when it does not (folder renamed,
   files re-anchored, catalog no longer holding two candidates).
3. **The scorer stops at the tie.** `tentarAutoMatch` (and the retroactive sweep, which takes the
   same decision) refuses both the local merge and the external application when another candidate
   of the same search also reaches `LimiarAutoMatch`. The item stays pending, which is where the
   owner sees it — an item in the queue is cheap, a wrong merge is not.
4. **The count lives in the finder, not in the caller.** The tie is computed where the candidates
   are scored (`melhorCandidatoLocal`, `melhorCandidatoExterno`), so every flow that decides
   reads the same number and the preview cannot drift from the decision.

What this decision does **not** claim: that a single candidate above the cut is right. A folder
that states no year and one catalogued series with the same title is still an attach with
`pasta_sem_ano` recorded (ADR-0051) — evidence missing, and visible.

## Consequences

- The folder goes to review **with the candidates named**, which is the difference between "the
  machine gave up" and "the owner has a two-second decision".
- A tie that the catalog itself creates (two entities of the same work, a localization that made
  two titles equal) now surfaces instead of silently folding one into the other. That is the
  intended cost: those two entities were already a problem.
- The tie is counted among the candidates of **one search**, which is where a tie is meaningful.
  The variant walk stops at the first variant that reaches the cut (`melhorCandidatoLocalEntre`),
  so a candidate found by a *later* variant does not contribute to the count. Closing that would
  mean always paying every variant's search, and the marginal case it covers is the one where the
  first variant already answers.
- `match_preview` keeps reporting the best candidate and whether it meets the threshold: it
  describes a candidate, not the decision. A preview that says "meets the threshold" while the
  auto-match refuses on a tie is expected, and it is the queue that carries the reason.
- The three multi-source entities that are correct (Beavis & Butt-Head, Mork and Mindy, *A Família
  Addams* 1964) are untouched: each folder involved resolves to a **single** candidate.
