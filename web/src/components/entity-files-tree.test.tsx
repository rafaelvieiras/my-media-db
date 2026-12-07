import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithClient } from '@/test/render'
import { arquivoDeMidia } from '@/test/entity-fixtures'
import { EntityFilesTree } from '@/components/entity-files-tree'

// The panel is the answer to "where is this file": one section per library root, the
// folder tree below it, and one line per file. The tests pin the three things the owner
// asked for — the tree collapses, the files are grouped by kind, and the metadata is
// CONTAINED (only the glanceable facts on the line; the rest opens on demand).

const MEDIAINFO = {
  general: { duration_seconds: 7200, size_bytes: 8 * 1024 * 1024 * 1024 },
  video: [{ codec: 'hevc', width: 1920, height: 1080, hdr: 'hdr10' }],
  audio: [{ codec: 'eac3', channels: 6, language: 'pt' }],
  subtitle: [{ codec: 'subrip', language: 'pt', forced: false }],
}

function stubFetch(
  arquivos: ReturnType<typeof arquivoDeMidia>[],
  bibliotecas: unknown[] = [],
) {
  const fetchMock = vi.fn(async (entrada: RequestInfo | URL) => {
    const url = String(entrada)
    if (url.includes('/files')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({ items: arquivos }),
      } as Response
    }
    if (url.includes('/library')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({ items: bibliotecas }),
      } as Response
    }
    throw new Error(`rota não esperada: ${url}`)
  })
  vi.stubGlobal('fetch', fetchMock)
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('EntityFilesTree', () => {
  it('mostra a árvore: raiz da biblioteca, pastas e arquivos', async () => {
    stubFetch(
      [
        arquivoDeMidia('/media/videos/Filmes/A Múmia (1999)/mumia.mkv'),
        arquivoDeMidia('/media/videos/Filmes/A Múmia (1999)/mumia.srt'),
      ],
      [{ id: 's1', path: '/media/videos/Filmes', content_type: 'movie' }],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const raiz = await screen.findByTestId('files-root')
    expect(within(raiz).getByText('/media/videos/Filmes')).toBeInTheDocument()
    expect(
      within(raiz).getByRole('button', { name: /A Múmia \(1999\)/ }),
    ).toBeInTheDocument()
    expect(within(raiz).getByText('mumia.mkv')).toBeInTheDocument()
    expect(within(raiz).getByText('mumia.srt')).toBeInTheDocument()
  })

  it('agrupa por tipo dentro da pasta, com o vídeo primeiro', async () => {
    stubFetch(
      [
        arquivoDeMidia('/f/filme/poster.jpg'),
        arquivoDeMidia('/f/filme/filme.srt'),
        arquivoDeMidia('/f/filme/filme.mkv'),
      ],
      [{ id: 's1', path: '/f', content_type: 'movie' }],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const raiz = await screen.findByTestId('files-root')
    const rotulos = within(raiz)
      .getAllByText(/^(Video|Subtitles|Artwork)$/)
      .map((el) => el.textContent)
    expect(rotulos).toEqual(['Video', 'Subtitles', 'Artwork'])
  })

  it('não rotula o tipo quando a pasta tem um tipo só', async () => {
    stubFetch(
      [arquivoDeMidia('/f/filme/e01.mkv'), arquivoDeMidia('/f/filme/e02.mkv')],
      [{ id: 's1', path: '/f', content_type: 'movie' }],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const raiz = await screen.findByTestId('files-root')
    expect(within(raiz).queryByText('Video')).toBeNull()
  })

  it('recolhe e reabre uma pasta', async () => {
    const user = userEvent.setup()
    stubFetch(
      [
        arquivoDeMidia('/f/serie/Temporada 1/e01.mkv'),
        arquivoDeMidia('/f/serie/Temporada 2/e02.mkv'),
      ],
      [{ id: 's1', path: '/f', content_type: 'movie' }],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    // Um nível abaixo da raiz abre; o nível da temporada começa fechado.
    const serie = await screen.findByRole('button', { name: /serie/ })
    expect(serie).toHaveAttribute('aria-expanded', 'true')
    const pasta = await screen.findByRole('button', { name: /Temporada 1/ })
    expect(pasta).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('e01.mkv')).toBeNull()
    await user.click(pasta)
    expect(screen.getByText('e01.mkv')).toBeInTheDocument()

    await user.click(pasta)
    expect(pasta).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('e01.mkv')).toBeNull()

    await user.click(pasta)
    expect(pasta).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('e01.mkv')).toBeInTheDocument()
  })

  it('recolhe tudo pela raiz e expande de volta', async () => {
    const user = userEvent.setup()
    stubFetch(
      [arquivoDeMidia('/f/serie/Temporada 1/e01.mkv')],
      [{ id: 's1', path: '/f', content_type: 'movie' }],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const recolher = await screen.findByRole('button', { name: 'Collapse all' })
    await user.click(recolher)
    expect(screen.queryByText('e01.mkv')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Expand all' }))
    expect(screen.getByText('e01.mkv')).toBeInTheDocument()
  })

  it('mantém a linha curta e abre os detalhes sob demanda', async () => {
    const user = userEvent.setup()
    stubFetch(
      [
        arquivoDeMidia('/f/filme.mkv', {
          size: 1024 * 1024 * 1024,
          mediainfo: MEDIAINFO as never,
        }),
      ],
      [{ id: 's1', path: '/f', content_type: 'movie' }],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const linha = await screen.findByRole('button', { name: /filme\.mkv/ })
    // Na linha: resolução, codec, canais e tamanho — o que se lê de relance.
    expect(
      within(linha).getByText('1080p · HEVC · HDR10 · 5.1'),
    ).toBeInTheDocument()
    expect(within(linha).getByText('1,0 GB')).toBeInTheDocument()
    // O caminho inteiro NÃO fica na linha: é detalhe.
    expect(screen.queryByText('/f/filme.mkv')).toBeNull()

    await user.click(linha)
    expect(screen.getByText('/f/filme.mkv')).toBeInTheDocument()
    expect(screen.getByText(/E-AC3/)).toBeInTheDocument()
  })

  it('sinaliza o arquivo ausente sem esconder o resto', async () => {
    stubFetch(
      [arquivoDeMidia('/f/filme.mkv', { state: 'missing' })],
      [{ id: 's1', path: '/f', content_type: 'movie' }],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const raiz = await screen.findByTestId('files-root')
    expect(within(raiz).getByText('missing')).toBeInTheDocument()
  })

  it('sem arquivo, diz que não há arquivo', async () => {
    stubFetch([], [{ id: 's1', path: '/f', content_type: 'movie' }])
    renderWithClient(<EntityFilesTree entityId="e1" />)

    expect(
      await screen.findByText('No file associated with this item.'),
    ).toBeInTheDocument()
  })

  it('uma seção por raiz de biblioteca, com a contagem de cada uma', async () => {
    stubFetch(
      [
        arquivoDeMidia('/media/videos/Filmes/filme.mkv'),
        arquivoDeMidia('/media/antigo/Videos/Filmes/filme.mkv'),
        arquivoDeMidia('/media/antigo/Videos/Filmes/filme.srt'),
      ],
      [
        { id: 's1', path: '/media/videos/Filmes', content_type: 'movie' },
        {
          id: 's2',
          path: '/media/antigo/Videos/Filmes',
          content_type: 'movie',
        },
      ],
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const secoes = await screen.findAllByTestId('files-root')
    expect(secoes).toHaveLength(2)
    expect(
      within(secoes[0]).getByText('/media/antigo/Videos/Filmes'),
    ).toBeInTheDocument()
    expect(within(secoes[0]).getByText('2 files')).toBeInTheDocument()
    expect(
      within(secoes[1]).getByText('/media/videos/Filmes'),
    ).toBeInTheDocument()
    expect(within(secoes[1]).getByText('1 file')).toBeInTheDocument()
  })

  it('arquivo sem biblioteca conhecida ganha a seção "sem biblioteca"', async () => {
    stubFetch([arquivoDeMidia('/fora/da/biblioteca/filme.mkv')])
    renderWithClient(<EntityFilesTree entityId="e1" />)

    const raiz = await screen.findByTestId('files-root')
    // O rótulo aparece duas vezes (celular mostra a última pasta, desktop o caminho).
    expect(within(raiz).getAllByText('No library').length).toBeGreaterThan(0)
  })

  it('mostra o erro quando a lista de arquivos falha', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          ({ ok: false, status: 500, json: async () => ({}) }) as Response,
      ),
    )
    renderWithClient(<EntityFilesTree entityId="e1" />)

    expect(
      await screen.findByText('Could not load the files'),
    ).toBeInTheDocument()
  })
})
