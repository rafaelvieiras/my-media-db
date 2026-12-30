import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { JobsScreen } from '@/routes/jobs'
import type { JobDefinition, JobExecution } from '@/lib/api'
import { okJson } from '@/test/entity-fixtures'
import {
  criarFetch,
  erroJson,
  esperarChaves,
  renderComEspioes,
} from '@/test/harness'

// Tests of the `/jobs` Operations board: active-run banner, category filter,
// compact cards, details sheet (schedule + history) and the run confirmation.

function jobFixture(over: Partial<JobDefinition> = {}): JobDefinition {
  return {
    id: 'backup_vacuum',
    nome: 'Backup do banco (VACUUM INTO)',
    descricao: 'Faz um backup consistente via VACUUM INTO e rotaciona.',
    enabled: false,
    schedule_cron: '0 3 * * *',
    next_run_at: null,
    last_run_at: null,
    last_status: null,
    last_message: null,
    running: false,
    ...over,
  }
}

function runningJob(over: Partial<JobDefinition> = {}): JobDefinition {
  return jobFixture({
    id: 'saude_biblioteca',
    nome: 'Library health (scan + curation)',
    descricao: 'Re-scans every source and runs the curation pipeline.',
    enabled: true,
    schedule_cron: '0 4 * * *',
    next_run_at: '2026-12-31T04:00:00Z',
    running: true,
    last_run_at: '2026-12-30T04:00:00Z',
    last_status: 'success',
    last_duration_ms: 1294000,
    progress: {
      status: 'running',
      step_label: 'Scanning sources',
      step_index: 2,
      step_total: 7,
      current_item: 'entity-1',
      current_label: 'Severance S02E07',
      done: 842,
      total: 1204,
      ok: 831,
      failed: 3,
      elapsed_ms: 360000,
    },
    ...over,
  })
}

function errorJob(over: Partial<JobDefinition> = {}): JobDefinition {
  return jobFixture({
    id: 'artwork_sweep',
    nome: 'Artwork sweep',
    descricao: 'Fetches the artwork inventory of due entities.',
    enabled: true,
    schedule_cron: '30 4 * * *',
    next_run_at: '2026-12-31T04:30:00Z',
    last_run_at: '2026-12-30T04:30:00Z',
    last_status: 'error',
    last_duration_ms: 72000,
    last_message:
      'Artwork sweep aborted before checking any entity: database is locked. No entity was marked.',
    progress: {
      status: 'error',
      step_label: null,
      step_index: 0,
      step_total: 0,
      current_item: null,
      done: 0,
      total: 0,
      ok: 0,
      failed: 0,
      elapsed_ms: null,
    },
    ...over,
  })
}

function successJob(over: Partial<JobDefinition> = {}): JobDefinition {
  return jobFixture({
    id: 'midias_faltantes',
    nome: 'Materialize missing media',
    descricao: 'Writes artwork and NFO files into library folders.',
    enabled: true,
    schedule_cron: '0 5 * * *',
    next_run_at: '2026-12-31T05:00:00Z',
    last_run_at: '2026-12-30T05:00:00Z',
    last_status: 'success',
    last_duration_ms: 724000,
    last_message: '1,204 artworks and 689 NFO files written.',
    progress: {
      status: 'success',
      step_label: null,
      step_index: 0,
      step_total: 0,
      current_item: null,
      done: 1204,
      total: 1204,
      ok: 12,
      failed: 1,
      elapsed_ms: null,
    },
    ...over,
  })
}

interface Espioes {
  onPatch: ReturnType<typeof vi.fn<(id: string, body: unknown) => void>>
  onRun: ReturnType<typeof vi.fn<(id: string) => void>>
  onHistory: ReturnType<typeof vi.fn<(id: string) => void>>
}

interface Opcoes {
  jobs?: JobDefinition[]
  patchError?: { status: number; code: string; message: string }
  patchErrorFor?: 'enabled' | 'schedule_cron'
  runError?: { status: number; code: string; message: string }
  historyError?: boolean
  historyFailOnce?: boolean
  executions?: JobExecution[] | Record<string, JobExecution[]>
}

