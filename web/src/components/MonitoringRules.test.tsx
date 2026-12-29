import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AddSeriesView } from './AddSeriesView';
import { SeriesDetailView } from './SeriesDetailView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('Monitoring policy UI in AddSeriesView and SeriesDetailView', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('inherits Root Folder monitoring policy in AddSeriesView and supports per-series override', async () => {
    let addedPayload: Record<string, unknown> | null = null;
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/root-folders') {
        return jsonResponse({
          root_folders: [
            {
              id: 'rf-bd',
              name: 'BD Franco-Belge',
              path: '/datas/medias/BDs',
              media_type: 'bd',
              default_metadata_provider: 'bedetheque',
              default_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
              default_monitor_policy: 'main_only',
              default_monitor_specials: false,
              default_monitor_omnibuses: false,
              accessible: true,
              free_space_bytes: 1000,
              created_at: '2026-12-27T00:00:00Z',
              updated_at: '2026-12-27T00:00:00Z',
            },
          ],
        });
      }
      if (url.pathname === '/api/v1/metadata/search') {
        return jsonResponse({
          results: [
            {
              provider: 'bedetheque',
              external_id: '2753',
              external_url: 'https://www.bedetheque.com/serie-2753.html',
              title: 'Blacksad',
              publisher: 'Dargaud',
              start_year: 2000,
              issue_count: 11,
              synopsis: 'Noir detective',
              cover_url: '',
              media_type: 'bd',
            },
          ],
        });
      }
      if (url.pathname === '/api/v1/series' && init?.method === 'POST') {
        addedPayload = JSON.parse(String(init.body));
        return jsonResponse({ id: 'ser-1' });
      }
      return jsonResponse({}, 200);
    });

    const onAdded = vi.fn();
    render(<AddSeriesView onAdded={onAdded} />);

    fireEvent.change(screen.getByPlaceholderText(/Search series title/i), {
      target: { value: 'Blacksad' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Search' }));

    fireEvent.click(await screen.findByRole('button', { name: '+ Add to Library' }));
    expect(screen.getByLabelText(/Use Root Folder default/i)).toBeChecked();

    // Uncheck inherit to override for this series: main_only + specials (HS)
    fireEvent.click(screen.getByLabelText(/Use Root Folder default/i));
    fireEvent.click(screen.getByLabelText(/Specials \(HS\)/i));
    fireEvent.click(screen.getByRole('button', { name: 'Add to Library' }));

    await waitFor(() => {
      expect(addedPayload).toMatchObject({
        root_folder_id: 'rf-bd',
        provider: 'bedetheque',
        external_id: '2753',
        monitor_policy: 'main_only',
        monitor_specials: true,
        monitor_omnibuses: false,
      });
    });
    expect(onAdded).toHaveBeenCalledWith('ser-1');
  });

  it('allows editing series monitoring rules and applying to existing issues in SeriesDetailView', async () => {
    let patchPayload: Record<string, unknown> | null = null;
    const baseDetail = {
      id: 'ser-1',
      root_folder_id: 'rf-bd',
      root_folder_name: 'BD Franco-Belge',
      root_folder_path: '/datas/medias/BDs',
      folder_name: 'Thorgal',
      title: 'Thorgal',
      sort_title: 'thorgal',
      media_type: 'bd',
      primary_metadata_provider: 'bedetheque',
      status: 'continuing',
      publisher: 'Le Lombard',
      start_year: 1980,
      synopsis: '',
      cover_url: '',
      monitored: true,
      monitor_policy: 'main_only',
      monitor_specials: false,
      monitor_omnibuses: false,
      monitor_policy_inherited: true,
      root_folder_monitor_policy: 'main_only',
      root_folder_monitor_specials: false,
      root_folder_monitor_omnibuses: false,
      have_count: 1,
      total_count: 2,
      external_ids: [{ provider: 'bedetheque', external_id: '12', external_url: '' }],
      created_at: '2026-12-27T00:00:00Z',
      updated_at: '2026-12-27T00:00:00Z',
      issues: [
        {
          id: 'i1',
          series_id: 'ser-1',
          number: '1',
          sort_order: 1,
          issue_type: 'volume',
          title: 'La Magicienne trahie',
          release_date: '1980-01-01',
          isbn: '',
          writers: '',
          artists: '',
          cover_url: '',
          monitored: true,
          status: 'downloaded',
        },
        {
          id: 'i2',
          series_id: 'ser-1',
          number: 'HS1',
          sort_order: 1,
          issue_type: 'special',
          title: 'Aux origines',
          release_date: '2012-11-01',
          isbn: '',
          writers: '',
          artists: '',
          cover_url: '',
          monitored: false,
          status: 'unmonitored',
        },
      ],
    };

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/series/ser-1' && (!init?.method || init.method === 'GET')) {
        return jsonResponse(baseDetail);
      }
      if (url.pathname === '/api/v1/series/ser-1' && init?.method === 'PATCH') {
        patchPayload = JSON.parse(String(init.body));
        return jsonResponse({
          ...baseDetail,
          monitor_policy: 'all',
          monitor_specials: true,
          monitor_omnibuses: true,
          monitor_policy_inherited: false,
        });
      }
      return jsonResponse({}, 200);
    });

    render(<SeriesDetailView seriesId="ser-1" isAdmin={true} onBack={() => {}} />);
    expect(await screen.findByRole('heading', { name: 'Thorgal' })).toBeInTheDocument();
    expect(screen.getByText('Inherited')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Monitoring Rules/i }));
    fireEvent.click(screen.getByLabelText(/Inherit from Root Folder/i));
    fireEvent.change(screen.getByLabelText('Monitoring Preset'), { target: { value: 'all' } });
    fireEvent.click(screen.getByLabelText(/Apply to existing undownloaded issues/i));
    fireEvent.click(screen.getByRole('button', { name: 'Save Monitoring Rules' }));

    await waitFor(() => {
      expect(patchPayload).toMatchObject({
        monitor_policy: 'all',
        monitor_specials: true,
        monitor_omnibuses: true,
        apply_to_existing: true,
      });
    });
    expect(await screen.findByText('Series Override')).toBeInTheDocument();
  });

  it('pre-fills Series Folder Name from series_folder_template and only sends folder_name when customized', async () => {
    const addedPayloads: Record<string, unknown>[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/root-folders') {
        return jsonResponse({
          root_folders: [
            {
              id: 'rf-bd',
              name: 'BD Franco-Belge',
              path: '/datas/medias/BDs',
              media_type: 'bd',
              default_metadata_provider: 'bedetheque',
              default_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
              default_monitor_policy: 'main_only',
              default_monitor_specials: false,
              default_monitor_omnibuses: false,
              accessible: true,
              free_space_bytes: 1000,
              created_at: '2026-12-27T00:00:00Z',
              updated_at: '2026-12-27T00:00:00Z',
            },
          ],
        });
      }
      if (url.pathname === '/api/v1/settings/file-management') {
        return jsonResponse({
          series_folder_template: '{Series Title} - {Publisher} ({Year})',
          file_naming_template: '{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}',
          use_hardlinks: true,
          auto_convert_mode: 'cbr_to_cbz',
          embed_comicinfo: true,
          auto_sync_comicinfo: false,
          embed_comicinfo_pages: false,
          updated_at: '2026-12-27T00:00:00Z',
        });
      }
      if (url.pathname === '/api/v1/metadata/search') {
        return jsonResponse({
          results: [
            {
              provider: 'bedetheque',
              external_id: '2753',
              external_url: 'https://www.bedetheque.com/serie-2753.html',
              title: 'Iron Man: Titanium!',
              publisher: 'Marvel',
              start_year: 2010,
              issue_count: 1,
              synopsis: '',
              cover_url: '',
              media_type: 'comic',
            },
          ],
        });
      }
      if (url.pathname === '/api/v1/series' && init?.method === 'POST') {
        addedPayloads.push(JSON.parse(String(init.body)));
        return jsonResponse({ id: `ser-${addedPayloads.length}` });
      }
      return jsonResponse({}, 200);
    });

    render(<AddSeriesView onAdded={vi.fn()} />);

    fireEvent.change(screen.getByPlaceholderText(/Search series title/i), {
      target: { value: 'Iron Man' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Search' }));

    // 1. Untouched folder input shows rendered template preview and omits folder_name on submit
    fireEvent.click(await screen.findByRole('button', { name: '+ Add to Library' }));
    const folderInput = screen.getByLabelText(/Series Folder Name/i) as HTMLInputElement;
    expect(folderInput.value).toBe('Iron Man Titanium! - Marvel (2010)');
    fireEvent.click(screen.getByRole('button', { name: 'Add to Library' }));

    await waitFor(() => {
      expect(addedPayloads).toHaveLength(1);
    });
    expect(addedPayloads[0].folder_name).toBeUndefined();

    // 2. Customized folder input sends explicit folder_name override
    fireEvent.click(screen.getByRole('button', { name: '+ Add to Library' }));
    const folderInput2 = screen.getByLabelText(/Series Folder Name/i) as HTMLInputElement;
    fireEvent.change(folderInput2, { target: { value: 'Custom Iron Man' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add to Library' }));

    await waitFor(() => {
      expect(addedPayloads).toHaveLength(2);
    });
    expect(addedPayloads[1].folder_name).toBe('Custom Iron Man');
  });
});
