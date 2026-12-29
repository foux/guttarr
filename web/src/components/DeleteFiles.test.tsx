import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SeriesDetailView } from './SeriesDetailView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function makeSeriesDetail() {
  return {
    id: 'ser-hulk',
    root_folder_id: 'rf-comics',
    root_folder_name: 'Comics',
    root_folder_path: '/datas/medias/Comics',
    folder_name: 'Hulk - Marvel (2014)',
    title: 'Hulk',
    sort_title: 'hulk',
    media_type: 'comic',
    primary_metadata_provider: 'comicvine',
    status: 'ended',
    publisher: 'Marvel',
    start_year: 2014,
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
    have_count: 2,
    total_count: 3,
    external_ids: [{ provider: 'comicvine', external_id: '72793', external_url: '' }],
    created_at: '2026-12-27T00:00:00Z',
    updated_at: '2026-12-27T00:00:00Z',
    issues: [
      {
        id: 'iss-1',
        series_id: 'ser-hulk',
        number: '1',
        sort_order: 1,
        issue_type: 'volume',
        title: 'Banner D.O.A. (Part 1)',
        release_date: '2014-04-16',
        isbn: '',
        writers: '',
        artists: '',
        cover_url: '',
        monitored: true,
        status: 'downloaded',
        file: {
          id: 'bf-1',
          series_id: 'ser-hulk',
          issue_id: 'iss-1',
          relative_path: 'Hulk - T01 - Banner D.O.A. (2014).cbz',
          format: 'cbz',
          size_bytes: 65_431_142,
          page_count: 32,
          is_hardlinked: true,
          created_at: '2026-12-27T00:00:00Z',
        },
      },
      {
        id: 'iss-2',
        series_id: 'ser-hulk',
        number: '2',
        sort_order: 2,
        issue_type: 'volume',
        title: 'Banner D.O.A. (Part 2)',
        release_date: '2014-05-07',
        isbn: '',
        writers: '',
        artists: '',
        cover_url: '',
        monitored: false,
        status: 'downloaded',
        file: {
          id: 'bf-2',
          series_id: 'ser-hulk',
          issue_id: 'iss-2',
          relative_path: 'Hulk - T02 - Banner D.O.A. (2014).cbz',
          format: 'cbz',
          size_bytes: 60_817_408,
          page_count: 28,
          is_hardlinked: false,
          created_at: '2026-12-27T00:00:00Z',
        },
      },
      {
        id: 'iss-3',
        series_id: 'ser-hulk',
        number: '3',
        sort_order: 3,
        issue_type: 'volume',
        title: 'Banner D.O.A. (Part 3)',
        release_date: '2014-05-21',
        isbn: '',
        writers: '',
        artists: '',
        cover_url: '',
        monitored: true,
        status: 'wanted',
      },
    ],
  };
}

