import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SeriesDetailView } from './SeriesDetailView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('SeriesDetailView Search Aliases UI (#23)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('displays, adds (comma-separated), and removes custom search aliases via PATCH /api/v1/series/{id}', async () => {
    let detail = {
      id: 'ser-aot',
      root_folder_id: 'rf-m',
      root_folder_name: 'Mangas',
      root_folder_path: '/datas/medias/Mangas',
      folder_name: "L'Attaque des Titans (2013)",
      title: "L'Attaque des Titans",
      sort_title: 'attaque des titans',
      media_type: 'manga' as const,
      primary_metadata_provider: 'bedetheque',
      status: 'ended' as const,
      publisher: 'Pika',
      start_year: 2013,
      synopsis: '',
      cover_url: '',
      monitored: true,
      monitor_policy: 'main_only' as const,
      monitor_specials: false,
      monitor_omnibuses: false,
      monitor_policy_inherited: true,
      root_folder_monitor_policy: 'main_only' as const,
      root_folder_monitor_specials: false,
      root_folder_monitor_omnibuses: false,
      have_count: 0,
      total_count: 1,
      search_aliases: ['Shingeki no Kyojin'],
      external_ids: [{ provider: 'bedetheque', external_id: '38807', external_url: '' }],
      created_at: '2026-12-27T00:00:00Z',
      updated_at: '2026-12-27T00:00:00Z',
      issues: [],
    };

    const patches: Record<string, unknown>[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      const method = init?.method || 'GET';
      if (url.pathname === '/api/v1/series/ser-aot' && method === 'GET') {
        return jsonResponse(detail);
      }
      if (url.pathname === '/api/v1/series/ser-aot' && method === 'PATCH') {
        const body = JSON.parse(String(init?.body));
        patches.push(body);
        detail = { ...detail, search_aliases: body.search_aliases };
        return jsonResponse(detail);
      }
      return jsonResponse({}, 200);
    });

    render(<SeriesDetailView seriesId="ser-aot" isAdmin={true} onBack={vi.fn()} />);
    expect(await screen.findByText('Shingeki no Kyojin')).toBeInTheDocument();

    // Add comma-separated aliases.
    fireEvent.click(screen.getByRole('button', { name: /\+ Add alias/i }));
    fireEvent.change(screen.getByLabelText(/Add search alias/i), {
      target: { value: 'Attack on Titan, SnK' },
    });
    fireEvent.click(screen.getByRole('button', { name: /^Add$/i }));

    await waitFor(() => {
      expect(patches).toEqual([
        { search_aliases: ['Shingeki no Kyojin', 'Attack on Titan', 'SnK'] },
      ]);
    });
    expect(await screen.findByText('Attack on Titan')).toBeInTheDocument();
    expect(screen.getByText('SnK')).toBeInTheDocument();

    // Remove an alias chip.
    fireEvent.click(screen.getByRole('button', { name: 'Remove alias Attack on Titan' }));
    await waitFor(() => {
      expect(patches).toHaveLength(2);
      expect(patches[1]).toEqual({ search_aliases: ['Shingeki no Kyojin', 'SnK'] });
    });
    expect(screen.queryByText('Attack on Titan')).not.toBeInTheDocument();
  });
});
