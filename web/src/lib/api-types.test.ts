import { describe, expect, it } from 'vitest'
import type { components } from '@/lib/api-types'

// LIGHTWEIGHT proof that the generated types from openapi.yaml (npm run gen:types) compile
// and match the back contract. If the generated shape diverges, the
// typed object below stops compiling in `tsc -b` — the test is the umbrella
// at runtime, the type check is the real value.
type ResolvedEntity = components['schemas']['ResolvedEntity']
type EntityList = components['schemas']['EntityList']
type PluginDetail = components['schemas']['PluginDetail']
type PluginListResult = components['schemas']['PluginListResult']
type Health = components['schemas']['Health']

describe('api-types gerado', () => {
  it('modela a entidade resolvida com o shape final', () => {
    const ent: ResolvedEntity = {
      id: 'x',
      type: 'movie',
      title: 'Matrix',
      original_title: 'The Matrix',
      description: null,
      release_date: '1999-03-31',
      status: 'cataloged',
      tags: ['ação'],
      external_ids: { tmdb: '603' },
      owned: true,
      file_count: 1,
      poster_url: '/api/v1/entities/x/assets/poster',
      extension_data: {},
      lang: 'pt-BR',
      original_language: 'en',
      resolved_languages: { title: 'pt-BR', description: 'en' },
      // Rich fields (parity with the external detail).
      tagline: 'Bem-vindo ao mundo real.',
      keywords: ['simulação'],
      runtime: 136,
      certification: '14',
      vote_average: 8.2,
      local_rating: 9,
      backdrop_url: null,
      videos: [],
      collection: null,
      similar: [],
      external_links: { tmdb: 'https://www.themoviedb.org/movie/603' },
      ancestors: [],
      ownership: null,
      catalog_completeness: null,
      ratings: [{ source: 'tmdb', value: 8.2 }],
    }
    expect(ent.owned).toBe(true)
    expect(ent.external_ids.tmdb).toBe('603')
    expect(ent.resolved_languages.title).toBe('pt-BR')
  })

  it('modela a lista paginada de cards', () => {
    const page: EntityList = {
      items: [
        {
          id: 'x',
          type: 'movie',
          title: 'Matrix',
          status: 'cataloged',
          owned: true,
          file_count: 1,
          match_confidence: 0.9,
          poster_url: null,
          catalog_completeness: null,
        },
      ],
      total: 1,
      limit: 50,
      offset: 0,
    }
    expect(page.items).toHaveLength(1)
    expect(page.total).toBe(1)
  })

  it('modela o health com boot_id opcional (ADR-0062)', () => {
    const withBoot: Health = {
      status: 'ok',
      version: '1.2.3',
      boot_id: 'boot-1',
    }
    const olderServer: Health = { status: 'ok', version: '1.2.3' }
    expect(withBoot.boot_id).toBe('boot-1')
    expect(olderServer.boot_id).toBeUndefined()
  })

  it('modela o contrato de plugins (ADR-0062)', () => {
    const detail: PluginDetail = {
      id: 'tmdb',
      name: 'TMDB',
      description: 'The Movie Database plugin.',
      version: '2.0.0',
      protocol: 1,
      builtin: true,
      installed: true,
      enabled: true,
      status: 'running',
      configured: false,
      restarts: 0,
      capabilities: ['search'],
      permissions: [{ name: 'secrets', description: 'Secrets', granted: true }],
      config_fields: [
        {
          name: 'token',
          label: 'Token',
          type: 'secret',
          required: false,
          defined: true,
          source: 'database',
        },
      ],
      restart_required: false,
    }
    const list: PluginListResult = {
      plugins: [detail],
      restart_required: false,
      plugins_dir: '/data/plugins',
    }
    expect(detail.status).toBe('running')
    expect(list.plugins).toHaveLength(1)
  })
})
