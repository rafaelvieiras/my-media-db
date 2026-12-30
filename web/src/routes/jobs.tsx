import { useQuery } from '@tanstack/react-query'
import { DataScreen } from '@/components/data-screen'
import { JobsBoard } from '@/components/jobs-board'
import { jobsQueryOptions } from '@/lib/queries'
import { useT } from '@/lib/i18n'

// Route `/jobs`: the administration screen of the internal jobs (embedded
// scheduler — backup through VACUUM INTO, and future types registered in code).
// Grouped with `/settings` under "Administração" in the `AppHeader` — it is not
// everyday navigation. The board component owns the active-run banner, the
// category filter and the details sheet; the route owns only the query and the
// shared loading/error/empty shell.
//
// The screen polls while a job runs, so it also carries the "updated Xs ago" line
// (the `DataScreen` shell owns it): a live value that changes by itself needs to
// say it is alive.
export function JobsScreen() {
  const t = useT()
  const query = useQuery(jobsQueryOptions)
  const jobs = query.data ?? []

  return (
    <DataScreen
      title={t('jobs.screen.title')}
      subtitle={t('jobs.screen.subtitle')}
      updatedAt={query.dataUpdatedAt}
      query={query}
      empty={jobs.length === 0}
      copy={{
        loading: t('jobs.screen.loading'),
        loadError: t('jobs.screen.loadError'),
        emptyTitle: t('jobs.screen.emptyTitle'),
        emptyDescription: t('jobs.screen.emptyDescription'),
      }}
    >
      <JobsBoard jobs={jobs} />
    </DataScreen>
  )
}
