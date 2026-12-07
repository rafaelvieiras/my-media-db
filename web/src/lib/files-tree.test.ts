import { describe, expect, it } from 'vitest'
import type { Source } from '@/lib/api'
import { arquivoDeMidia } from '@/test/entity-fixtures'
import {
  agruparPorTipo,
  contarArquivos,
  extensao,
  fonteDa,
  montarArvore,
  nomeArquivo,
  ORDEM_DOS_TIPOS,
  pastaDe,
  raizComum,
  tipoDoArquivo,
  todasAsPastas,
} from '@/lib/files-tree'

function fonte(path: string, id = path): Source {
  return { id, path } as Source
}

describe('helpers de caminho', () => {
  it('separa a pasta do nome, tolerando / e \\', () => {
    expect(pastaDe('/media/videos/Series/Batman/S01/e01.mkv')).toBe(
      '/media/videos/Series/Batman/S01',
    )
    expect(pastaDe('C:\\Series\\Batman\\e01.mkv')).toBe('C:\\Series\\Batman')
    expect(pastaDe('solto.mkv')).toBe('')
    expect(nomeArquivo('/media/videos/filme.mkv')).toBe('filme.mkv')
    expect(nomeArquivo('filme.mkv')).toBe('filme.mkv')
  })

  it('lê a extensão em minúsculas e não confunde nome sem ponto', () => {
    expect(extensao('/a/b/FILME.MKV')).toBe('mkv')
    expect(extensao('/a/b/.nfo')).toBe('')
    expect(extensao('/a/b/sem-extensao')).toBe('')
  })
})

describe('tipoDoArquivo', () => {
  it('classifica pela extensão, sem depender do nome', () => {
    expect(tipoDoArquivo('/a/filme.mkv')).toBe('video')
    expect(tipoDoArquivo('/a/filme.srt')).toBe('legenda')
    expect(tipoDoArquivo('/a/filme.nfo')).toBe('nfo')
    expect(tipoDoArquivo('/a/poster.jpg')).toBe('arte')
    expect(tipoDoArquivo('/a/trilha.flac')).toBe('audio')
    expect(tipoDoArquivo('/a/leiame.txt')).toBe('outro')
    expect(tipoDoArquivo('/a/sem-extensao')).toBe('outro')
  })
})

describe('fonteDa', () => {
  it('prefere a raiz mais longa (biblioteca dentro de biblioteca)', () => {
    const fontes = [fonte('/media/videos'), fonte('/media/videos/Series')]
    expect(fonteDa('/media/videos/Series/Batman', fontes)?.path).toBe(
      '/media/videos/Series',
    )
    expect(fonteDa('/media/videos/Filmes/A Múmia', fontes)?.path).toBe(
      '/media/videos',
    )
    expect(fonteDa('/outro/lugar', fontes)).toBeNull()
  })

  it('não confunde um prefixo de nome com uma pasta', () => {
    const fontes = [fonte('/media/videos/Seriados')]
    expect(fonteDa('/media/videos/Series/Batman', fontes)).toBeNull()
  })

  it('aceita a raiz com barra final', () => {
    expect(fonteDa('/media/videos/Filmes', [fonte('/media/videos/')])?.id).toBe(
      '/media/videos/',
    )
  })
})

describe('agruparPorTipo', () => {
  it('lista os grupos na ordem do conteúdo para o resto, sem grupo vazio', () => {
    const grupos = agruparPorTipo([
      arquivoDeMidia('/f/poster.jpg'),
      arquivoDeMidia('/f/filme.srt'),
      arquivoDeMidia('/f/filme.mkv'),
      arquivoDeMidia('/f/filme.nfo'),
    ])
    expect(grupos.map((g) => g.tipo)).toEqual([
      'video',
      'legenda',
      'nfo',
      'arte',
    ])
  })

  it('ordena por nome dentro do grupo, e não por caminho', () => {
    const grupos = agruparPorTipo([
      arquivoDeMidia('/f/b.mkv'),
      arquivoDeMidia('/f/a.mkv'),
      arquivoDeMidia('/f/c.mkv'),
    ])
    expect(grupos[0].arquivos.map((a) => nomeArquivo(a.path))).toEqual([
      'a.mkv',
      'b.mkv',
      'c.mkv',
    ])
  })

  it('devolve lista vazia para pasta vazia', () => {
    expect(agruparPorTipo([])).toEqual([])
  })

  it('ORDEM_DOS_TIPOS põe o vídeo antes da arte', () => {
    expect(ORDEM_DOS_TIPOS[0]).toBe('video')
    expect(ORDEM_DOS_TIPOS.indexOf('arte')).toBeGreaterThan(
      ORDEM_DOS_TIPOS.indexOf('nfo'),
    )
  })
})

