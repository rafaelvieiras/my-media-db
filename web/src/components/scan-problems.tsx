import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { forgetFile } from '@/lib/api'
import { scanProblemsQueryOptions } from '@/lib/queries'
import { useT } from '@/lib/i18n'
import type { Translate } from '@/lib/i18n/types'

// Counted sentence: `_one` for 1 and `_other` for the rest — the catalog has no
// ICU plural rules (ADR-0032), so the caller picks the key.
function comContagem(t: Translate, chave: string, n: number): string {
  return t(`${chave}_${n === 1 ? 'one' : 'other'}`, { n })
}

// ScanProblems is the report of the LAST scan of a library: the files that did not
// enter the catalog, with the reason (issue #139).
//
// Before it, the only trace of a failure was an in-memory `last_error` that a
// restart erased, and the scan either aborted the whole library or said nothing.
// The list comes from the persisted trail of the queue item, so it is still here
// after a restart, and each row carries the owner's way out: "Forget" drops the
// database row that occupies the path so the next scan can index it again.
export function ScanProblems({
  sourceId,
  failed,
}: {
  sourceId: string
  failed: number
}) {
  const t = useT()
  const queryClient = useQueryClient()
  // The query only exists when the last run reported failures: the settings screen
  // lists every library, and a request per row to say "no problems" is waste.
  const { data, isError } = useQuery({
    ...scanProblemsQueryOptions(sourceId),
    enabled: failed > 0,
  })
  // A forgotten path keeps its trail row (the report is a history of the run), so
  // the screen hides it locally instead of pretending the scan never failed.
  const [esquecidos, setEsquecidos] = useState<string[]>([])
  const [falhouAoEsquecer, setFalhouAoEsquecer] = useState<string | null>(null)

  const esquecer = useMutation({
    mutationFn: (path: string) => forgetFile(sourceId, path),
    onSuccess: (_r, path) => {
      setEsquecidos((antes) => [...antes, path])
      setFalhouAoEsquecer(null)
      queryClient.invalidateQueries({ queryKey: ['scan-problems', sourceId] })
    },
    onError: (_e, path) => setFalhouAoEsquecer(path),
  })

  const itens = (data?.items ?? []).filter((i) => !esquecidos.includes(i.path))
  if (failed <= 0 && itens.length === 0 && !isError) {
    return null
  }

  return (
    <div
      className="flex flex-col gap-2 rounded-lg bg-muted/40 p-3 text-xs"
      data-testid="scan-problems"
    >
      <span className="font-medium text-destructive">
        {comContagem(t, 'settings.datasource.scanFailed', failed)}
      </span>
      <span className="text-muted-foreground">
        {t('settings.datasource.scanProblemsHint')}
      </span>
      {isError ? (
        <span className="text-destructive">
          {t('settings.datasource.scanProblemsLoadFailed')}
        </span>
      ) : (
        <ul className="flex max-h-48 flex-col gap-1 overflow-y-auto">
          {itens.map((item) => (
            <li
              key={item.path}
              className="flex items-start justify-between gap-2"
            >
              <span className="min-w-0 flex-1">
                <span className="block break-all font-mono">{item.path}</span>
                <span className="block break-words text-muted-foreground">
                  {item.reason}
                </span>
                {falhouAoEsquecer === item.path ? (
                  <span role="alert" className="text-destructive">
                    {t('settings.datasource.forgetFailed')}
                  </span>
                ) : null}
              </span>
              <Button
                variant="outline"
                size="sm"
                title={t('settings.datasource.forgetTitle')}
                disabled={esquecer.isPending}
                onClick={() => esquecer.mutate(item.path)}
              >
                {t('settings.datasource.forget')}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
