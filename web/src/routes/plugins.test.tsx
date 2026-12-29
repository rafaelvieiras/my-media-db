import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PluginsScreen } from '@/routes/plugins'
import type { PluginListResult } from '@/lib/api'
import { pluginSummary } from '@/test/plugin-fixtures'
import { renderWithClient } from '@/test/render'
import { erroJson, okJson } from '@/test/detail-harness'

// Route `/dashboard/plugins` (ADR-0062): inventory of installed and
// discovered/invalid plugins, prominent trust warning, legacy link and the
// restart-required banner.
vi.mock('@tanstack/react-router', async () => ({
  Link: (await import('@/test/link-mock')).LinkMock,
}))

function lista(over: Partial<PluginListResult> = {}): PluginListResult {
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
          return okJson(lista({ plugins: PLUGINS }))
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
      vi.fn(async () => okJson(lista())),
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

  it('restart-required banner: Restart now restarts, polls health and refetches', async () => {
    const user = userEvent.setup()
    let listaChamadas = 0
    let healthChamadas = 0
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      const u = String(url)
      const method = init?.method ?? 'GET'
      if (u === '/api/v1/plugins') {
        listaChamadas += 1
        return okJson(
          lista({
            plugins: PLUGINS,
            restart_required: listaChamadas === 1,
          }),
        )
      }
      if (u === '/api/v1/system/restart' && method === 'POST') {
        return okJson({ status: 'restarting' }, 202)
      }
      if (u === '/api/v1/health') {
        healthChamadas += 1
        return healthChamadas === 1
          ? erroJson(503, 'unavailable', 'reiniciando')
          : okJson({ status: 'ok', version: 'test' })
      }
      throw new Error(`rota nao mockada: ${method} ${u}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    renderWithClient(<PluginsScreen />)

    expect(
      await screen.findByTestId('restart-required-banner'),
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Restart now' }))

    expect(await screen.findByTestId('restart-progress')).toHaveTextContent(
      'Restarting application…',
    )

    await waitFor(
      () => {
        expect(listaChamadas).toBeGreaterThanOrEqual(2)
        expect(
          screen.queryByTestId('restart-required-banner'),
        ).not.toBeInTheDocument()
      },
      { timeout: 4000 },
    )
    expect(healthChamadas).toBeGreaterThanOrEqual(2)
    expect(
      fetchMock.mock.calls.some(
        ([u, init]) =>
          String(u) === '/api/v1/system/restart' &&
          (init as RequestInit | undefined)?.method === 'POST',
      ),
    ).toBe(true)
  })
})
