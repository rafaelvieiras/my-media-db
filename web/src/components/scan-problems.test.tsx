import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ScanProblems } from '@/components/scan-problems'
import { renderWithClient } from '@/test/render'

// Report of the last scan (issue #139): the files that did not enter the catalog,
// with the reason, and the owner's "Forget" action per row.
function okJson<T>(body: T, status = 200) {
  return { ok: true, status, json: async () => body } as Response
}

type Semear = {
  itens: { path: string; reason: string }[]
  aoEsquecer?: (path: string) => void
}

function fetchRouter({ itens, aoEsquecer }: Semear) {
  return vi.fn(async (url: string, init?: RequestInit) => {
    const u = String(url)
    const method = init?.method ?? 'GET'
    if (u === '/api/v1/library/1/scan/problems' && method === 'GET') {
      return okJson({ items: itens })
    }
    if (u === '/api/v1/library/1/scan/forget' && method === 'POST') {
      const body = JSON.parse(String(init?.body ?? '{}')) as { path: string }
      aoEsquecer?.(body.path)
      return okJson({ deleted: 1 })
    }
    throw new Error(`rota não mockada: ${method} ${u}`)
  })
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('ScanProblems', () => {
  it('renders nothing when the last scan had no failures', () => {
    const fetchMock = fetchRouter({ itens: [] })
    vi.stubGlobal('fetch', fetchMock)
    const { container } = renderWithClient(
      <ScanProblems sourceId="1" failed={0} />,
    )
    expect(container).toBeEmptyDOMElement()
    // No request at all: the settings screen lists every library.
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('lists the path and the reason of each failure', async () => {
    vi.stubGlobal(
      'fetch',
      fetchRouter({
        itens: [
          {
            path: 'Miami Vice/Temporada 01/Miame_Vice_01x21.mkv',
            reason: 'UNIQUE constraint failed: media_file.path (2067)',
          },
        ],
      }),
    )
    renderWithClient(<ScanProblems sourceId="1" failed={1} />)

    expect(
      await screen.findByText('1 file did not enter the catalog'),
    ).toBeInTheDocument()
    expect(
      await screen.findByText('Miami Vice/Temporada 01/Miame_Vice_01x21.mkv'),
    ).toBeInTheDocument()
    expect(
      screen.getByText('UNIQUE constraint failed: media_file.path (2067)'),
    ).toBeInTheDocument()
  })

  it('forgets one path and takes it out of the list', async () => {
    const esquecidos: string[] = []
    vi.stubGlobal(
      'fetch',
      fetchRouter({
        itens: [
          { path: 'Serie/A/01.mkv', reason: 'constraint failed' },
          { path: 'Serie/A/02.mkv', reason: 'constraint failed' },
        ],
        aoEsquecer: (p) => esquecidos.push(p),
      }),
    )
    renderWithClient(<ScanProblems sourceId="1" failed={2} />)

    const linha = await screen.findByText('Serie/A/01.mkv')
    expect(linha).toBeInTheDocument()

    const botoes = screen.getAllByRole('button', { name: 'Forget' })
    await userEvent.click(botoes[0] as HTMLElement)

    await waitFor(() => expect(esquecidos).toEqual(['Serie/A/01.mkv']))
    await waitFor(() =>
      expect(screen.queryByText('Serie/A/01.mkv')).not.toBeInTheDocument(),
    )
    // The other row is still there: the action is per file.
    expect(screen.getByText('Serie/A/02.mkv')).toBeInTheDocument()
  })
})
