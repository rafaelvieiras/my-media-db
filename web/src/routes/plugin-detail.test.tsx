import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PluginDetailScreen } from '@/routes/plugin-detail'
import type { PluginDetail } from '@/lib/api'
import {
  fastRestartFlowOptions,
  pluginDetail,
  pluginField,
  pluginPermission,
} from '@/test/plugin-fixtures'
import { renderWithClient } from '@/test/render'
import { erroJson, okJson } from '@/test/detail-harness'

vi.mock('@/lib/use-unsaved-guard', () => ({ useUnsavedGuard: vi.fn() }))

const spies = vi.hoisted(() => ({
  navigate: vi.fn(),
  back: vi.fn(),
  params: { id: 'acme' } as Record<string, string>,
}))

vi.mock('@tanstack/react-router', async () => {
  const { routerMock } = await import('@/test/detail-harness')
  return routerMock(spies)
})

function detail(over: Partial<PluginDetail> = {}): PluginDetail {
  return pluginDetail({
    id: 'acme',
    name: 'Acme',
    description: 'Acme provider plugin.',
    builtin: false,
    installed: true,
    enabled: true,
    status: 'running',
    config_fields: [],
    ...over,
  })
}

interface Overrides {
  get?: () => Response
  install?: () => Response
  enabled?: (body: { enabled: boolean }) => Response
  uninstall?: () => Response
}

function fetchRouter(initial: PluginDetail, overrides: Overrides = {}) {
  let current = initial
  const base = `/api/v1/plugins/${initial.id}`
  return vi.fn(async (url: string, init?: RequestInit) => {
    const u = String(url)
    const method = init?.method ?? 'GET'
    if (u === base && method === 'GET') {
      return overrides.get ? overrides.get() : okJson(current)
    }
    if (u === `${base}/install` && method === 'POST') {
      if (overrides.install) return overrides.install()
      current = detail({ ...current, installed: true, status: 'running' })
      return okJson(current)
    }
    if (u === base && method === 'DELETE') {
      if (overrides.uninstall) return overrides.uninstall()
      current = detail({
        ...current,
        installed: false,
        enabled: false,
        status: 'discovered',
      })
      return { ok: true, status: 204, json: async () => ({}) } as Response
    }
    if (u === `${base}/enabled` && method === 'PUT') {
      const body = JSON.parse(String(init?.body)) as { enabled: boolean }
      if (overrides.enabled) return overrides.enabled(body)
      current = detail({
        ...current,
        enabled: body.enabled,
        status: body.enabled ? 'running' : 'disabled',
      })
      return okJson(current)
    }
    if (u === '/api/v1/system/restart' && method === 'POST') {
      return okJson({ status: 'restarting' }, 202)
    }
    if (u === '/api/v1/health') {
      return okJson({ status: 'ok', version: 'test', boot_id: 'boot-new' })
    }
    throw new Error(`rota nao mockada: ${method} ${u}`)
  })
}

afterEach(() => {
  vi.restoreAllMocks()
  spies.params = { id: 'acme' }
})