describe('montarArvore', () => {
  const raiz = '/media/videos/Series'
  const itens = [
    arquivoDeMidia(`${raiz}/Batman/Temporada 10/e10.mkv`),
    arquivoDeMidia(`${raiz}/Batman/Temporada 2/e02.mkv`),
    arquivoDeMidia(`${raiz}/Batman/Temporada 2/e02.srt`),
    arquivoDeMidia(`${raiz}/Batman/tvshow.nfo`),
    arquivoDeMidia(`${raiz}/solto-na-raiz.mkv`),
  ]

  it('monta a hierarquia real abaixo da raiz, com o arquivo solto na raiz', () => {
    const arvore = montarArvore(itens, raiz)
    expect(arvore.nome).toBe('Series')
    expect(arvore.arquivos.map((a) => nomeArquivo(a.path))).toEqual([
      'solto-na-raiz.mkv',
    ])
    expect(arvore.pastas.map((p) => p.nome)).toEqual(['Batman'])
    const batman = arvore.pastas[0]
    expect(batman.caminho).toBe(`${raiz}/Batman`)
    expect(batman.arquivos.map((a) => nomeArquivo(a.path))).toEqual([
      'tvshow.nfo',
    ])
    expect(batman.pastas.map((p) => p.nome)).toEqual([
      'Temporada 2',
      'Temporada 10',
    ])
  })

  it('conta os arquivos da subárvore de cada nó', () => {
    const arvore = montarArvore(itens, raiz)
    expect(contarArquivos(arvore)).toBe(5)
    expect(contarArquivos(arvore.pastas[0])).toBe(4)
    expect(contarArquivos(arvore.pastas[0].pastas[0])).toBe(2)
  })

  it('lista todas as pastas para o "recolher tudo"', () => {
    const arvore = montarArvore(itens, raiz)
    expect(todasAsPastas(arvore).sort()).toEqual(
      [
        `${raiz}`,
        `${raiz}/Batman`,
        `${raiz}/Batman/Temporada 2`,
        `${raiz}/Batman/Temporada 10`,
      ].sort(),
    )
  })

  it('sem raiz conhecida, estrutura o caminho inteiro', () => {
    const arvore = montarArvore([arquivoDeMidia('/a/b/c/filme.mkv')], '')
    expect(arvore.nome).toBe('')
    expect(arvore.pastas[0].nome).toBe('a')
    expect(arvore.pastas[0].pastas[0].pastas[0].nome).toBe('c')
    expect(arvore.pastas[0].pastas[0].pastas[0].arquivos[0].path).toBe(
      '/a/b/c/filme.mkv',
    )
  })

  it('ignora a barra final da raiz e a barra repetida no caminho', () => {
    const arvore = montarArvore(
      [arquivoDeMidia(`${raiz}//Batman/e01.mkv`)],
      `${raiz}/`,
    )
    expect(arvore.nome).toBe('Series')
    expect(arvore.pastas.map((p) => p.nome)).toEqual(['Batman'])
  })

  it('reaproveita o mesmo nó para arquivos da mesma pasta', () => {
    const arvore = montarArvore(
      [
        arquivoDeMidia(`${raiz}/Batman/e01.mkv`),
        arquivoDeMidia(`${raiz}/Batman/e01.srt`),
        arquivoDeMidia(`${raiz}/Batman/poster.jpg`),
      ],
      raiz,
    )
    expect(arvore.pastas).toHaveLength(1)
    expect(arvore.pastas[0].arquivos).toHaveLength(3)
    expect(contarArquivos(arvore)).toBe(3)
  })
})

describe('raizComum', () => {
  it('devolve a pasta mais funda que todos os arquivos compartilham', () => {
    expect(
      raizComum([
        '/media/videos/Filmes/A Múmia (1999)/mumia.mkv',
        '/media/videos/Filmes/A Múmia (1999)/mumia.srt',
      ]),
    ).toBe('/media/videos/Filmes/A Múmia (1999)')
  })

  it('sobe até o nível em que os caminhos se separam', () => {
    expect(raizComum(['/a/b/c/f.mkv', '/a/b/d/g.mkv'])).toBe('/a/b')
  })

  it('sem nada em comum além da raiz, devolve vazio', () => {
    expect(raizComum(['/a/b/f.mkv', '/x/y/g.mkv'])).toBe('')
    expect(raizComum([])).toBe('')
  })

  it('normaliza a barra invertida do Windows', () => {
    expect(
      raizComum(['C:\\Midia\\Filmes\\f.mkv', 'C:\\Midia\\Filmes\\g.srt']),
    ).toBe('/C:/Midia/Filmes')
  })
})
