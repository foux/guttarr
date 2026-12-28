import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LibraryView } from './LibraryView';
import { SeriesDetailView } from './SeriesDetailView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

afterEach(() => {
  vi.restoreAllMocks();
  window.localStorage.clear();
});

describe('Bulk Actions UI', () => {
  it('supports Library grid bulk select, dry-run preview, item exclusion, and launching a job', async () => {
    const captured: { runBody: Record<string, unknown> | null } = { runBody: null };

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = init?.method ?? 'GET';

      if (url.startsWith('/api/v1/series')) {
        return jsonResponse({
          series: [
            {
              id: 's-1',
              root_folder_id: 'rf-1',
              root_folder_name: 'BDs',
              root_folder_path: '/datas/BDs',
              folder_name: 'Asterix',
              title: 'Astérix',
              sort_title: 'asterix',
              media_type: 'bd',
              primary_metadata_provider: 'bedetheque',
              status: 'continuing',
              publisher: 'Dargaud',
              start_year: 1961,
              synopsis: '',
              cover_url: '',
              monitored: true,
              monitor_policy: 'main_only',
              monitor_specials: false,
              monitor_omnibuses: false,
              monitor_policy_inherited: true,
              have_count: 2,
              total_count: 3,
              external_ids: [],
              created_at: '2026-01-01T00:00:00Z',
              updated_at: '2026-01-01T00:00:00Z',
            },
          ],
        });
      }
      if (url === '/api/v1/root-folders') {
        return jsonResponse({ root_folders: [] });
      }
      if (url === '/api/v1/bulk/library-status') {
        return jsonResponse({
          statuses: [
            {
              series_id: 's-1',
              unenriched_count: 2,
              outdated_comicinfo_count: 1,
              needs_rename_count: 2,
              folder_needs_rename: true,
              convertible_count: 0,
            },
          ],
        });
      }
      if (url === '/api/v1/bulk/preview' && method === 'POST') {
        return jsonResponse({
          action: 'refresh_books',
          groups: [
            {
              series_id: 's-1',
              series_title: 'Astérix',
              provider: 'bedetheque',
              eligible_count: 2,
              skipped_count: 1,
              items: [
                {
                  key: 'iss:i1',
                  kind: 'issue',
                  series_id: 's-1',
                  issue_id: 'i1',
                  label: '#1 — Astérix le Gaulois',
                  detail: 'Bedetheque album page (per-album summary)',
                  provider: 'bedetheque',
                },
                {
                  key: 'iss:i2',
                  kind: 'issue',
                  series_id: 's-1',
                  issue_id: 'i2',
                  label: '#2 — La Serpe d’or',
                  detail: 'Bedetheque album page (per-album summary)',
                  provider: 'bedetheque',
                },
                {
                  key: 'iss:i3',
                  kind: 'issue',
                  series_id: 's-1',
                  issue_id: 'i3',
                  label: '#40 — L’Iris blanc',
                  detail: 'Bedetheque album page',
                  provider: 'bedetheque',
                  skip_reason: 'No file on disk',
                },
              ],
            },
          ],
          total_eligible: 2,
          total_skipped: 1,
          provider_load: [
            {
              provider: 'bedetheque',
              display_name: 'Bedetheque',
              requests: 2,
              rate_limit_rpm: 20,
              estimated_seconds: 6,
            },
          ],
          total_estimated_seconds: 6,
        });
      }
      if (url === '/api/v1/bulk/run' && method === 'POST') {
        captured.runBody = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        return jsonResponse({ job_id: 'job-42', action: 'refresh_books', total: 1, skipped: 2 }, 202);
      }
      return jsonResponse({});
    });

    const onSelectSeries = vi.fn();
    render(
      <LibraryView
        isAdmin={true}
        onSelectSeries={onSelectSeries}
        onAddSeries={vi.fn()}
        onImportExisting={vi.fn()}
      />,
    );

    // Enter Bulk Select mode
    fireEvent.click(await screen.findByRole('button', { name: /Bulk Select/i }));

    // Clicking the card in bulk mode selects it rather than navigating
    fireEvent.click(await screen.findByText('Astérix'));
    expect(onSelectSeries).not.toHaveBeenCalled();
    expect(screen.getByText('1 series selected')).toBeInTheDocument();

    // Open Dry-Run modal for Refresh Books
    fireEvent.click(screen.getByRole('button', { name: /Refresh Books/i }));

    // Provider load estimate and items render
    expect(await screen.findByText(/Bedetheque: 2 req/i)).toBeInTheDocument();
    expect(screen.getByText('#1 — Astérix le Gaulois')).toBeInTheDocument();
    expect(screen.getByText('#2 — La Serpe d’or')).toBeInTheDocument();

    // Exclude item #2
    fireEvent.click(screen.getByLabelText(/#2 — La Serpe d’or/i));
    const runBtn = screen.getByRole('button', { name: /Run on 1 item\(s\)/i });
    fireEvent.click(runBtn);

    await waitFor(() => {
      expect(captured.runBody).not.toBeNull();
    });
    expect(captured.runBody?.action).toBe('refresh_books');
    expect(captured.runBody?.excluded_keys).toEqual(['iss:i2']);
  });

  it('preserves monitor stars and all columns in SeriesDetailView bulk mode and supports bulk monitoring', async () => {
    let bulkMonitorPayload: Record<string, unknown> | null = null;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = init?.method ?? 'GET';

      if (url === '/api/v1/series/s-1') {
        return jsonResponse({
          id: 's-1',
          root_folder_id: 'rf-1',
          root_folder_name: 'Comics US',
          root_folder_path: '/datas/Comics',
          folder_name: 'Batman (2016)',
          title: 'Batman (2016)',
          sort_title: 'batman (2016)',
          media_type: 'comic',
          primary_metadata_provider: 'comicvine',
          status: 'continuing',
          publisher: 'DC Comics',
          start_year: 2016,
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
          external_ids: [{ provider: 'comicvine', external_id: '91273', external_url: '' }],
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
          issues: [
            {
              id: 'i-1',
              series_id: 's-1',
              number: '1',
              sort_order: 1,
              issue_type: 'issue',
              title: 'I Am Gotham Part 1',
              release_date: '2016-06-15',
              isbn: '',
              writers: '',
              artists: '',
              cover_url: '',
              monitored: true,
              status: 'downloaded',
              file: {
                id: 'bf-1',
                series_id: 's-1',
                issue_id: 'i-1',
                relative_path: 'Batman 01.cbz',
                format: 'cbz',
                size_bytes: 1024 * 1024,
                page_count: 24,
                is_hardlinked: false,
                created_at: '2026-01-01T00:00:00Z',
              },
            },
            {
              id: 'i-2',
              series_id: 's-1',
              number: '2',
              sort_order: 2,
              issue_type: 'issue',
              title: 'I Am Gotham Part 2',
              release_date: '2016-07-06',
              isbn: '',
              writers: '',
              artists: '',
              cover_url: '',
              monitored: false,
              status: 'unmonitored',
            },
          ],
        });
      }
      if (url === '/api/v1/series/s-1/rename-preview') {
        return jsonResponse({
          items: [
            {
              book_file_id: 'bf-1',
              issue_id: 'i-1',
              issue_number: '1',
              current_path: 'Batman 01.cbz',
              new_path: 'Batman (2016) - T01.cbz',
              format: 'cbz',
              needs_rename: true,
              needs_conversion: false,
              comicinfo_synced: false,
            },
          ],
        });
      }
      if (url === '/api/v1/issues/bulk-monitor' && method === 'POST') {
        bulkMonitorPayload = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        return jsonResponse({ updated: 2 });
      }
      return jsonResponse({});
    });

    render(<SeriesDetailView seriesId="s-1" isAdmin={true} onBack={vi.fn()} />);

    // Enter Bulk Select mode
    fireEvent.click(await screen.findByRole('button', { name: /Bulk Select/i }));

    // Existing columns & monitor stars are preserved
    expect(screen.getByLabelText('Toggle monitor for 1')).toBeInTheDocument();
    expect(screen.getByLabelText('Toggle monitor for 2')).toBeInTheDocument();
    expect(screen.getByText('2016-06-15')).toBeInTheDocument();
    expect(screen.getByLabelText('Inspect ComicInfo for 1')).toBeInTheDocument();

    // Quick select All and bulk monitor
    fireEvent.click(screen.getByRole('button', { name: 'All' }));
    expect(screen.getByText('2 book(s) selected')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /★ Monitor$/i }));
    await waitFor(() => {
      expect(bulkMonitorPayload).toEqual({
        issue_ids: ['i-1', 'i-2'],
        monitored: true,
      });
    });
  });
});
