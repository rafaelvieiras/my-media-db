import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import { MediaInfoTable } from '@/components/media-info-table'
import type { MediaFile } from '@/lib/api'
import { renderWithClient } from '@/test/render'

function filesResponse(items: MediaFile[]) {
  return { ok: true, status: 200, json: async () => ({ items }) } as Response
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('MediaInfoTable', () => {
  it('shows loading and then the files with readable mediainfo', async () => {
    const file: MediaFile = {
      id: 'f1',
      path: '/mnt/filmes/Matrix (1999)/Matrix.mkv',
      size: 1610612736,
      edition: "Director's Cut",
      part_no: 1,
      version_label: null,
      version_rank: null,
      version_total: null,
      is_default_version: false,
      state: 'present',
      mediainfo: {
        general: { duration_seconds: 8160, size_bytes: 1610612736 },
        video: [{ codec: 'hevc', width: 1920, height: 1080, hdr: 'hdr10' }],
        audio: [{ codec: 'eac3', channels: 6, language: 'por' }],
        subtitle: [{ codec: 'subrip', language: 'eng' }],
      },
    }
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(filesResponse([file])))

    renderWithClient(<MediaInfoTable entityId="e1" />)
    expect(screen.getByText('Loading files…')).toBeInTheDocument()

    await waitFor(() =>
      expect(screen.getByText('Matrix.mkv')).toBeInTheDocument(),
    )
    expect(screen.getByText('1080p · HEVC · HDR10 · 5.1')).toBeInTheDocument()
    expect(screen.getByText("Director's Cut")).toBeInTheDocument()
    expect(screen.getByText('Part 1')).toBeInTheDocument()
    expect(screen.getByText('present')).toBeInTheDocument()
    expect(screen.getByText(/E-AC3 · 5.1 · Português/)).toBeInTheDocument()
  })

  it('flags missing files and files without technical information', async () => {
    const file: MediaFile = {
      id: 'f2',
      path: '/x/y.mkv',
      size: null,
      edition: null,
      part_no: null,
      version_label: null,
      version_rank: null,
      version_total: null,
      is_default_version: false,
      state: 'missing',
      mediainfo: null,
    }
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(filesResponse([file])))

    renderWithClient(<MediaInfoTable entityId="e1" />)
    await waitFor(() => expect(screen.getByText('missing')).toBeInTheDocument())
    expect(screen.getByText('No technical information')).toBeInTheDocument()
  })

  it('shows the empty state when there is no file', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(filesResponse([])))
    renderWithClient(<MediaInfoTable entityId="e1" />)
    await waitFor(() =>
      expect(
        screen.getByText('No file associated with this item.'),
      ).toBeInTheDocument(),
    )
  })

  it('shows the error state', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: false,
        status: 404,
        json: async () => ({
          error: { code: 'not_found', message: 'não achou' },
        }),
      } as Response),
    )
    renderWithClient(<MediaInfoTable entityId="e1" />)
    await waitFor(() =>
      expect(screen.getByText('Could not load the files')).toBeInTheDocument(),
    )
  })

  it('reads the files of a movie with versions as ONE movie in N versions', async () => {
    // ADR-0050: the label comes from the disk and the rank/default from the standard's
    // order (resolution descending, then alphabetically). The screen says how many
    // versions the item has, so the rows below are alternatives, not unrelated files.
    const base = {
      size: 1000,
      edition: null,
      part_no: null,
      state: 'present' as const,
      mediainfo: null,
    }
    const files: MediaFile[] = [
      {
        ...base,
        id: 'v1',
        path: '/mnt/filmes/Movie (2019)/Movie (2019) - 1080p.mkv',
        version_label: '1080p',
        version_rank: 2,
        version_total: 2,
        is_default_version: false,
      },
      {
        ...base,
        id: 'v2',
        path: '/mnt/filmes/Movie (2019)/Movie (2019) - 2160p.mkv',
        version_label: '2160p',
        version_rank: 1,
        version_total: 2,
        is_default_version: true,
      },
    ]
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(filesResponse(files)))

    renderWithClient(<MediaInfoTable entityId="e1" />)

    await waitFor(() =>
      expect(
        screen.getByText('This item has 2 versions on disk.'),
      ).toBeInTheDocument(),
    )
    expect(screen.getByText('2160p')).toBeInTheDocument()
    expect(screen.getByText('1080p')).toBeInTheDocument()
    expect(screen.getByText('Version 1 of 2')).toBeInTheDocument()
    expect(screen.getByText('Version 2 of 2')).toBeInTheDocument()
    // One "default" badge, on the 2160p row.
    expect(screen.getAllByText('default')).toHaveLength(1)
  })

  it('does not call a single file a version just because its name carries a suffix', async () => {
    // Measured on production (#152): "a-ha … (2011)/a-ha … (2011) - 1080p 10.1 Mbps - 2ch.mkv"
    // is ONE file, and the standard's rule reads "- 1080p 10.1 Mbps - 2ch" as its label.
    // With one version there is nothing to tell apart, so no version badge is shown at all.
    const files: MediaFile[] = [
      {
        id: 'solo',
        path: '/mnt/shows/a-ha (2011)/a-ha (2011) - 1080p 10.1 Mbps - 2ch.mkv',
        size: 1000,
        edition: null,
        part_no: null,
        state: 'present' as const,
        mediainfo: null,
        version_label: '1080p 10.1 Mbps - 2ch',
        version_rank: 1,
        version_total: 1,
        is_default_version: true,
      },
    ]
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(filesResponse(files)))

    renderWithClient(<MediaInfoTable entityId="e1" />)

    await waitFor(() =>
      expect(
        screen.getByText('a-ha (2011) - 1080p 10.1 Mbps - 2ch.mkv'),
      ).toBeInTheDocument(),
    )
    expect(screen.queryByText('1080p 10.1 Mbps - 2ch')).not.toBeInTheDocument()
    expect(screen.queryByText('Version 1 of 1')).not.toBeInTheDocument()
    expect(screen.queryByText('default')).not.toBeInTheDocument()
    expect(screen.queryByText(/versions on disk/)).not.toBeInTheDocument()
  })
})
