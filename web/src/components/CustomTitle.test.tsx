import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AddSeriesView } from './AddSeriesView';
import { SeriesDetailView } from './SeriesDetailView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('Custom Series Title UI (#74)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('edits custom title in SeriesDetailView with Komga warning when both actions are checked and runs selected actions', async () => {
    let detail = {
      id: 'ser-bb',
      root_folder_id: 'rf-bd',
      root_folder_name: 'BDs',
      root_folder_path: '/datas/medias/BDs',
      folder_name: 'Boule et Bill -02- (Édition actuelle) - Dupuis (1999)',
      title: 'Boule et Bill -02- (Édition actuelle)',
      provider_title: 'Boule et Bill -02- (Édition actuelle)',
      custom_title: '',
      sort_title: 'boule et bill -02- (édition actuelle)',
      media_type: 'bd' as const,
      primary_metadata_provider: 'bedetheque',
      status: 'continuing' as const,
      publisher: 'Dupuis',
      start_year: 1999,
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
      have_count: 1,
      total_count: 1,
      tracked_file_count: 1,
      tracked_file_bytes: 50_000_000,
      external_ids: [{ provider: 'bedetheque', external_id: '9900', external_url: '' }],
      created_at: '2026-12-27T00:00:00Z',
      updated_at: '2026-12-27T00:00:00Z',
      issues: [],
    };

    const calls: { method: string; path: string; body?: unknown }[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      const method = init?.method || 'GET';
      if (url.pathname === '/api/v1/settings/file-management') {
        return jsonResponse({
          series_folder_template: '{Series Title} - {Publisher} ({Year})',
          file_naming_template: '{Series Title} - T{Issue:00} - {Issue Title}.{Ext}',
          use_hardlinks: true,
          auto_convert_mode: 'cbr_to_cbz',
          embed_comicinfo: true,
          auto_sync_comicinfo: false,
          embed_comicinfo_pages: false,
          updated_at: '2026-12-27T00:00:00Z',
        });
      }
      if (url.pathname === '/api/v1/series/ser-bb' && method === 'GET') {
        return jsonResponse(detail);
      }
      if (url.pathname === '/api/v1/series/ser-bb' && method === 'PATCH') {
        const body = JSON.parse(String(init?.body));
        calls.push({ method, path: url.pathname, body });
        detail = {
          ...detail,
          custom_title: body.custom_title,
          title: body.custom_title || detail.provider_title,
        };
        return jsonResponse(detail);
      }
      if (url.pathname === '/api/v1/series/ser-bb/rename-folder' && method === 'POST') {
        calls.push({ method, path: url.pathname });
        detail = { ...detail, folder_name: 'Boule et Bill - Dupuis (1999)' };
        return jsonResponse({ renamed: true, folder_name: detail.folder_name });
      }
      if (url.pathname === '/api/v1/series/ser-bb/rename' && method === 'POST') {
        calls.push({ method, path: url.pathname });
        return jsonResponse({ processed: 1, skipped: 0 });
      }
      if (url.pathname === '/api/v1/series/ser-bb/sync-metadata' && method === 'POST') {
        calls.push({ method, path: url.pathname });
        return jsonResponse({ processed: 1, skipped: 0 });
      }
      return jsonResponse({}, 200);
    });

    render(<SeriesDetailView seriesId="ser-bb" isAdmin={true} onBack={vi.fn()} />);
    expect(await screen.findByRole('heading', { name: 'Boule et Bill -02- (Édition actuelle)' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Edit Title/i }));
    const dialog = screen.getByRole('dialog');

    // Suggest clean strips "-02- (Édition actuelle)" -> "Boule et Bill".
    fireEvent.click(within(dialog).getByRole('button', { name: /Suggest clean/i }));
    const input = within(dialog).getByLabelText(/Custom Title/i) as HTMLInputElement;
    expect(input.value).toBe('Boule et Bill');
    expect(within(dialog).getByText('Boule et Bill - Dupuis (1999)')).toBeInTheDocument();
    expect(within(dialog).getByText('<Series>Boule et Bill</Series>')).toBeInTheDocument();

    // Both disk action checkboxes default unchecked and Komga warning only appears when both are checked.
    const chkRename = within(dialog).getByLabelText(/Rename series folder & files now/i);
    const chkSync = within(dialog).getByLabelText(/Re-sync ComicInfo\.xml now/i);
    expect(chkRename).not.toBeChecked();
    expect(chkSync).not.toBeChecked();
    expect(within(dialog).queryByText(/Komga \/ Kavita reading history tip/i)).not.toBeInTheDocument();

    fireEvent.click(chkRename);
    fireEvent.click(chkSync);
    expect(within(dialog).getByText(/Komga \/ Kavita reading history tip/i)).toBeInTheDocument();

    // Uncheck Sync so only Rename runs (preserving Komga hash continuity).
    fireEvent.click(chkSync);
    expect(within(dialog).queryByText(/Komga \/ Kavita reading history tip/i)).not.toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole('button', { name: /Save & Rename Now/i }));

    await waitFor(() => {
      expect(calls).toEqual([
        { method: 'PATCH', path: '/api/v1/series/ser-bb', body: { custom_title: 'Boule et Bill' } },
        { method: 'POST', path: '/api/v1/series/ser-bb/rename-folder' },
        { method: 'POST', path: '/api/v1/series/ser-bb/rename' },
      ]);
    });
    expect(await screen.findByRole('heading', { name: 'Boule et Bill' })).toBeInTheDocument();
    expect(screen.getByText(/Provider title:/i)).toBeInTheDocument();
  });

  it('supports optional Custom Title in AddSeriesView and updates folder preview dynamically', async () => {
    const addedPayloads: Record<string, unknown>[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/root-folders') {
        return jsonResponse({
          root_folders: [
            {
              id: 'rf-bd',
              name: 'BDs',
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
          file_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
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
              external_id: '9900',
              external_url: 'https://www.bedetheque.com/serie-9900.html',
              title: 'Boule et Bill -02- (Édition actuelle)',
              publisher: 'Dupuis',
              start_year: 1999,
              issue_count: 46,
              synopsis: '',
              cover_url: '',
              media_type: 'bd',
            },
          ],
        });
      }
      if (url.pathname === '/api/v1/series' && init?.method === 'POST') {
        addedPayloads.push(JSON.parse(String(init.body)));
        return jsonResponse({ id: 'ser-bb' });
      }
      return jsonResponse({}, 200);
    });

    render(<AddSeriesView onAdded={vi.fn()} />);
    fireEvent.change(screen.getByPlaceholderText(/Search series title/i), { target: { value: 'Boule et Bill' } });
    fireEvent.click(screen.getByRole('button', { name: 'Search' }));
    fireEvent.click(await screen.findByRole('button', { name: '+ Add to Library' }));

    const dialog = screen.getByRole('dialog');
    const customInput = within(dialog).getByLabelText(/Custom Title/i);
    fireEvent.change(customInput, { target: { value: 'Boule et Bill' } });

    const folderInput = within(dialog).getByLabelText(/Series Folder Name/i) as HTMLInputElement;
    expect(folderInput.value).toBe('Boule et Bill - Dupuis (1999)');

    fireEvent.click(within(dialog).getByRole('button', { name: 'Add to Library' }));
    await waitFor(() => {
      expect(addedPayloads).toHaveLength(1);
      expect(addedPayloads[0]).toMatchObject({
        custom_title: 'Boule et Bill',
      });
    });
    expect(addedPayloads[0].folder_name).toBeUndefined();
  });

  it('preserves unresolved {Publisher} and {Year} tokens in AddSeriesView folder preview when search result omits them', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/root-folders') {
        return jsonResponse({
          root_folders: [
            {
              id: 'rf-bd',
              name: 'BDs',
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
          file_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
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
              external_id: '5511',
              external_url: 'https://www.bedetheque.com/serie-5511.html',
              title: 'Garfield (1980)',
              publisher: '',
              start_year: 0,
              issue_count: 0,
              synopsis: '',
              cover_url: '',
              media_type: 'bd',
            },
          ],
        });
      }
      return jsonResponse({}, 200);
    });

    render(<AddSeriesView onAdded={vi.fn()} />);
    fireEvent.change(screen.getByPlaceholderText(/Search series title/i), { target: { value: 'Garfield' } });
    fireEvent.click(screen.getByRole('button', { name: 'Search' }));
    fireEvent.click(await screen.findByRole('button', { name: '+ Add to Library' }));

    const dialog = screen.getByRole('dialog');
    const folderInput = within(dialog).getByLabelText(/Series Folder Name/i) as HTMLInputElement;
    expect(folderInput.value).toBe('Garfield (1980) - {Publisher} ({Year})');

    fireEvent.click(within(dialog).getByRole('button', { name: /Suggest clean/i }));
    expect(folderInput.value).toBe('Garfield - {Publisher} ({Year})');
    expect(within(dialog).getByText(/will be resolved from bedetheque on add/i)).toBeInTheDocument();
  });
});
