# 0059 — A manual correction is one transaction and validates the source first

Status: accepted (2026-12-23)

## Context

"Correct" (`POST /api/v1/entities/{id}/correct`) is the owner's way of saying the identity
the catalog chose is wrong: the entity is re-pointed at another external work, everything
derived from the previous identity is dropped and the new one is enriched. For a series
the old season/episode tree is discarded before the new one is imported (ADR-0051/0052
changed WHEN a correction is needed; this is what the correction itself does).

The flow ran as a sequence of independent steps, and the destructive ones came first:
write the new identity, wipe the external artwork rows and the cached payloads and the
NFO memory, delete the old tree, and only THEN ask the source for the new detail.

Measured in production (23/dez/2026): correcting a series from one work to its same-name
sibling returned **500** in the middle of the tree deletion (5.5 s into the request, no
cause logged — `respondErroInterno` answers with a generic message and logs nothing). The
entity was left with **no owner**:

- the identity was already the NEW one, while `release_date` and the title were still the
  old one;
- the external artwork rows and every cached payload were gone (the detail screen lost
  description, cast and poster);
- the old tree was half deleted: two seasons and 18 of the 22 episodes of a third were
  gone, the remaining episodes orphaned;
- the item ended up in the review queue afterwards (see the tie below), with the folder
  files still attached to a show with no usable tree.

Two other observations from the same incident:

1. The source was never asked whether the NEW identity exists before anything was
   destroyed: a provider failure left the entity wiped (502 at the end of the wipe).
2. "Download missing information" (`POST /entities/{id}/enrich-missing`) re-ran the
   retroactive match on an entity that ALREADY had a valid identity. The search returned
   the current work and its same-title remake (folder without a year, both above the 92
   cut), the tie rule (ADR-0053) called it "pending decision", stamped `match_confidence`
   69 on every file and put an identified item back in the review queue.

## Decision

1. **The source is asked first.** The correction validates the NEW identity through the
   detail cache with `force=true` before any write: a source failure (down, id that does
   not exist) answers **502** and the entity is exactly as it was. The refresh lands in
   `external_detail` (a global cache the reset below does not touch), so the enrichment
   that follows reads the fresh payload without a second network trip.
2. **The destructive half is ONE transaction** (`enrich.TrocarIdentidade`): the identity
   write, the invalidation of the derived rows (external artwork, cached payloads, NFO
   memory) and, for a series, the deletion of the old season/episode tree. Any failure
   rolls everything back — old identity, artwork, caches and tree stay intact and the
   owner can simply retry.
3. **The current identity never ties with itself.** A candidate equal to the entity's
   existing external id is not a competing answer: re-running the match for an item that
   already points at the winner is a re-affirmation, not a question. ADR-0053 is
   unchanged for two DIFFERENT candidates, and a tie between the winner and another
   identity stays a tie.
4. **The correction logs the cause of every failure** it answers (entity id, step, error),
   so the next 500 can be diagnosed.

## Consequences

- A failed correction no longer leaves a half-rewritten entity: either the new identity
  is applied with its metadata and tree, or nothing changed.
- Deleting the old tree inside one transaction is also faster (one commit instead of one
  per deleted episode/season).
- `enrich-missing` on an already identified item resolves the identity instead of
  flagging it into review.
- The history of the incident is kept here; the tree that the aborted attempt had
  partially deleted is rebuilt by repeating the correction.
