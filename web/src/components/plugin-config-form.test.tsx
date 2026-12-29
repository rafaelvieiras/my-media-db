import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PluginConfigForm } from '@/components/plugin-config-form'
import type { PluginConfigField } from '@/lib/api'
import { pluginDetail, pluginField } from '@/test/plugin-fixtures'
import { renderWithClient } from '@/test/render'
import { erroJson, okJson } from '@/test/detail-harness'

// The unsaved-changes guard is the router blocker: outside a RouterProvider it
// cannot run, so it is mocked here (the hook has its own test).
vi.mock('@/lib/use-unsaved-guard', () => ({ useUnsavedGuard: vi.fn() }))

type FetchMock = ReturnType<typeof fetchRouter>
type User = ReturnType<typeof userEvent.setup>

function fetchRouter(
  fields: PluginConfigField[],
  respond?: (body: { values: Record<string, string | null> }) => Response,
  id = 'acme',
) {
  let current = fields
  return vi.fn(async (url: string, init?: RequestInit) => {
    const u = String(url)
    const method = init?.method ?? 'GET'
    if (u === `/api/v1/plugins/${id}/config` && method === 'PUT') {
      const body = JSON.parse(String(init?.body)) as {
        values: Record<string, string | null>
      }
      if (respond) {
        return respond(body)
      }
      current = current.map((field) => {
        if (!(field.name in body.values)) return field
        const value = body.values[field.name]
        if (value === null) {
          return {
            ...field,
            defined: false,
            source: undefined,
            value: undefined,
          }
        }
        return {
          ...field,
          defined: true,
          source: 'database' as const,
          value: field.type === 'secret' ? undefined : value,
        }
      })
      return okJson(
        pluginDetail({
          id,
          installed: true,
          config_fields: current,
        }),
      )
    }
    throw new Error(`rota nao mockada: ${method} ${u}`)
  })
}

function mountForm({
  fields = [pluginField()],
  respond,
  id = 'acme',
}: {
  fields?: PluginConfigField[]
  respond?: (body: { values: Record<string, string | null> }) => Response
  id?: string
} = {}) {
  const user = userEvent.setup()
  const fetchMock = fetchRouter(fields, respond, id)
  vi.stubGlobal('fetch', fetchMock)
  renderWithClient(<PluginConfigForm id={id} fields={fields} />)
  return { user, fetchMock }
}

function putBody(fetchMock: FetchMock, id = 'acme') {
  const url = `/api/v1/plugins/${id}/config`
  const call = fetchMock.mock.calls.find(
    ([u, init]) =>
      String(u) === url && (init as RequestInit | undefined)?.method === 'PUT',
  )
  return JSON.parse(String(call?.[1]?.body)) as {
    values: Record<string, string | null>
  }
}

