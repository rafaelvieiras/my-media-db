import { Link } from '@tanstack/react-router'
import { rotuloTipo } from '@/lib/entity-badges'
import type { AncestorRef } from '@/lib/api'
import { useT } from '@/lib/i18n'

// Migalhas: the ASCENDING breadcrumb of the catalog tree. It gives context and
// navigation for the nodes with no place on the home/search: inside a season or an
// episode, it shows the trail up to the series and allows going up the tree.
//
// It receives the ANCESTORS already in ROOT→PARENT order (as the backend serves them in
// `ResolvedEntity.ancestors`: `[série]` for a season; `[série, temporada]` for an
// episode) and, optionally, the CURRENT item. Each ancestor becomes a <Link> to
// `/entities/{id}`; the current item CLOSES the trail without a link (it is the current
// state). It follows the spirit of `ColecaoBand` (navigation to the parent reusing the
// theme tokens).
//
// `raiz` is the FIRST step: the library listing the top-level type (`/library/{slug}`).
// It replaced the "Back to the library" link, which existed on its own above the hero:
// one trail says where the item sits AND offers the way back, in a single line.
//
// Without `atual` the trail ends at the last ancestor — the entity screen uses that
// shape because the hero right below already states the title in large type, and
// repeating it here would be noise.
export function Migalhas({
  raiz,
  ancestors,
  atual,
}: {
  raiz?: { label: string; entitySlug?: string } | null
  ancestors: AncestorRef[]
  atual?: { title: string; type: string }
}) {
  const t = useT()
  if (!raiz && ancestors.length === 0) {
    return null
  }
  return (
    <nav aria-label={t('nav.breadcrumb.label')} className="min-w-0">
      <ol className="flex flex-wrap items-center gap-1.5 text-sm text-muted-foreground">
        {raiz ? (
          <li className="flex min-w-0 items-center gap-1.5">
            {raiz.entitySlug ? (
              <Link
                to="/library/$entitySlug"
                params={{ entitySlug: raiz.entitySlug }}
                className="truncate hover:text-foreground hover:underline"
              >
                {raiz.label}
              </Link>
            ) : (
              <span className="truncate">{raiz.label}</span>
            )}
            {ancestors.length > 0 || atual ? (
              <span aria-hidden className="text-muted-foreground/60">
                ›
              </span>
            ) : null}
          </li>
        ) : null}
        {ancestors.map((no) => (
          <li key={no.id} className="flex min-w-0 items-center gap-1.5">
            <Link
              to="/entities/$id"
              params={{ id: no.id }}
              title={rotuloTipo(no.type, t)}
              className="max-w-[16rem] truncate hover:text-foreground hover:underline"
            >
              {no.title}
            </Link>
            <span aria-hidden className="text-muted-foreground/60">
              ›
            </span>
          </li>
        ))}
        {atual ? (
          <li
            aria-current="page"
            className="max-w-[16rem] truncate font-medium text-foreground"
            title={rotuloTipo(atual.type, t)}
          >
            {atual.title}
          </li>
        ) : null}
      </ol>
    </nav>
  )
}