describe('PluginDetailScreen', () => {
  it('shows metadata, permissions, runtime state, the install trust warning and the config form when installed', async () => {
    vi.stubGlobal(
      'fetch',
      fetchRouter(
        detail({
          version: '2.3.4',
          protocol: 1,
          configured: true,
          checksum: 'abc123def456',
          capabilities: ['search', 'codec'],
          permissions: [
            pluginPermission({
              name: 'secrets',
              description: 'Receive secret config values.',
              granted: true,
            }),
            pluginPermission({
              name: 'network',
              description: 'Make outbound requests.',
              granted: false,
            }),
          ],
          restarts: 3,
          error: 'plugin crashed',
          last_error: 'previous crash',
          started_at: '2026-01-01T00:00:00Z',
          config_fields: [pluginField()],
        }),
      ),
    )
    renderWithClient(<PluginDetailScreen />)

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Acme' }),
    ).toBeInTheDocument()
    expect(screen.getByText('Acme provider plugin.')).toBeInTheDocument()
    expect(screen.getByText('2.3.4')).toBeInTheDocument()
    expect(screen.getByText('abc123def456')).toBeInTheDocument()
    expect(screen.getByText('search')).toBeInTheDocument()
    expect(screen.getByText('codec')).toBeInTheDocument()
    expect(screen.getByText('secrets')).toBeInTheDocument()
    expect(
      screen.getByText('Receive secret config values.'),
    ).toBeInTheDocument()
    expect(screen.getByText('network')).toBeInTheDocument()
    expect(screen.getByText('Make outbound requests.')).toBeInTheDocument()
    expect(screen.getByText('Granted')).toBeInTheDocument()
    expect(screen.getByText('Declared')).toBeInTheDocument()
    expect(screen.getByText('plugin crashed')).toBeInTheDocument()
    expect(screen.getByText('previous crash')).toBeInTheDocument()
    expect(screen.getByText('2026-01-01T00:00:00Z')).toBeInTheDocument()
    expect(screen.getAllByText('Running').length).toBeGreaterThan(0)
    expect(screen.getByText('Configuration')).toBeInTheDocument()
    expect(screen.getByLabelText('Token')).toBeInTheDocument()

    const warning = screen.getByTestId('plugin-install-trust-warning')
    expect(warning).toBeInTheDocument()
    expect(
      within(warning).getByText(
        'Installing a plugin means trusting its binary',
      ),
    ).toBeInTheDocument()
    expect(warning).toHaveTextContent(/runs with the application’s permissions/)
  })

  it('loading state before the response', () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => new Promise(() => {})),
    )
    renderWithClient(<PluginDetailScreen />)
    expect(screen.getByText('Loading plugin…')).toBeInTheDocument()
  })

  it('404 shows the not-found title with the backend message', async () => {
    vi.stubGlobal(
      'fetch',
      fetchRouter(detail(), {
        get: () => erroJson(404, 'not_found', 'plugin desconhecido'),
      }),
    )
    renderWithClient(<PluginDetailScreen />)

    expect(await screen.findByText('Plugin not found')).toBeInTheDocument()
    expect(screen.getByText('plugin desconhecido')).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: 'Back to plugins' }),
    ).toHaveAttribute('href', '/dashboard/plugins')
  })

  it.each([
    {
      action: 'Enable',
      initial: { enabled: false, status: 'disabled' as const },
      expectedEnabled: true,
      expectedButton: 'Disable',
    },
    {
      action: 'Disable',
      initial: { enabled: true, status: 'running' as const },
      expectedEnabled: false,
      expectedButton: 'Enable',
    },
  ])(
    '$action triggers the automatic in-app restart when restart_required comes back',
    async ({ action, initial, expectedEnabled, expectedButton }) => {
      const user = userEvent.setup()
      let current = detail(initial)
      let restarted = false
      let healthCalls = 0
      const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
        const u = String(url)
        const method = init?.method ?? 'GET'
        if (u === '/api/v1/plugins/acme' && method === 'GET') {
          return okJson({
            ...current,
            restart_required: restarted ? false : current.restart_required,
          })
        }
        if (u === '/api/v1/plugins/acme/enabled' && method === 'PUT') {
          const body = JSON.parse(String(init?.body)) as { enabled: boolean }
          current = detail({
            enabled: body.enabled,
            status: body.enabled ? 'running' : 'disabled',
            restart_required: true,
          })
          return okJson(current)
        }
        if (u === '/api/v1/system/restart' && method === 'POST') {
          return okJson({ status: 'restarting' }, 202)
        }
        if (u === '/api/v1/health') {
          healthCalls += 1
          // Capture before POST, then a premature ok from the old boot_id, then
          // the old instance draining, then the fresh boot_id.
          if (healthCalls <= 2) {
            return okJson({
              status: 'ok',
              version: 'test',
              boot_id: 'boot-old',
            })
          }
          if (healthCalls === 3) {
            return erroJson(503, 'unavailable', 'reiniciando')
          }
          restarted = true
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
        <PluginDetailScreen restartFlowOptions={fastRestartFlowOptions} />,
      )

      await user.click(await screen.findByRole('button', { name: action }))

      await waitFor(() => {
        expect(
          fetchMock.mock.calls.some(
            ([u, init]) =>
              String(u) === '/api/v1/system/restart' &&
              (init as RequestInit | undefined)?.method === 'POST',
          ),
        ).toBe(true)
        expect(screen.queryByTestId('restart-progress')).not.toBeInTheDocument()
      })
      expect(
        await screen.findByRole('button', { name: expectedButton }),
      ).toBeInTheDocument()
      expect(healthCalls).toBeGreaterThanOrEqual(4)
      const restartIndex = fetchMock.mock.calls.findIndex(
        ([u, init]) =>
          String(u) === '/api/v1/system/restart' &&
          (init as RequestInit | undefined)?.method === 'POST',
      )
      const firstHealthIndex = fetchMock.mock.calls.findIndex(
        ([u]) => String(u) === '/api/v1/health',
      )
      expect(firstHealthIndex).toBeGreaterThanOrEqual(0)
      expect(firstHealthIndex).toBeLessThan(restartIndex)
      const putCall = fetchMock.mock.calls.find(
        ([u, init]) =>
          String(u) === '/api/v1/plugins/acme/enabled' &&
          (init as RequestInit | undefined)?.method === 'PUT',
      )
      expect(JSON.parse(String(putCall?.[1]?.body))).toEqual({
        enabled: expectedEnabled,
      })
    },
  )

  it('install (discovered) installs, shows the trust warning and then the Restart now banner', async () => {
    const user = userEvent.setup()
    const initial = detail({
      installed: false,
      enabled: false,
      status: 'discovered',
      config_fields: [],
    })
    let current = initial
    let healthCalls = 0
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      const u = String(url)
      const method = init?.method ?? 'GET'
      if (u === '/api/v1/plugins/acme' && method === 'GET') {
        return okJson(current)
      }
      if (u === '/api/v1/plugins/acme/install' && method === 'POST') {
        current = detail({
          installed: true,
          enabled: false,
          status: 'stopped',
          restart_required: true,
        })
        return okJson(current)
      }
      if (u === '/api/v1/system/restart' && method === 'POST') {
        return okJson({ status: 'restarting' }, 202)
      }
      if (u === '/api/v1/health') {
        healthCalls += 1
        if (healthCalls <= 2) {
          return okJson({
            status: 'ok',
            version: 'test',
            boot_id: 'boot-old',
          })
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
      <PluginDetailScreen restartFlowOptions={fastRestartFlowOptions} />,
    )

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Acme' }),
    ).toBeInTheDocument()
    expect(screen.queryByText('Configuration')).not.toBeInTheDocument()
    expect(
      screen.getByTestId('plugin-install-trust-warning'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Install' }))

    expect(
      await screen.findByTestId('restart-required-banner'),
    ).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/plugins/acme/install',
      expect.objectContaining({ method: 'POST' }),
    )

    await user.click(screen.getByRole('button', { name: 'Restart now' }))
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(
          ([u, init]) =>
            String(u) === '/api/v1/system/restart' &&
            (init as RequestInit | undefined)?.method === 'POST',
        ),
      ).toBe(true)
      expect(screen.queryByTestId('restart-progress')).not.toBeInTheDocument()
    })
    expect(healthCalls).toBeGreaterThanOrEqual(3)
  })

  it('integrity_failed exposes Reinstall / update, which calls install again', async () => {
    const user = userEvent.setup()
    const fetchMock = fetchRouter(
      detail({ status: 'integrity_failed', installed_at: '2026-01-01' }),
      {
        install: () =>
          okJson(
            detail({
              status: 'stopped',
              installed: true,
              checksum: 'novo',
              restart_required: true,
            }),
          ),
      },
    )
    vi.stubGlobal('fetch', fetchMock)
    renderWithClient(<PluginDetailScreen />)

    expect(
      await screen.findByRole('button', { name: 'Reinstall / update' }),
    ).toBeInTheDocument()
    expect(
      screen.getByTestId('plugin-install-trust-warning'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Reinstall / update' }))
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/plugins/acme/install',
        expect.objectContaining({ method: 'POST' }),
      ),
    )
  })

  it('uninstall (external) asks for confirmation before calling DELETE', async () => {
    const user = userEvent.setup()
    const fetchMock = fetchRouter(detail())
    vi.stubGlobal('fetch', fetchMock)
    renderWithClient(<PluginDetailScreen />)

    await screen.findByRole('heading', { level: 1, name: 'Acme' })
    await user.click(screen.getByRole('button', { name: 'Uninstall' }))

    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('Uninstall Acme?')).toBeInTheDocument()
    expect(
      fetchMock.mock.calls.some(
        ([u, init]) =>
          String(u) === '/api/v1/plugins/acme' &&
          (init as RequestInit | undefined)?.method === 'DELETE',
      ),
    ).toBe(false)

    await user.click(within(dialog).getByRole('button', { name: 'Uninstall' }))
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/plugins/acme',
        expect.objectContaining({ method: 'DELETE' }),
      ),
    )
  })

  it('built-in plugins do not expose Reinstall or Uninstall or the install warning', async () => {
    spies.params = { id: 'tmdb' }
    vi.stubGlobal(
      'fetch',
      fetchRouter(detail({ id: 'tmdb', name: 'TMDB', builtin: true })),
    )
    renderWithClient(<PluginDetailScreen />)

    await screen.findByRole('heading', { level: 1, name: 'TMDB' })
    expect(
      screen.queryByRole('button', { name: 'Uninstall' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Reinstall / update' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('plugin-install-trust-warning'),
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Disable' })).toBeInTheDocument()
  })
})
