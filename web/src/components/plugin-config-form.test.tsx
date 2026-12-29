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
type Usuario = ReturnType<typeof userEvent.setup>

function fetchRouter(
  campos: PluginConfigField[],
  responder?: (body: { values: Record<string, string | null> }) => Response,
  id = 'acme',
) {
  let atuais = campos
  return vi.fn(async (url: string, init?: RequestInit) => {
    const u = String(url)
    const method = init?.method ?? 'GET'
    if (u === `/api/v1/plugins/${id}/config` && method === 'PUT') {
      const body = JSON.parse(String(init?.body)) as {
        values: Record<string, string | null>
      }
      if (responder) {
        return responder(body)
      }
      atuais = atuais.map((campo) => {
        if (!(campo.name in body.values)) return campo
        const valor = body.values[campo.name]
        if (valor === null) {
          return {
            ...campo,
            defined: false,
            source: undefined,
            value: undefined,
          }
        }
        return {
          ...campo,
          defined: true,
          source: 'database' as const,
          value: campo.type === 'secret' ? undefined : valor,
        }
      })
      return okJson(
        pluginDetail({
          id,
          installed: true,
          config_fields: atuais,
        }),
      )
    }
    throw new Error(`rota nao mockada: ${method} ${u}`)
  })
}

function montarFormulario({
  fields = [pluginField()],
  responder,
  id = 'acme',
}: {
  fields?: PluginConfigField[]
  responder?: (body: { values: Record<string, string | null> }) => Response
  id?: string
} = {}) {
  const user = userEvent.setup()
  const fetchMock = fetchRouter(fields, responder, id)
  vi.stubGlobal('fetch', fetchMock)
  renderWithClient(<PluginConfigForm id={id} fields={fields} />)
  return { user, fetchMock }
}

function corpoDoPut(fetchMock: FetchMock, id = 'acme') {
  const url = `/api/v1/plugins/${id}/config`
  const chamada = fetchMock.mock.calls.find(
    ([u, init]) =>
      String(u) === url && (init as RequestInit | undefined)?.method === 'PUT',
  )
  return JSON.parse(String(chamada?.[1]?.body)) as {
    values: Record<string, string | null>
  }
}

async function salvar(user: Usuario, fetchMock: FetchMock, id = 'acme') {
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(fetchMock).toHaveBeenCalled())
  return corpoDoPut(fetchMock, id)
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('PluginConfigForm', () => {
  it('the secret field never pre-fills, even when defined, and always shows a mask placeholder', () => {
    montarFormulario({
      fields: [pluginField({ defined: true, source: 'database' })],
    })
    const input = screen.getByLabelText('Token')
    expect(input).toHaveValue('')
    expect(input).toHaveAttribute('placeholder', '••••••••')
  })

  it('the show/hide toggle switches the secret input type', async () => {
    const { user } = montarFormulario()

    const campo = screen.getByLabelText('Token')
    expect(campo).toHaveAttribute('type', 'password')
    await user.click(screen.getByRole('button', { name: 'Show Token' }))
    expect(campo).toHaveAttribute('type', 'text')
    await user.click(screen.getByRole('button', { name: 'Hide Token' }))
    expect(campo).toHaveAttribute('type', 'password')
  })

  it('partial PUT: only changed fields enter values (untouched prefills stay out)', async () => {
    const { user, fetchMock } = montarFormulario({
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
    expect(await salvar(user, fetchMock)).toEqual({
      values: { token: 'segredo' },
    })
  })

  it('Clear sends null in the PUT (removes the stored value)', async () => {
    const { user, fetchMock } = montarFormulario({
      fields: [pluginField({ defined: true, source: 'database' })],
    })

    await user.click(screen.getByRole('button', { name: 'Clear' }))
    expect(await salvar(user, fetchMock)).toEqual({ values: { token: null } })
  })

  it('typing after Clear cancels the clear intent', async () => {
    const { user, fetchMock } = montarFormulario({
      fields: [pluginField({ defined: true, source: 'database' })],
    })

    await user.click(screen.getByRole('button', { name: 'Clear' }))
    await user.type(screen.getByLabelText('Token'), 'trocado')
    expect(await salvar(user, fetchMock)).toEqual({
      values: { token: 'trocado' },
    })
  })

  it('does not call the PUT when nothing was touched', async () => {
    const { user, fetchMock } = montarFormulario({
      fields: [pluginField({ defined: true, source: 'database' })],
    })
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('shows source captions for env/database and the overridden warning', () => {
    montarFormulario({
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
    montarFormulario({
      fields: [pluginField({ defined: true, source: 'database' })],
    })
    expect(
      screen.queryByTestId('plugin-overridden-token'),
    ).not.toBeInTheDocument()
  })

  it('widgets bool/select/number: toggling and selecting enter the PUT', async () => {
    const { user, fetchMock } = montarFormulario({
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

    const porta = screen.getByLabelText('Porta')
    expect(porta).toHaveAttribute('type', 'number')
    expect(porta).toHaveValue(443)

    expect(await salvar(user, fetchMock)).toEqual({
      values: { ativo: 'true', regiao: 'br' },
    })
  })

  it('widget multi: checks/unchecks build the comma-separated value', async () => {
    const { user, fetchMock } = montarFormulario({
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

    expect(await salvar(user, fetchMock)).toEqual({
      values: { tipos: 'tv,artista' },
    })
  })

  it('shows the PUT error inline (422)', async () => {
    const { user } = montarFormulario({
      responder: () => erroJson(422, 'invalid_body', 'campo desconhecido'),
    })
    await user.type(screen.getByLabelText('Token'), 'x')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('campo desconhecido')).toBeInTheDocument()
  })

  it('marks a required field with an asterisk and shows success after saving', async () => {
    const { user, fetchMock } = montarFormulario({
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
    const { user } = montarFormulario()
    await user.type(screen.getByLabelText('Token'), 'novo-segredo')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(screen.getByText('Set in the panel.')).toBeInTheDocument(),
    )
    expect(screen.getByLabelText('Token')).toHaveValue('')
  })
})