function montarFetch(opts: Opcoes, espioes: Espioes) {
  let jobs = (opts.jobs ?? [jobFixture()]).map((job) => ({ ...job }))
  let historyFailed = false
  return criarFetch(({ path, method, init }) => {
    if (path === '/api/v1/jobs' && method === 'GET') {
      return okJson({ items: jobs })
    }
    const patchMatch = path.match(/^\/api\/v1\/jobs\/([^/]+)$/)
    if (patchMatch && method === 'PATCH') {
      const id = decodeURIComponent(patchMatch[1])
      const body = JSON.parse(String(init?.body)) as Partial<JobDefinition>
      espioes.onPatch(id, body)
      const shouldFail =
        opts.patchError &&
        (!opts.patchErrorFor ||
          (opts.patchErrorFor === 'enabled' && 'enabled' in body) ||
          (opts.patchErrorFor === 'schedule_cron' && 'schedule_cron' in body))
      if (shouldFail && opts.patchError) {
        return erroJson(
          opts.patchError.status,
          opts.patchError.code,
          opts.patchError.message,
        )
      }
      jobs = jobs.map((job) => (job.id === id ? { ...job, ...body } : job))
      return okJson(jobs.find((job) => job.id === id))
    }
    const runMatch = path.match(/^\/api\/v1\/jobs\/([^/]+)\/run$/)
    if (runMatch && method === 'POST') {
      const id = decodeURIComponent(runMatch[1])
      espioes.onRun(id)
      if (opts.runError) {
        return erroJson(
          opts.runError.status,
          opts.runError.code,
          opts.runError.message,
        )
      }
      jobs = jobs.map((job) =>
        job.id === id
          ? {
              ...job,
              running: true,
              progress: {
                status: 'running',
                step_label: 'Scanning sources',
                step_index: 1,
                step_total: 7,
                current_item: null,
                done: 0,
                total: 0,
                ok: 0,
                failed: 0,
                elapsed_ms: 0,
              },
            }
          : job,
      )
      return okJson({ execution_id: 'exec-1' })
    }
    const historyMatch = path.match(/^\/api\/v1\/jobs\/([^/]+)\/executions$/)
    if (historyMatch && method === 'GET') {
      const id = decodeURIComponent(historyMatch[1])
      espioes.onHistory(id)
      if (opts.historyError && (!opts.historyFailOnce || !historyFailed)) {
        historyFailed = true
        return erroJson(500, 'internal', 'history unavailable')
      }
      const list = Array.isArray(opts.executions)
        ? opts.executions
        : (opts.executions?.[id] ?? [])
      return okJson({ items: list })
    }
    throw new Error(`unmocked route: ${method} ${path}`)
  })
}

function renderJobs(opts: Opcoes = {}) {
  const espioes: Espioes = {
    onPatch: vi.fn<(id: string, body: unknown) => void>(),
    onRun: vi.fn<(id: string) => void>(),
    onHistory: vi.fn<(id: string) => void>(),
  }
  vi.stubGlobal('fetch', montarFetch(opts, espioes))
  return { espioes, ...renderComEspioes(<JobsScreen />) }
}

function cardFor(name: string): HTMLElement {
  const button = screen.getByRole('button', {
    name: `Open ${name} details`,
  })
  const card = button.closest('article')
  expect(card).not.toBeNull()
  return card as HTMLElement
}

function queuedProgress(): JobDefinition['progress'] {
  return {
    status: 'queued',
    step_label: null,
    step_index: 0,
    step_total: 0,
    current_item: null,
    done: 0,
    total: 0,
    ok: 0,
    failed: 0,
    elapsed_ms: null,
  }
}

async function openDetailsFor(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
) {
  const card = await waitFor(() => cardFor(name))
  await user.click(
    within(card).getByRole('button', { name: `Open ${name} details` }),
  )
  return screen.findByRole('dialog')
}