describe('SeriesDetailView file and series deletion modals (#66)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('requires confirmation to remove a series and supports optional disk deletion checkbox', async () => {
    const deleteCalls: string[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/series/ser-hulk' && (!init?.method || init.method === 'GET')) {
        return jsonResponse(makeSeriesDetail());
      }
      if (url.pathname === '/api/v1/series/ser-hulk' && init?.method === 'DELETE') {
        deleteCalls.push(`${url.pathname}${url.search}`);
        return new Response(null, { status: 204 });
      }
      return jsonResponse({}, 200);
    });

    const onBack = vi.fn();
    render(<SeriesDetailView seriesId="ser-hulk" isAdmin={true} onBack={onBack} />);
    expect(await screen.findByRole('heading', { name: 'Hulk' })).toBeInTheDocument();

    // Clicking Remove opens the confirmation modal instead of deleting immediately.
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
    expect(deleteCalls).toHaveLength(0);
    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText(/Remove “Hulk” from Library/i)).toBeInTheDocument();
    expect(within(dialog).getByText('/datas/medias/Comics/Hulk - Marvel (2014)')).toBeInTheDocument();

    const diskCheckbox = within(dialog).getByLabelText(/Also delete series folder and files from disk/i);
    expect(diskCheckbox).not.toBeChecked();

    // Confirming while unchecked removes from DB only (no delete_files=true).
    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove from Library' }));
    await waitFor(() => {
      expect(deleteCalls).toEqual(['/api/v1/series/ser-hulk']);
    });

    // Re-open, check the disk deletion box -> CTA switches to "Remove & Delete Files" and sends delete_files=true.
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
    const dialog2 = screen.getByRole('dialog');
    const diskCheckbox2 = within(dialog2).getByLabelText(/Also delete series folder and files from disk/i);
    expect(diskCheckbox2).not.toBeChecked();
    fireEvent.click(diskCheckbox2);
    expect(diskCheckbox2).toBeChecked();
    fireEvent.click(within(dialog2).getByRole('button', { name: 'Remove & Delete Files' }));

    await waitFor(() => {
      expect(deleteCalls).toEqual(['/api/v1/series/ser-hulk', '/api/v1/series/ser-hulk?delete_files=true']);
    });
    expect(onBack).toHaveBeenCalledTimes(2);
  });

  it('deletes a single issue file with confirmation and supports bulk file deletion', async () => {
    let detail = makeSeriesDetail();
    const calls: { method: string; path: string; body?: unknown }[] = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      const method = init?.method || 'GET';
      if (url.pathname === '/api/v1/series/ser-hulk' && method === 'GET') {
        return jsonResponse(detail);
      }
      if (url.pathname === '/api/v1/issues/iss-1/file' && method === 'DELETE') {
        calls.push({ method, path: url.pathname });
        detail = {
          ...detail,
          have_count: 1,
          issues: detail.issues.map((i) =>
            i.id === 'iss-1' ? { ...i, status: 'wanted', file: undefined } : i,
          ),
        };
        return jsonResponse(detail.issues[0]);
      }
      if (url.pathname === '/api/v1/issues/delete-files' && method === 'POST') {
        const body = JSON.parse(String(init?.body));
        calls.push({ method, path: url.pathname, body });
        detail = {
          ...detail,
          have_count: 0,
          issues: detail.issues.map((i) =>
            body.issue_ids.includes(i.id)
              ? { ...i, status: i.monitored ? 'wanted' : 'unmonitored', file: undefined }
              : i,
          ),
        };
        return jsonResponse({ deleted: 1, skipped: 0 });
      }
      return jsonResponse({}, 200);
    });

    render(<SeriesDetailView seriesId="ser-hulk" isAdmin={true} onBack={vi.fn()} />);
    expect(await screen.findByRole('heading', { name: 'Hulk' })).toBeInTheDocument();

    // Delete button appears for downloaded issues (iss-1, iss-2) and not for wanted issue (iss-3).
    expect(screen.getByRole('button', { name: 'Delete file for 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Delete file for 2' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete file for 3' })).not.toBeInTheDocument();

    // 1. Delete single issue file (iss-1) with confirmation showing filename.
    fireEvent.click(screen.getByRole('button', { name: 'Delete file for 1' }));
    expect(screen.getByText('Hulk - T01 - Banner D.O.A. (2014).cbz')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Delete File' }));

    await waitFor(() => {
      expect(calls).toContainEqual({ method: 'DELETE', path: '/api/v1/issues/iss-1/file' });
    });
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Delete file for 1' })).not.toBeInTheDocument();
    });

    // 2. Bulk select iss-2 and delete via sticky bar.
    fireEvent.click(screen.getByRole('button', { name: /Bulk Select/i }));
    fireEvent.click(screen.getByLabelText('Select issue 2'));
    fireEvent.click(screen.getByRole('button', { name: /Delete Files \(1\)/i }));
    expect(screen.getByText('Hulk - T02 - Banner D.O.A. (2014).cbz')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Delete File' }));

    await waitFor(() => {
      expect(calls).toContainEqual({
        method: 'POST',
        path: '/api/v1/issues/delete-files',
        body: { issue_ids: ['iss-2'] },
      });
    });
  });

  it('lists all attached files for multi-file issues, uses tracked_file_count, and preserves bulk errors across reload', async () => {
    const base = makeSeriesDetail();
    const multiDetail = {
      ...base,
      tracked_file_count: 4,
      tracked_file_bytes: 200_000_000,
      issues: [
        {
          ...base.issues[0],
          files: [
            base.issues[0].file!,
            {
              id: 'bf-1-pdf',
              series_id: 'ser-hulk',
              issue_id: 'iss-1',
              relative_path: 'Hulk - T01 - Banner D.O.A. (2014).pdf',
              format: 'pdf' as const,
              size_bytes: 12_000_000,
              page_count: 32,
              is_hardlinked: false,
              created_at: '2026-12-27T00:00:00Z',
            },
          ],
        },
        ...base.issues.slice(1),
      ],
    };

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      const method = init?.method || 'GET';
      if (url.pathname === '/api/v1/series/ser-hulk' && method === 'GET') {
        return jsonResponse(multiDetail);
      }
      if (url.pathname === '/api/v1/issues/delete-files' && method === 'POST') {
        return jsonResponse({ deleted: 1, skipped: 0, errors: ['iss-2: permission denied'] });
      }
      return jsonResponse({}, 200);
    });

    render(<SeriesDetailView seriesId="ser-hulk" isAdmin={true} onBack={vi.fn()} />);
    expect(await screen.findByRole('heading', { name: 'Hulk' })).toBeInTheDocument();

    // Remove Series modal shows tracked_file_count (4, including unassigned/multi-file rows).
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
    const removeDialog = screen.getByRole('dialog');
    expect(within(removeDialog).getByText(/4 tracked file\(s\)/i)).toBeInTheDocument();
    fireEvent.click(within(removeDialog).getByRole('button', { name: 'Cancel' }));

    // Single issue modal lists BOTH files for iss-1.
    fireEvent.click(screen.getByRole('button', { name: 'Delete file for 1' }));
    const issueDialog = screen.getByRole('dialog');
    expect(within(issueDialog).getByText('Hulk - T01 - Banner D.O.A. (2014).cbz')).toBeInTheDocument();
    expect(within(issueDialog).getByText('Hulk - T01 - Banner D.O.A. (2014).pdf')).toBeInTheDocument();
    expect(within(issueDialog).getByRole('button', { name: 'Delete 2 Files' })).toBeInTheDocument();
    fireEvent.click(within(issueDialog).getByRole('button', { name: 'Cancel' }));

    // Bulk deletion error remains visible after loadSeries(true) reload.
    fireEvent.click(screen.getByRole('button', { name: /Bulk Select/i }));
    fireEvent.click(screen.getByLabelText('Select issue 2'));
    fireEvent.click(screen.getByRole('button', { name: /Delete Files \(1\)/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete File' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(/permission denied/i);
  });
});
