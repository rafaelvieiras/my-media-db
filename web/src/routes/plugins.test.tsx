import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PluginsScreen } from '@/routes/plugins'
import type { PluginListResult } from '@/lib/api'
import { fastRestartFlowOptions, pluginSummary } from '@/test/plugin-fixtures'
import { renderWithClient } from '@/test/render'
import { erroJson, okJson } from '@/test/detail-harness'

// Route `/dashboard/plugins` (ADR-0062): inventory of installed and
// discovered/invalid plugins, prominent trust warning, legacy link and the
// restart-required banner.
vi.mock('@tanstack/react-router', async () => ({
  Link: (await import('@/test/link-mock')).LinkMock,
}))

function listResult(over: Partial<PluginListResult> = {}): PluginListResult {
  return {
    plugins: [],
    restart_required: false,
    plugins_dir: '/data/plugins',
    ...over,
  }
}

const PLUGINS = [
  pluginSummary({
    id: 'tmdb',
    name: 'TMDB',
    description: 'The Movie Database plugin.',
    version: '2.0.0',
    builtin: true,
    configured: true,
    status: 'running',
  }),
  pluginSummary({
    id: 'acme',
    name: 'Acme',
    description: 'External provider plugin.',
    version: '1.2.3',
    builtin: false,
    installed: false,
    enabled: false,
    status: 'discovered',
  }),
  pluginSummary({
    id: 'broken',
    name: 'Broken',
    description: 'Invalid plugin directory.',
    version: '',
    builtin: false,
    installed: false,
    enabled: false,
    status: 'invalid',
    error: 'manifest inválido',
  }),
]

afterEach(() => {
  vi.restoreAllMocks()
})

describe('PluginsScreen', () => {
  it('shows the admin warning, legacy link and plugin cards with status/configured badges', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        if (String(url) === '/api/v1/plugins') {
          return okJson(listResult({ plugins: PLUGINS }))
        }
        throw new Error(`rota nao mockada: ${String(url)}`)
      }),
    )
    renderWithClient(<PluginsScreen />)

    expect(
      screen.getByRole('heading', { level: 1, name: 'Plugins' }),
    ).toBeInTheDocument()
    const warning = screen.getByTestId('plugins-admin-warning')
    expect(
      within(warning).getByText(
        'Installing a plugin means trusting its binary',
      ),
    ).toBeInTheDocument()
    expect(warning).toHaveTextContent(/runs with the application’s permissions/)
    expect(
      screen.getByRole('link', { name: 'Legacy integrations' }),
    ).toHaveAttribute('href', '/dashboard/integrations')

    expect(await screen.findByText('TMDB')).toBeInTheDocument()
    expect(screen.getByText('v2.0.0')).toBeInTheDocument()
    expect(screen.getByText('The Movie Database plugin.')).toBeInTheDocument()
    expect(screen.getByText('Running')).toBeInTheDocument()
    expect(screen.getByText('Discovered')).toBeInTheDocument()
    expect(screen.getByText('Invalid')).toBeInTheDocument()
    expect(screen.getByText('Configured')).toBeInTheDocument()
    expect(screen.getByText('Built-in')).toBeInTheDocument()
    expect(screen.getAllByText('External').length).toBeGreaterThan(0)
    expect(screen.getByText('manifest inválido')).toBeInTheDocument()
    expect(
      screen.getByText('Plugins directory: /data/plugins'),
    ).toBeInTheDocument()

    expect(screen.getByRole('link', { name: /TMDB/ })).toHaveAttribute(
      'href',
      '/dashboard/plugins/tmdb',
    )
    expect(screen.getByRole('link', { name: /Acme/ })).toHaveAttribute(
      'href',
      '/dashboard/plugins/acme',
    )
    expect(screen.getByRole('link', { name: /Broken/ })).toHaveAttribute(
      'href',
      '/dashboard/plugins/broken',
    )
  })

  it('shows the empty state when the API returns no plugins', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => okJson(listResult())),
    )
    renderWithClient(<PluginsScreen />)

    expect(await screen.findByText('No plugin found')).toBeInTheDocument()
  })

  it('shows the error message of the envelope', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => erroJson(500, 'erro_interno', 'falhou de verdade')),
    )
    renderWithClient(<PluginsScreen />)

    expect(
      await screen.findByText('Could not load the plugins'),
    ).toBeInTheDocument()
    expect(screen.getByText('falhou de verdade')).toBeInTheDocument()
  })

  it('loading state before the response', () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => new Promise(() => {})),
    )
    renderWithClient(<PluginsScreen />)
    expect(screen.getByText('Loading plugins…')).toBeInTheDocument()
  })

  it('restart-required banner: Restart now restarts, ignores the old boot_id and refetches', async () => {
    const user = userEvent.setup()
    let listCalls = 0
    let healthCalls = 0
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      const u = String(url)
      const method = init?.method ?? 'GET'
      if (u === '/api/v1/plugins') {
        listCalls += 1
        return okJson(
          listResult({
            plugins: PLUGINS,
            restart_required: listCalls === 1,
          }),
        )
      }
      if (u === '/api/v1/system/restart' && method === 'POST') {
        return okJson({ status: 'restarting' }, 202)
      }
      if (u === '/api/v1/health') {
        healthCalls += 1
        // 1: boot_id captured before POST /restart
        // 2: premature ok from the draining old server (same boot_id)
        // 3: the old instance going down
        // 4: the fresh instance answering with a new boot_id
        if (healthCalls === 1 || healthCalls === 2) {
          return okJson({
            status: 'ok',
            version: 'test',
            boot_id: 'boot-old',
          })
        }
        if (healthCalls === 3) {
          return erroJson(503, 'unavailable', 'reiniciando')
        }
        return okJson({
          status: 'ok',
          version: 'test',
          boot_id: 'boot-new',
        })
      }
      throw new Error(`rota nao mockada: ${method} ${u}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    renderWithClient(
      <PluginsScreen restartFlowOptions={fastRestartFlowOptions} />,
    )

    expect(
      await screen.findByTestId('restart-required-banner'),
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Restart now' }))

    await waitFor(() => {
      expect(listCalls).toBeGreaterThanOrEqual(2)
      expect(
        screen.queryByTestId('restart-required-banner'),
      ).not.toBeInTheDocument()
    })
    expect(healthCalls).toBeGreaterThanOrEqual(4)
    const restartIndex = fetchMock.mock.calls.findIndex(
      ([u, init]) =>
        String(u) === '/api/v1/system/restart' &&
        (init as RequestInit | undefined)?.method === 'POST',
    )
    const healthIndices = fetchMock.mock.calls
      .map(([u], index) => (String(u) === '/api/v1/health' ? index : -1))
      .filter((index) => index >= 0)
    // The pre-restart boot_id is read BEFORE the POST; the later probes come after.
    expect(healthIndices[0]).toBeLessThan(restartIndex)
    expect(healthIndices[healthIndices.length - 1]).toBeGreaterThan(
      restartIndex,
    )
  })
})
