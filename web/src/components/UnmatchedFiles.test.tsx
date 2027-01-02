import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { SeriesDetail } from '../lib/api';
import { LibraryView } from './LibraryView';
import { SeriesDetailView } from './SeriesDetailView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function makeAsterixDetail(): SeriesDetail {
  return {
    id: 'ser-ast',
    root_folder_id: 'rf-bds',
    root_folder_name: 'BDs',
    root_folder_path: '/datas/medias/BDs/Tous-publics',
    folder_name: 'Astérix - Dargaud (1961)',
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
    root_folder_monitor_policy: 'main_only',
    root_folder_monitor_specials: false,
    root_folder_monitor_omnibuses: false,
    have_count: 1,
    total_count: 2,
    unmatched_file_count: 2,
    external_ids: [{ provider: 'bedetheque', external_id: '59', external_url: '' }],
    created_at: '2026-12-27T00:00:00Z',
    updated_at: '2026-12-27T00:00:00Z',
    unmatched_files: [
      {
        id: 'bf-unm-32',
        series_id: 'ser-ast',
        relative_path: 'Astérix 032 (2003).cbz',
        format: 'cbz',
        size_bytes: 101_113_804,
        page_count: 56,
        is_hardlinked: false,
        created_at: '2026-12-27T00:00:00Z',
      },
      {
        id: 'bf-unm-extra',
        series_id: 'ser-ast',
        relative_path: 'Astérix Bonus.cbr',
        format: 'cbr',
        size_bytes: 42_000_000,
        page_count: 0,
        is_hardlinked: false,
        created_at: '2026-12-27T00:00:00Z',
      },
    ],
    issues: [
      {
        id: 'iss-32pub',
        series_id: 'ser-ast',
        number: '32 Pub',
        sort_order: 32,
        issue_type: 'special',
        title: 'Astérix et la rentrée gauloise',
        release_date: '2003-08-27',
        isbn: '',
        writers: '',
        artists: '',
        cover_url: '',
        monitored: true,
        status: 'downloaded',
        file: {
          id: 'bf-32pub',
          series_id: 'ser-ast',
          issue_id: 'iss-32pub',
          relative_path: 'Astérix - T32 Pub - Astérix et la rentrée gauloise.cbz',
          format: 'cbz',
          size_bytes: 128_980_355,
          page_count: 64,
          is_hardlinked: false,
          created_at: '2026-12-27T00:00:00Z',
        },
      },
      {
        id: 'iss-hs1',
        series_id: 'ser-ast',
        number: 'HS1',
        sort_order: 100,
        issue_type: 'special',
        title: 'Comment Obélix est tombé dans la marmite',
        release_date: '1989-03-01',
        isbn: '',
        writers: '',
        artists: '',
        cover_url: '',
        monitored: false,
        status: 'unmonitored',
      },
    ],
  };
}