async function save(user: User, fetchMock: FetchMock, id = 'acme') {
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(fetchMock).toHaveBeenCalled())
  return putBody(fetchMock, id)
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('PluginConfigForm', () => {
  it('the secret field never pre-fills, even when defined, and always shows a mask placeholder', () => {
    mountForm({
      fields: [pluginField({ defined: true, source: 'database' })],
    })
    const input = screen.getByLabelText('Token')
    expect(input).toHaveValue('')
    expect(input).toHaveAttribute('placeholder', '••••••••')
  })

  it('the show/hide toggle switches the secret input type', async () => {
    const { user } = mountForm()

    const field = screen.getByLabelText('Token')
    expect(field).toHaveAttribute('type', 'password')
    await user.click(screen.getByRole('button', { name: 'Show Token' }))
    expect(field).toHaveAttribute('type', 'text')
    await user.click(screen.getByRole('button', { name: 'Hide Token' }))
    expect(field).toHaveAttribute('type', 'password')
  })

  it('partial PUT: only changed fields enter values (untouched prefills stay out)', async () => {
    const { user, fetchMock } = mountForm({
      fields: [
        pluginField(),
        pluginField({
          name: 'host',
          label: 'Host',
          type: 'text',
          defined: true,
          source: 'database',
          value: 'atual.example.com',
        }),
      ],
    })

    await user.type(screen.getByLabelText('Token'), 'segredo')
    expect(await save(user, fetchMock)).toEqual({
      values: { token: 'segredo' },
    })
  })

  it('Clear sends null in the PUT (removes the stored value)', async () => {
    const { user, fetchMock } = mountForm({
      fields: [pluginField({ defined: true, source: 'database' })],
    })

    await user.click(screen.getByRole('button', { name: 'Clear' }))
    expect(await save(user, fetchMock)).toEqual({ values: { token: null } })
  })

  it('typing after Clear cancels the clear intent', async () => {
    const { user, fetchMock } = mountForm({
      fields: [pluginField({ defined: true, source: 'database' })],
    })

    await user.click(screen.getByRole('button', { name: 'Clear' }))
    await user.type(screen.getByLabelText('Token'), 'trocado')
    expect(await save(user, fetchMock)).toEqual({
      values: { token: 'trocado' },
    })
  })

  it('does not call the PUT when nothing was touched', async () => {
    const { user, fetchMock } = mountForm({
      fields: [pluginField({ defined: true, source: 'database' })],
    })
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('shows source captions for env/database and the overridden warning', () => {
    mountForm({
      fields: [
        pluginField({
          name: 'chave',
          label: 'Chave',
          defined: true,
          source: 'env',
        }),
        pluginField({
          name: 'host',
          label: 'Host',
          type: 'text',
          defined: true,
          source: 'database',
          value: 'x',
          overridden_by_env: true,
        }),
      ],
    })

    expect(
      screen.getByText(
        'Set by a server environment variable, which wins over this panel.',
      ),
    ).toBeInTheDocument()
    expect(screen.getByText('Set in the panel.')).toBeInTheDocument()
    expect(screen.getByTestId('plugin-overridden-host')).toHaveTextContent(
      'What you save here is ignored: a server environment variable defines this field.',
    )
  })

  it('does not warn when only the panel defines the value', () => {
    mountForm({
      fields: [pluginField({ defined: true, source: 'database' })],
    })
    expect(
      screen.queryByTestId('plugin-overridden-token'),
    ).not.toBeInTheDocument()
  })

  it('widgets bool/select/number: toggling and selecting enter the PUT', async () => {
    const { user, fetchMock } = mountForm({
      fields: [
        pluginField({
          name: 'ativo',
          label: 'Ativo',
          type: 'bool',
          defined: true,
          source: 'database',
          value: 'false',
        }),
        pluginField({
          name: 'regiao',
          label: 'Região',
          type: 'select',
          defined: true,
          source: 'database',
          value: 'us',
          options: [
            { value: 'us', label: 'EUA' },
            { value: 'br', label: 'Brasil' },
          ],
        }),
        pluginField({
          name: 'porta',
          label: 'Porta',
          type: 'number',
          defined: true,
          source: 'database',
          value: '443',
        }),
      ],
    })

    const switchEl = screen.getByRole('switch', { name: 'Ativo' })
    expect(switchEl).not.toBeChecked()
    await user.click(switchEl)

    const select = screen.getByLabelText('Região')
    expect(select).toHaveValue('us')
    await user.selectOptions(select, 'br')

    const port = screen.getByLabelText('Porta')
    expect(port).toHaveAttribute('type', 'number')
    expect(port).toHaveValue(443)

    expect(await save(user, fetchMock)).toEqual({
      values: { ativo: 'true', regiao: 'br' },
    })
  })

  it('widget multi: checks/unchecks build the comma-separated value', async () => {
    const { user, fetchMock } = mountForm({
      fields: [
        pluginField({
          name: 'tipos',
          label: 'Tipos',
          type: 'multi',
          defined: true,
          source: 'database',
          value: 'movie,tv',
          options: [
            { value: 'movie', label: 'Filme' },
            { value: 'tv', label: 'Série' },
            { value: 'artista', label: 'Artista' },
          ],
        }),
      ],
    })

    expect(screen.getByLabelText('Filme')).toBeChecked()
    expect(screen.getByLabelText('Artista')).not.toBeChecked()
    await user.click(screen.getByLabelText('Artista'))
    await user.click(screen.getByLabelText('Filme'))

    expect(await save(user, fetchMock)).toEqual({
      values: { tipos: 'tv,artista' },
    })
  })

  it('shows the PUT error inline (422)', async () => {
    const { user } = mountForm({
      respond: () => erroJson(422, 'invalid_body', 'campo desconhecido'),
    })
    await user.type(screen.getByLabelText('Token'), 'x')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('campo desconhecido')).toBeInTheDocument()
  })

  it('marks a required field with an asterisk and shows success after saving', async () => {
    const { user, fetchMock } = mountForm({
      fields: [pluginField({ required: true })],
    })
    expect(screen.getByText('*')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Token'), 'x')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(
      await screen.findByText('Saved. It applies to the plugin immediately.'),
    ).toBeInTheDocument()
  })

  it('never rehydrates the secret from the PUT echo', async () => {
    const { user } = mountForm()
    await user.type(screen.getByLabelText('Token'), 'novo-segredo')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(screen.getByText('Set in the panel.')).toBeInTheDocument(),
    )
    expect(screen.getByLabelText('Token')).toHaveValue('')
  })
})
