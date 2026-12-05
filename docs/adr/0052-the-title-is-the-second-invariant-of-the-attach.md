# 0052 — The title is the second invariant of the attach

Status: accepted (05/dec/2026)

## Context

ADR-0051 made the folder's **year** an invariant of the attach: whatever door an entity is
reached through, the year rule holds or the attach does not happen. That closes the folders that
*contradict* the entity's year. It closes nothing when the year agrees and the **work** does not.

Two shapes were measured in the production catalog on 2026-12-05, both invisible to the year:

1. **Same year, different work.** A folder `Mortal Kombat - O Filme (1995)` — the live-action
   film — feeds the entity of *Mortal Kombat A Jornada Começa* (the animated one, also 1995).
   The year matches, so the gate has nothing to say, and every file carries
   `match_confidence = 100`: the wrong attach is indistinguishable from a correct one.
2. **A stale attach from before the gate existed.** Thirteen unrelated movie folders
   (*RoboCop 3*, *Django Livre*, *Street Fighter*, *Três Reis*, *Nefarious* and others) sit on a
   single entity (*A Múmia*, 1999), all with confidence 100, created in the first scan of that
   library on 17/nov/2026. The entity they name and the folder they live in never agreed.

The signal that separates them is the **title**, and it separates them cleanly. Across the whole
movie library — 1387 folders — the similarity between the folder's title and the entity's title
is bimodal: **15 folders below 80, and not a single one between 70 and 85**. A work that is the
same work scores far above the floor even with a subtitle separator, an article or an accent
(`O Senhor dos Anéis - O Retorno do Rei` vs `O Senhor dos Anéis: O Retorno do Rei`); a different
work scores far below it. There is no middle to argue about.

## Decision

**A folder's title is the second invariant of the attach.** When a movie folder's title and the
title of the entity it feeds disagree below the threshold the review already uses
(`matching.LimiarSugestao`, 80), the attach is a **guess**, and a guess is recorded, never
silenced:

1. **The scan keeps the attach and writes the finding** (`attach_finding`,
   reason `obra_divergente`, migration 0033) with the measure — both titles, the similarity and
   the file count. It is the same contract as the year's `ano_divergente`: *not repaired* is not
   *not damaged*, and moving a file to a work nobody named would be a second guess.
2. **The repair is the scan job** (`RepararObraDivergente`, post-scan, per library; the owner's
   choice for the year repair, ADR-0051), and it repairs only what the **catalog can prove**: if
   the catalog already holds an entity with the folder's own title and year, the folder's files
   are repointed to it. Otherwise the finding stands for the owner.
3. **The finding is STATE, not a decision** (same rule as every other reason): the sweep writes
   or deletes it on every visit, and the delete is scoped by reason
   (`DeletarAttachFindingDoMotivo`) so no pass can erase another pass's row.
4. **A file loose at the library root is not a folder of a work** and is never a candidate: the
   root is the library, not a name.

Resolving a divergent folder against the **provider** — creating the work the folder names when
the catalog does not hold it — is deliberately NOT part of this decision. It needs a
folder-title-driven movie import, and inventing it inside the sweep would repeat the mistake
that produced the damage.

## Consequences

- The 15 measured folders stop being invisible: the sweep re-anchors the ones the catalog can
  prove and turns the rest into review items carrying the measure.
- The threshold is the review's own, so the rule the owner already knows applies at attach time
  as well; it cannot drift from what the queue calls "a different work".
- The sweep costs one indexed query per library when there is nothing to repair, and it runs
  inside the scan job: the owner never runs a script.
- The movie attach path is not yet gated on the title (the sweep is). Gate it at attach time —
  the same way ADR-0051 gated the year — when a case appears that the sweep cannot repair in
  the same pass.