describe('Unmatched files management UI (#143)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    localStorage.clear();
  });

  it('displays unmatched badges and filters series by unmatched files in LibraryView', async () => {
    const seriesPayload = {
      series: [
        {
          ...makeAsterixDetail(),
          unmatched_file_count: 2,
        },
        {
          ...makeAsterixDetail(),
          id: 'ser-tin',
          title: 'Tintin',
          sort_title: 'tintin',
          unmatched_file_count: 0,
        },
      ],
    };

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/series') return jsonResponse(seriesPayload);
      if (url.pathname === '/api/v1/root-folders') {
        return jsonResponse({ root_folders: [{ id: 'rf-bds', name: 'BDs', path: '/datas/medias/BDs' }] });
      }
      return jsonResponse({}, 200);
    });

    render(
      <LibraryView
        isAdmin={true}
        onSelectSeries={vi.fn()}
        onAddSeries={vi.fn()}
        onImportExisting={vi.fn()}
      />,
    );

    expect(await screen.findByText('Astérix')).toBeInTheDocument();
    expect(screen.getByText('Tintin')).toBeInTheDocument();
    expect(screen.getByText(/2 unmatched/i)).toBeInTheDocument();

    // Quick unmatched filter button filters to only series with unmatched files and exposes aria-pressed.
    const quickBtn = screen.getByRole('button', { name: /Unmatched \(1\)/i });
    expect(quickBtn).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(quickBtn);
    expect(quickBtn).toHaveAttribute('aria-pressed', 'true');

    expect(screen.getByText('Astérix')).toBeInTheDocument();
    expect(screen.queryByText('Tintin')).not.toBeInTheDocument();
    expect(screen.getByText(/State: Has unmatched files/i)).toBeInTheDocument();
  });

  it('renders Unmatched Files section, supports Match modal with replace & unchecked-by-default rename, Unmatch, and Bulk Delete', async () => {
    const matchCalls: Array<{ path: string; body: Record<string, unknown> }> = [];
    const unmatchCalls: string[] = [];
    const bulkDeleteCalls: Array<Record<string, unknown>> = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/series/ser-ast' && (!init?.method || init.method === 'GET')) {
        return jsonResponse(makeAsterixDetail());
      }
      if (url.pathname === '/api/v1/settings/file-management') {
        return jsonResponse({
          series_folder_template: '{Series Title}',
          file_naming_template: '{Series Title} - T{Issue:00} - {Issue Title}',
          use_hardlinks: true,
          auto_convert_mode: 'cbr_to_cbz',
          embed_comicinfo: true,
          auto_sync_comicinfo: true,
          recycle_bin_enabled: true,
          recycle_bin_path: '/datas/medias/.recycle-bin',
          recycle_bin_cleanup_days: 7,
        });
      }
      if (url.pathname.endsWith('/match') && init?.method === 'POST') {
        matchCalls.push({ path: url.pathname, body: JSON.parse(String(init.body)) });
        return jsonResponse({
          book_file: { id: 'bf-unm-32', relative_path: 'Astérix 032 (2003).cbz', issue_id: 'iss-32pub' },
          issue: makeAsterixDetail().issues[0],
          replaced_count: 1,
          renamed: false,
          comicinfo_synced: false,
        });
      }
      if (url.pathname.endsWith('/unmatch') && init?.method === 'POST') {
        unmatchCalls.push(url.pathname);
        return jsonResponse({
          book_file: { id: 'bf-32pub', relative_path: 'Astérix - T32 Pub - Astérix et la rentrée gauloise.cbz' },
          issue: { ...makeAsterixDetail().issues[0], status: 'wanted', file: undefined },
        });
      }
      if (url.pathname === '/api/v1/book-files/delete' && init?.method === 'POST') {
        bulkDeleteCalls.push(JSON.parse(String(init.body)));
        return jsonResponse({ deleted: 2, skipped: 0 });
      }
      return jsonResponse({}, 200);
    });

    render(<SeriesDetailView seriesId="ser-ast" isAdmin={true} onBack={vi.fn()} />);

    expect(await screen.findByText(/Unmatched Files on Disk/i)).toBeInTheDocument();
    expect(screen.getAllByText('Astérix 032 (2003).cbz').length).toBeGreaterThan(0);

    // 1. Open Match modal for Astérix 032 (2003).cbz.
    const matchButtons = screen.getAllByRole('button', { name: /Match to Issue/i });
    fireEvent.click(matchButtons[0]);

    const dialog = screen.getByRole('dialog');
    // Rename & sync checkbox MUST be unchecked by default (Komga/BookOrbit safety).
    const renameCheck = within(dialog).getByLabelText(/Rename file & sync ComicInfo\.xml/i);
    expect(renameCheck).not.toBeChecked();

    // Select 32 Pub (already has file) -> requires explicit Replace existing file confirmation.
    fireEvent.click(within(dialog).getByLabelText(/32 Pub/i));
    const submitBtn = within(dialog).getByRole('button', { name: /Replace & Match File/i });
    expect(submitBtn).toBeDisabled();

    const replaceCheck = within(dialog).getByLabelText(/Replace existing file/i);
    fireEvent.click(replaceCheck);
    expect(submitBtn).not.toBeDisabled();

    fireEvent.click(submitBtn);
    await waitFor(() => {
      expect(matchCalls).toHaveLength(1);
    });
    expect(matchCalls[0]).toEqual({
      path: '/api/v1/book-files/bf-unm-32/match',
      body: {
        issue_id: 'iss-32pub',
        replace_existing: true,
        rename_and_sync: false,
      },
    });

    // 2. Unmatch a matched issue file.
    fireEvent.click(screen.getByRole('button', { name: /Unmatch file for 32 Pub/i }));
    const unmatchDialog = screen.getByRole('dialog');
    fireEvent.click(within(unmatchDialog).getByRole('button', { name: 'Unmatch File' }));
    await waitFor(() => {
      expect(unmatchCalls).toEqual(['/api/v1/book-files/bf-32pub/unmatch']);
    });

    // 3. Select all unmatched files and bulk delete.
    fireEvent.click(screen.getByLabelText(/Select all unmatched files/i));
    fireEvent.click(screen.getByRole('button', { name: /Delete Selected \(2\)/i }));
    const delDialog = screen.getByRole('dialog');
    expect(within(delDialog).getByText(/\/datas\/medias\/\.recycle-bin/i)).toBeInTheDocument();
    fireEvent.click(within(delDialog).getByRole('button', { name: /Move to Recycle Bin/i }));
    await waitFor(() => {
      expect(bulkDeleteCalls).toEqual([{ book_file_ids: ['bf-unm-32', 'bf-unm-extra'] }]);
    });
  });

  it('lists all attached files on multi-file replace, keeps filter input when active, and renders dialog/partial errors', async () => {
    const multiDetail = makeAsterixDetail();
    multiDetail.issues[0] = {
      ...multiDetail.issues[0],
      files: [
        multiDetail.issues[0].file!,
        {
          id: 'bf-32pub-alt',
          series_id: 'ser-ast',
          issue_id: 'iss-32pub',
          relative_path: 'Astérix - T32 Pub - Alt Edition.cbr',
          format: 'cbr',
          size_bytes: 55_000_000,
          page_count: 64,
          is_hardlinked: false,
          created_at: '2026-12-27T00:00:00Z',
        },
      ],
    };

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/series/ser-ast' && (!init?.method || init.method === 'GET')) {
        return jsonResponse(multiDetail);
      }
      if (url.pathname === '/api/v1/settings/file-management') {
        return jsonResponse({ recycle_bin_enabled: false, recycle_bin_path: '' });
      }
      if (url.pathname.endsWith('/unmatch') && init?.method === 'POST') {
        return jsonResponse({ detail: 'unmatch failed on server' }, 500);
      }
      if (url.pathname.startsWith('/api/v1/book-files/bf-unm-32') && init?.method === 'DELETE') {
        return jsonResponse({ detail: 'permission denied' }, 500);
      }
      if (url.pathname === '/api/v1/book-files/delete' && init?.method === 'POST') {
        return jsonResponse({ deleted: 1, skipped: 0, errors: ['bf-unm-extra: EACCES'] });
      }
      return jsonResponse({}, 200);
    });

    render(<SeriesDetailView seriesId="ser-ast" isAdmin={true} onBack={vi.fn()} />);
    expect(await screen.findByText(/Unmatched Files on Disk/i)).toBeInTheDocument();

    // 1. Multi-file replace lists BOTH attached files before accepting consent.
    const matchButtons = screen.getAllByRole('button', { name: /Match to Issue/i });
    fireEvent.click(matchButtons[0]);
    const matchDialog = screen.getByRole('dialog');
    expect(within(matchDialog).getByText(/already has 2 files on disk/i)).toBeInTheDocument();
    expect(within(matchDialog).getByText('Astérix - T32 Pub - Alt Edition.cbr')).toBeInTheDocument();
    expect(within(matchDialog).getByLabelText(/Replace all 2 existing files/i)).toBeInTheDocument();
    fireEvent.click(within(matchDialog).getByRole('button', { name: 'Cancel' }));

    // 2. Unmatch dialog reflects remaining attached file and renders errors inline.
    fireEvent.click(screen.getByRole('button', { name: /Unmatch file for 32 Pub/i }));
    const unmatchDialog = screen.getByRole('dialog');
    expect(within(unmatchDialog).getByText(/will remain/i)).toBeInTheDocument();
    expect(within(unmatchDialog).getByText(/1 other attached file/i)).toBeInTheDocument();
    fireEvent.click(within(unmatchDialog).getByRole('button', { name: 'Unmatch File' }));
    expect(await within(unmatchDialog).findByRole('alert')).toHaveTextContent(/unmatch failed on server/i);
    fireEvent.click(within(unmatchDialog).getByRole('button', { name: 'Cancel' }));

    // 3. Single delete error renders inline inside the open delete dialog.
    fireEvent.click(screen.getByRole('button', { name: /Delete unmatched file Astérix 032 \(2003\)\.cbz/i }));
    const delDialog = screen.getByRole('dialog');
    fireEvent.click(within(delDialog).getByRole('button', { name: /Delete Permanently/i }));
    expect(await within(delDialog).findByRole('alert')).toHaveTextContent(/permission denied/i);
    fireEvent.click(within(delDialog).getByRole('button', { name: 'Cancel' }));

    // 4. Bulk delete partial errors remain visible AFTER refresh completes.
    fireEvent.click(screen.getByLabelText(/Select all unmatched files/i));
    fireEvent.click(screen.getByRole('button', { name: /Delete Selected \(2\)/i }));
    const bulkDelDialog = screen.getByRole('dialog');
    fireEvent.click(within(bulkDelDialog).getByRole('button', { name: /Delete Permanently/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/EACCES/i);
  });
});