async function openRunDialogFor(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
) {
  const card = await waitFor(() => cardFor(name))
  await user.click(within(card).getByRole('button', { name: `Run ${name}` }))
  return screen.findByRole('alertdialog')
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('JobsScreen — Operations board', () => {
  it('shows the idle strip and compact cards without the description', async () => {
    renderJobs()
    const card = await waitFor(() => cardFor('Backup do banco (VACUUM INTO)'))

    expect(screen.getByText('Queue idle')).toBeInTheDocument()
    expect(screen.getByText('Queue idle').closest('section')).toHaveTextContent(
      /Next scheduled job starts automatically/,
    )
    expect(
      within(card).queryByText(/Faz um backup consistente/),
    ).not.toBeInTheDocument()
    expect(within(card).getByText('Paused')).toBeInTheDocument()
    expect(within(card).getByText('Never ran')).toBeInTheDocument()
    expect(within(card).getByText('Next run: —')).toBeInTheDocument()
    expect(screen.getByText('1 paused')).toBeInTheDocument()
  })

  it('shows one active-run banner and removes that job from the grid', async () => {
    const job = jobFixture({ id: 'backup_vacuum' })
    renderJobs({ jobs: [runningJob(), job] })
    await screen.findByText('Running now')
    const banner = screen.getByRole('region', { name: 'Running now' })
    expect(banner).toHaveTextContent('Library health (scan + curation)')
    expect(banner).toHaveTextContent('Step 2 of 7 · Scanning sources')
    expect(banner).toHaveTextContent('842 of 1,204 files')
    expect(banner).toHaveTextContent('3 failed')
    expect(banner).toHaveTextContent('6min elapsed')
    const progress = within(banner).getByRole('progressbar', {
      name: 'Library health (scan + curation) progress',
    })
    expect(progress).toHaveAttribute('aria-valuenow', '842')
    expect(progress).toHaveAttribute('aria-valuemax', '1204')
    expect(
      screen.getAllByRole('button', {
        name: 'Open Library health (scan + curation) details',
      }),
    ).toHaveLength(1)
    expect(
      screen.queryByRole('article', {
        name: 'Library health (scan + curation)',
      }),
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', {
        name: 'Open Backup do banco (VACUUM INTO) details',
      }),
    ).toBeInTheDocument()
    expect(screen.getByText('1 running · 1 paused')).toBeInTheDocument()
  })

  it('shows a queued active job in the banner without a progress bar', async () => {
    const queued = runningJob({
      progress: queuedProgress(),
    })
    renderJobs({ jobs: [queued] })
    const banner = await screen.findByRole('region', { name: 'Queued' })
    expect(banner).toHaveTextContent('Waiting for the current run to finish.')
    expect(within(banner).queryByRole('progressbar')).not.toBeInTheDocument()
    expect(screen.getByText('1 queued')).toBeInTheDocument()

    const user = userEvent.setup()
    await user.click(
      within(banner).getByRole('button', {
        name: 'Open Library health (scan + curation) details',
      }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByText('Waiting for the current run to finish.'),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('button', { name: /Queued…/ }),
    ).toBeDisabled()
  })

  it('keeps an additional queued job in the grid with a disabled action', async () => {
    const queuedBehind = errorJob({
      running: true,
      last_status: 'success',
      progress: queuedProgress(),
    })
    renderJobs({ jobs: [runningJob(), queuedBehind] })
    await screen.findByText('Running now')
    const card = cardFor('Artwork sweep')
    expect(within(card).getByText('Queued')).toBeInTheDocument()
    const runButton = within(card).getByRole('button', {
      name: 'Run Artwork sweep',
    })
    expect(runButton).toBeDisabled()
    expect(runButton).toHaveTextContent('Queued…')
    expect(screen.getByText('1 running · 1 queued')).toBeInTheDocument()
  })

  it('filters cards by category and updates the live summary', async () => {
    const user = userEvent.setup()
    renderJobs({ jobs: [runningJob(), errorJob(), successJob(), jobFixture()] })
    await screen.findByText('Running now')
    expect(
      screen.getByText('1 running · 1 failed · 1 scheduled · 1 paused'),
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Maintenance' }))
    expect(screen.getByRole('button', { name: 'Maintenance' })).toHaveAttribute(
      'aria-pressed',
      'true',
    )
    expect(cardFor('Backup do banco (VACUUM INTO)')).toBeInTheDocument()
    expect(screen.queryByText('Artwork sweep')).not.toBeInTheDocument()
    expect(screen.getByText('1 paused')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Enrichment' }))
    expect(cardFor('Artwork sweep')).toBeInTheDocument()
    expect(cardFor('Materialize missing media')).toBeInTheDocument()
    expect(screen.getByText('1 failed · 1 scheduled')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Scans' }))
    expect(
      screen.getByText('No other jobs in this category'),
    ).toBeInTheDocument()
    expect(
      screen.getByText('The active job is shown above.'),
    ).toBeInTheDocument()
    expect(screen.getByText('1 running')).toBeInTheDocument()
  })

  it('shows an empty-category state when a category has no jobs', async () => {
    const user = userEvent.setup()
    renderJobs({ jobs: [jobFixture()] })
    await waitFor(() => cardFor('Backup do banco (VACUUM INTO)'))
    await user.click(screen.getByRole('button', { name: 'Scans' }))
    expect(screen.getByText('No jobs in this category')).toBeInTheDocument()
    expect(screen.getByText('Try another category filter.')).toBeInTheDocument()
  })

  it('keeps unknown job slugs reachable under Maintenance', async () => {
    const user = userEvent.setup()
    renderJobs({
      jobs: [
        jobFixture({
          id: 'custom_cleanup',
          nome: 'Custom cleanup',
          enabled: true,
          last_status: 'success',
          last_message: null,
        }),
      ],
    })
    await waitFor(() => cardFor('Custom cleanup'))
    await user.click(screen.getByRole('button', { name: 'Maintenance' }))
    expect(cardFor('Custom cleanup')).toBeInTheDocument()
  })

  it('shows a failed card with a one-line failure summary', async () => {
    renderJobs({ jobs: [errorJob({ last_message: null })] })
    const card = await waitFor(() => cardFor('Artwork sweep'))
    expect(within(card).getAllByText('Failed')).toHaveLength(2)
    expect(within(card).getByText('Last run failed')).toBeInTheDocument()
  })

  it('opens the details sheet with full failure message, schedule and history', async () => {
    const user = userEvent.setup()
    const executions: JobExecution[] = [
      {
        id: 'e1',
        job_id: 'artwork_sweep',
        trigger: 'schedule',
        status: 'error',
        started_at: '2026-12-30T04:30:00Z',
        finished_at: '2026-12-30T04:31:12Z',
        message: 'Artwork sweep aborted before checking any entity.',
        duration_ms: 72000,
        ok: 0,
        failed: 0,
      },
      {
        id: 'e2',
        job_id: 'artwork_sweep',
        trigger: 'manual',
        status: 'success',
        started_at: '2026-12-29T04:30:00Z',
        finished_at: '2026-12-29T04:49:00Z',
        message: '1,451 entities checked.',
        duration_ms: 1140000,
        ok: 1284,
        failed: 12,
      },
      {
        id: 'e3',
        job_id: 'artwork_sweep',
        trigger: 'manual',
        status: 'running',
        started_at: '2026-12-28T04:30:00Z',
        finished_at: null,
        message: null,
        duration_ms: null,
        ok: 0,
        failed: 0,
      },
    ]
    renderJobs({ jobs: [errorJob()], executions })
    const card = await waitFor(() => cardFor('Artwork sweep'))
    expect(within(card).getByText(/database is locked/)).toBeInTheDocument()

    await user.click(
      within(card).getByRole('button', { name: 'Open Artwork sweep details' }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Enrichment & artwork')).toBeInTheDocument()
    expect(within(dialog).getByText('artwork_sweep')).toBeInTheDocument()
    expect(
      within(dialog).getByText(
        'Fetches the artwork inventory of due entities.',
      ),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText(
        'Artwork sweep aborted before checking any entity: database is locked. No entity was marked.',
      ),
    ).toBeInTheDocument()
    expect(within(dialog).getByText('1min')).toBeInTheDocument()

    await waitFor(() =>
      expect(within(dialog).getByText('3 runs')).toBeInTheDocument(),
    )
    const rows = within(dialog).getAllByRole('listitem')
    expect(rows).toHaveLength(3)
    expect(within(rows[0]).getByText('Scheduled')).toBeInTheDocument()
    expect(within(rows[0]).getByText('Error')).toBeInTheDocument()
    expect(within(rows[1]).getByText('Manual')).toBeInTheDocument()
    expect(within(rows[1]).getByText('Success')).toBeInTheDocument()
    expect(
      within(rows[1]).getByText('1,284 items ok · 12 failed'),
    ).toBeInTheDocument()
    expect(within(rows[2]).getByText('Running')).toBeInTheDocument()
    expect(
      within(dialog).getByLabelText('Cron schedule of Artwork sweep'),
    ).toBeInTheDocument()

    const toggle = within(dialog).getByRole('button', {
      name: 'Hide history',
    })
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    await user.click(toggle)
    expect(
      within(dialog).getByRole('button', { name: 'Show history' }),
    ).toHaveAttribute('aria-expanded', 'false')
    expect(within(dialog).queryByText('3 runs')).not.toBeInTheDocument()
    expect(
      within(dialog).queryByText('1,451 entities checked.'),
    ).not.toBeInTheDocument()

    await user.click(
      within(dialog).getByRole('button', { name: 'Close job details' }),
    )
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
  })

  it('shows a successful last run with counts in the sheet', async () => {
    const user = userEvent.setup()
    renderJobs({ jobs: [successJob()] })
    await waitFor(() => cardFor('Materialize missing media'))
    await user.click(
      screen.getByRole('button', {
        name: 'Open Materialize missing media details',
      }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByText(/12 items ok · 1 failed/),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText('1,204 artworks and 689 NFO files written.'),
    ).toBeInTheDocument()
  })

  it('shows the running progress in the sheet and disables Run now', async () => {
    const user = userEvent.setup()
    renderJobs({ jobs: [runningJob()] })
    await screen.findByText('Running now')
    await user.click(
      screen.getByRole('button', {
        name: 'Open Library health (scan + curation) details',
      }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Running now')).toBeInTheDocument()
    expect(
      within(dialog).getByText(/Step 2 of 7 · Scanning sources/),
    ).toBeInTheDocument()
    expect(within(dialog).getByText(/842 of 1,204 files/)).toBeInTheDocument()
    expect(within(dialog).getByText(/3 failed/)).toBeInTheDocument()
    expect(within(dialog).getByText(/6min elapsed/)).toBeInTheDocument()
    expect(
      within(dialog).getByText(/Now: Severance S02E07/),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('button', { name: /Running…/ }),
    ).toBeDisabled()
  })

  it('shows the never-ran and empty history states in the sheet', async () => {
    const user = userEvent.setup()
    renderJobs()
    await waitFor(() => cardFor('Backup do banco (VACUUM INTO)'))
    await user.click(
      screen.getByRole('button', {
        name: 'Open Backup do banco (VACUUM INTO) details',
      }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Never ran')).toBeInTheDocument()
    expect(
      await within(dialog).findByText('No runs recorded yet.'),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText(/\d+ runs?/)).not.toBeInTheDocument()
    expect(within(dialog).getByText('Next run: —')).toBeInTheDocument()
  })

  it('keeps the history count hidden on error and retries to success', async () => {
    const user = userEvent.setup()
    const executions: JobExecution[] = [
      {
        id: 'e1',
        job_id: 'artwork_sweep',
        trigger: 'manual',
        status: 'success',
        started_at: '2026-12-29T04:30:00Z',
        finished_at: '2026-12-29T04:32:00Z',
        message: 'Recovered after retry.',
        duration_ms: 120000,
        ok: 1,
        failed: 0,
      },
    ]
    renderJobs({
      jobs: [errorJob()],
      executions,
      historyError: true,
      historyFailOnce: true,
    })
    const dialog = await openDetailsFor(user, 'Artwork sweep')
    expect(
      await within(dialog).findByText('Could not load the history'),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText(
        'The jobs service did not return the run history for this job.',
      ),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText('1 run')).not.toBeInTheDocument()

    await user.click(within(dialog).getByRole('button', { name: 'Retry' }))
    expect(
      await within(dialog).findByText('Recovered after retry.'),
    ).toBeInTheDocument()
    expect(within(dialog).getByText('1 run')).toBeInTheDocument()
  })

  it('shows the history loading skeleton before the rows arrive', async () => {
    const user = userEvent.setup()
    const executions: JobExecution[] = [
      {
        id: 'e1',
        job_id: 'artwork_sweep',
        trigger: 'schedule',
        status: 'success',
        started_at: '2026-12-29T04:30:00Z',
        finished_at: '2026-12-29T04:32:00Z',
        message: 'Done.',
        duration_ms: 120000,
        ok: 1,
        failed: 0,
      },
    ]
    let releaseHistory: () => void = () => {}
    const blocked = new Promise<void>((resolve) => {
      releaseHistory = resolve
    })
    const base = montarFetch(
      { jobs: [errorJob()], executions },
      {
        onPatch: vi.fn<(id: string, body: unknown) => void>(),
        onRun: vi.fn<(id: string) => void>(),
        onHistory: vi.fn<(id: string) => void>(),
      },
    )
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string, init?: RequestInit) => {
        if (String(url).includes('/executions')) {
          await blocked
        }
        return base(url, init)
      }),
    )
    renderComEspioes(<JobsScreen />)
    const dialog = await openDetailsFor(user, 'Artwork sweep')
    expect(within(dialog).getByText('Loading the history…')).toBeInTheDocument()
    releaseHistory()
    expect(await within(dialog).findByText('Done.')).toBeInTheDocument()
  })

  it('opens the confirmation dialog and only fires POST after confirm', async () => {
    const user = userEvent.setup()
    const { espioes, invalidateSpy } = renderJobs({
      jobs: [
        jobFixture({
          last_run_at: '2026-07-12T03:00:00Z',
          last_status: 'success',
          last_duration_ms: 1680000,
        }),
      ],
    })
    const dialog = await openRunDialogFor(user, 'Backup do banco (VACUUM INTO)')
    expect(espioes.onRun).not.toHaveBeenCalled()
    expect(
      within(dialog).getByText('Run Backup do banco (VACUUM INTO) now?'),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText(/the last run took 28min/),
    ).toBeInTheDocument()

    await user.click(within(dialog).getByRole('button', { name: 'Run now' }))
    await waitFor(() =>
      expect(espioes.onRun).toHaveBeenCalledWith('backup_vacuum'),
    )
    await esperarChaves(invalidateSpy, [
      '["jobs"]',
      '["job","backup_vacuum","executions"]',
    ])
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(),
    )
    expect(await screen.findByText('Running now')).toBeInTheDocument()
  })

  it('cancel closes the run confirmation without sending POST', async () => {
    const user = userEvent.setup()
    const { espioes } = renderJobs()
    const dialog = await openRunDialogFor(user, 'Backup do banco (VACUUM INTO)')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(),
    )
    expect(espioes.onRun).not.toHaveBeenCalled()
  })

  it('keeps the run error inside the dialog and allows retrying', async () => {
    const user = userEvent.setup()
    const { espioes } = renderJobs({
      runError: {
        status: 409,
        code: 'job_running',
        message: 'Job already running',
      },
    })
    const dialog = await openRunDialogFor(user, 'Backup do banco (VACUUM INTO)')
    await user.click(within(dialog).getByRole('button', { name: 'Run now' }))
    expect(
      await within(dialog).findByText('Job already running'),
    ).toBeInTheDocument()
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Run now' }))
    await waitFor(() => expect(espioes.onRun).toHaveBeenCalledTimes(2))
  })

  it('toggles the automatic schedule and shows toggle errors inline', async () => {
    const user = userEvent.setup()
    const { espioes, invalidateSpy } = renderJobs({
      patchErrorFor: 'enabled',
      patchError: {
        status: 500,
        code: 'internal',
        message: 'Could not update the schedule',
      },
    })
    const dialog = await openDetailsFor(user, 'Backup do banco (VACUUM INTO)')
    const toggle = within(dialog).getByRole('switch', {
      name: 'Automatic schedule',
    })
    expect(toggle).toHaveAttribute('aria-checked', 'false')
    await user.click(toggle)
    await waitFor(() =>
      expect(espioes.onPatch).toHaveBeenCalledWith('backup_vacuum', {
        enabled: true,
      }),
    )
    expect(
      await within(dialog).findByText('Could not update the schedule'),
    ).toBeInTheDocument()
    expect(invalidateSpy).not.toHaveBeenCalled()
  })

  it('toggles the automatic schedule and refetches the jobs', async () => {
    const user = userEvent.setup()
    const { espioes, invalidateSpy } = renderJobs()
    const dialog = await openDetailsFor(user, 'Backup do banco (VACUUM INTO)')
    const toggle = within(dialog).getByRole('switch', {
      name: 'Automatic schedule',
    })
    await user.click(toggle)
    await waitFor(() =>
      expect(espioes.onPatch).toHaveBeenCalledWith('backup_vacuum', {
        enabled: true,
      }),
    )
    await esperarChaves(invalidateSpy, ['["jobs"]'])
    await waitFor(() => expect(toggle).toHaveAttribute('aria-checked', 'true'))
  })

  it('saves and clears the cron schedule and shows a 422 inline', async () => {
    const user = userEvent.setup()
    const { espioes, invalidateSpy } = renderJobs()
    const dialog = await openDetailsFor(user, 'Backup do banco (VACUUM INTO)')
    const input = within(dialog).getByLabelText(
      'Cron schedule of Backup do banco (VACUUM INTO)',
    )
    await user.clear(input)
    await user.type(input, '0 4 * * *')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(espioes.onPatch).toHaveBeenCalledWith('backup_vacuum', {
        schedule_cron: '0 4 * * *',
      }),
    )
    expect(
      await within(dialog).findByText('Schedule saved'),
    ).toBeInTheDocument()
    await esperarChaves(invalidateSpy, ['["jobs"]'])

    await user.clear(input)
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(espioes.onPatch).toHaveBeenCalledWith('backup_vacuum', {
        schedule_cron: null,
      }),
    )
  })

  it('shows a 422 cron error inline and marks the input invalid', async () => {
    const user = userEvent.setup()
    renderJobs({
      patchError: {
        status: 422,
        code: 'invalid_cron',
        message: 'Invalid cron expression.',
      },
    })
    const dialog = await openDetailsFor(user, 'Backup do banco (VACUUM INTO)')
    const input = within(dialog).getByLabelText(
      'Cron schedule of Backup do banco (VACUUM INTO)',
    )
    await user.clear(input)
    await user.type(input, 'junk')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(
      await within(dialog).findByText('Invalid cron expression.'),
    ).toBeInTheDocument()
    expect(input).toHaveAttribute('aria-invalid', 'true')
  })

  it('uses a bottom sheet on a phone viewport', async () => {
    vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
      matches: query.includes('max-width: 767px'),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }))
    const user = userEvent.setup()
    renderJobs()
    const card = await waitFor(() => cardFor('Backup do banco (VACUUM INTO)'))
    await user.click(
      within(card).getByRole('button', {
        name: 'Open Backup do banco (VACUUM INTO) details',
      }),
    )
    await screen.findByRole('dialog')
    const content = document.querySelector('[data-slot="sheet-content"]')
    expect(content).toHaveAttribute('data-side', 'bottom')
  })

  it('a failed load offers a retry', async () => {
    const user = userEvent.setup()
    let calls = 0
    vi.stubGlobal(
      'fetch',
      criarFetch(({ path, method }) => {
        if (path !== '/api/v1/jobs' || method !== 'GET') {
          throw new Error(`unmocked route: ${method} ${path}`)
        }
        calls += 1
        if (calls === 1) {
          return { ok: false, status: 503, json: async () => ({}) } as Response
        }
        return okJson({ items: [jobFixture()] })
      }),
    )
    renderComEspioes(<JobsScreen />)
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    expect(
      await screen.findByRole('button', {
        name: 'Open Backup do banco (VACUUM INTO) details',
      }),
    ).toBeInTheDocument()
  })

  it('shows the empty state when there are no jobs', async () => {
    vi.stubGlobal(
      'fetch',
      criarFetch(({ path, method }) => {
        if (path === '/api/v1/jobs' && method === 'GET') {
          return okJson({ items: [] })
        }
        throw new Error(`unmocked route: ${method} ${path}`)
      }),
    )
    renderComEspioes(<JobsScreen />)
    expect(await screen.findByText('No jobs registered')).toBeInTheDocument()
    expect(
      screen.getByText('New jobs appear here once the backend registers them.'),
    ).toBeInTheDocument()
  })
})
