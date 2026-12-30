import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ActivityQueueView } from './ActivityQueueView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('ActivityQueueView & ManualImportModal', () => {
  it('filters already-imported queue items by default, runs auto-import, and executes manual import with overrides', async () => {
    const manualPayloads: unknown[] = [];
    let autoImportCalls = 0;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();

      if (url === '/api/v1/queue') {
        return jsonResponse({
          items: [
            {
              id: 'q-unmatched',
              client_id: 'c1',
              client_name: 'qBittorrent',
              client_type: 'qbittorrent',
              title: 'Mystery.Pack.T01-T02',
              status: 'completed',
              progress_pct: 100,
              size_bytes: 200_000_000,
              speed_bytes: 0,
              save_path: '/downloads/Mystery.Pack.T01-T02',
              local_path: '/downloads/Mystery.Pack.T01-T02',
              category: 'guttarr',
              added_at: '2026-12-28T08:00:00Z',
              import_state: 'partial',
              import_detail: '1 new to import · 1 on disk · 1 unmatched',
              file_count: 3,
            },
            {
              id: 'q-done',
              client_id: 'c1',
              client_name: 'qBittorrent',
              client_type: 'qbittorrent',
              title: 'Les.Vieux.Fourneaux.T09.CBR',
              status: 'completed',
              progress_pct: 100,
              size_bytes: 332_000_000,
              speed_bytes: 0,
              save_path: '/downloads/Les.Vieux.Fourneaux.T09.CBR',
              category: 'guttarr',
              added_at: '2026-12-27T20:00:00Z',
              import_state: 'imported',
              import_detail: 'Imported (1 file in library)',
              file_count: 1,
            },
          ],
        });
      }

      if (url === '/api/v1/jobs') {
        return jsonResponse({ jobs: [] });
      }

      if (url === '/api/v1/automation/tasks/import_completed/run') {
        autoImportCalls++;
        return jsonResponse({
          id: 'import_completed',
          name: 'Import Completed Downloads',
          enabled: true,
          interval_minutes: 5,
          last_status: 'ok',
          last_message: '1 imported',
        });
      }

      if (url === '/api/v1/import/inspect') {
        return jsonResponse({
          title: 'Mystery.Pack.T01-T02',
          local_path: '/downloads/Mystery.Pack.T01-T02',
          files: [
            {
              path: '/downloads/Mystery.Pack.T01-T02/YBJ_T01.cbz',
              relative_name: 'YBJ_T01.cbz',
              format: 'cbz',
              size_bytes: 80_000_000,
              series_id: 'ser-ybj',
              issue_id: 'iss-1',
              already_on_disk: true,
              alt_format_skipped: false,
              default_selected: false,
              note: 'Already on disk',
            },
            {
              path: '/downloads/Mystery.Pack.T01-T02/YBJ_T02.cbz',
              relative_name: 'YBJ_T02.cbz',
              format: 'cbz',
              size_bytes: 82_000_000,
              series_id: 'ser-ybj',
              issue_id: 'iss-2',
              already_on_disk: false,
              alt_format_skipped: false,
              default_selected: true,
              note: 'Ready to import',
            },
            {
              path: '/downloads/Mystery.Pack.T01-T02/Bonus_File.cbz',
              relative_name: 'Bonus_File.cbz',
              format: 'cbz',
              size_bytes: 38_000_000,
              already_on_disk: false,
              alt_format_skipped: false,
              default_selected: false,
              note: 'Select series & issue',
            },
          ],
        });
      }

      if (url === '/api/v1/series') {
        return jsonResponse({
          series: [
            { id: 'ser-ybj', title: 'Young Black Jack' },
            { id: 'ser-gaston', title: 'Gaston (2018)' },
          ],
        });
      }

      if (url === '/api/v1/series/ser-ybj') {
        return jsonResponse({
          id: 'ser-ybj',
          title: 'Young Black Jack',
          issues: [
            { id: 'iss-1', number: '1', title: 'Tome 1', file: { id: 'bf1', relative_path: 'T01.cbz' } },
            { id: 'iss-2', number: '2', title: 'Tome 2' },
            { id: 'iss-3', number: '3', title: 'Tome 3' },
          ],
        });
      }

      if (url === '/api/v1/series/ser-gaston') {
        return jsonResponse({
          id: 'ser-gaston',
          title: 'Gaston (2018)',
          issues: [{ id: 'g-23', number: '23', title: 'Des boum et des paf' }],
        });
      }

      if (url === '/api/v1/import/manual') {
        manualPayloads.push(JSON.parse(String(init?.body ?? '{}')));
        return jsonResponse({ imported: 2, skipped: 0 });
      }

      return jsonResponse({});
    });

    render(<ActivityQueueView isAdmin />);

    // Partial item visible, imported item hidden by default.
    expect(await screen.findByText('Mystery.Pack.T01-T02')).toBeInTheDocument();
    expect(screen.getByText('⚠ Pack / Partial')).toBeInTheDocument();
    expect(screen.queryByText('Les.Vieux.Fourneaux.T09.CBR')).not.toBeInTheDocument();

    // Toggling "Show already imported" reveals the imported item.
    fireEvent.click(screen.getByLabelText(/Show already imported/i));
    expect(screen.getByText('Les.Vieux.Fourneaux.T09.CBR')).toBeInTheDocument();
    expect(screen.getByText('✓ Imported')).toBeInTheDocument();

    // Quick "Run Auto-Import" triggers the scheduled task.
    fireEvent.click(screen.getByRole('button', { name: /Run Auto-Import/i }));
    await waitFor(() => {
      expect(autoImportCalls).toBe(1);
    });
    expect(await screen.findByText(/Auto-Import finished: 1 imported/i)).toBeInTheDocument();

    // Open Manual Import on the partial pack.
    const manualButtons = screen.getAllByRole('button', { name: '📥 Manual Import' });
    fireEvent.click(manualButtons[0]);

    expect(await screen.findByText('YBJ_T02.cbz')).toBeInTheDocument();
    expect(screen.getByText('Already on disk (skip)')).toBeInTheDocument();
    expect(screen.getByText('✓ Ready to import')).toBeInTheDocument();

    // Override Bonus_File.cbz to Gaston (2018) #23 — selecting a missing issue auto-checks it.
    fireEvent.change(screen.getByLabelText('Series for Bonus_File.cbz'), {
      target: { value: 'ser-gaston' },
    });
    await waitFor(() => {
      const issueSelect = screen.getByLabelText('Issue for Bonus_File.cbz') as HTMLSelectElement;
      expect(issueSelect.disabled).toBe(false);
    });
    fireEvent.change(screen.getByLabelText('Issue for Bonus_File.cbz'), {
      target: { value: 'g-23' },
    });

    // Submit should now import 2 selected files (YBJ_T02.cbz + Bonus_File.cbz).
    const importBtn = screen.getByRole('button', { name: /Import 2 selected file\(s\)/i });
    expect(importBtn).not.toBeDisabled();
    fireEvent.click(importBtn);

    await waitFor(() => {
      expect(manualPayloads).toHaveLength(1);
    });
    expect(manualPayloads[0]).toEqual({
      release_title: 'Mystery.Pack.T01-T02',
      items: [
        {
          path: '/downloads/Mystery.Pack.T01-T02/YBJ_T02.cbz',
          series_id: 'ser-ybj',
          issue_id: 'iss-2',
          replace_existing: false,
        },
        {
          path: '/downloads/Mystery.Pack.T01-T02/Bonus_File.cbz',
          series_id: 'ser-gaston',
          issue_id: 'g-23',
          replace_existing: false,
        },
      ],
    });
  });

  it('displays stalled badge & watcher status pill and applies live SSE queue updates silently', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url === '/api/v1/queue') {
        return jsonResponse({
          items: [
            {
              id: 'q-stuck',
              client_id: 'c1',
              client_name: 'qBittorrent',
              client_type: 'qbittorrent',
              title: 'Young.Black.Jack.T01-T05',
              status: 'stalled',
              progress_pct: 0,
              size_bytes: 424_000_000,
              speed_bytes: 0,
              category: 'guttarr',
              import_state: 'stalled',
              import_detail: 'Stalled (no peers / 0 B/s)',
            },
          ],
          watcher: {
            state: 'idle',
            poll_interval_ms: 0,
            active_count: 0,
            stalled_count: 1,
          },
        });
      }
      if (url === '/api/v1/jobs') {
        return jsonResponse({ jobs: [] });
      }
      return jsonResponse({});
    });

    render(<ActivityQueueView isAdmin />);

    expect(await screen.findByText('Young.Black.Jack.T01-T05')).toBeInTheDocument();
    expect(screen.getByText('⏸ Stalled')).toBeInTheDocument();
    expect(screen.getByText('Idle · 1 stalled')).toBeInTheDocument();

    // Live SSE snapshot arrives with an active download -> updates silently without loading spinner.
    act(() => {
      window.dispatchEvent(
        new CustomEvent('guttarr:queue-update', {
          detail: {
            items: [
              {
                id: 'q-live',
                client_id: 'c1',
                client_name: 'qBittorrent',
                client_type: 'qbittorrent',
                title: 'Gaston.T23.cbz',
                status: 'downloading',
                progress_pct: 64,
                size_bytes: 128_000_000,
                speed_bytes: 5_200_000,
                category: 'guttarr',
                import_state: 'downloading',
                import_detail: 'Downloading',
              },
              {
                id: 'q-stuck',
                client_id: 'c1',
                client_name: 'qBittorrent',
                client_type: 'qbittorrent',
                title: 'Young.Black.Jack.T01-T05',
                status: 'stalled',
                progress_pct: 0,
                size_bytes: 424_000_000,
                speed_bytes: 0,
                category: 'guttarr',
                import_state: 'stalled',
                import_detail: 'Stalled (no peers / 0 B/s)',
              },
            ],
            watcher: {
              state: 'active',
              poll_interval_ms: 4000,
              active_count: 1,
              stalled_count: 1,
            },
          },
        }),
      );
    });

    expect(screen.getByText('Gaston.T23.cbz')).toBeInTheDocument();
    expect(screen.getByText('Live (4s)')).toBeInTheDocument();
    const rows = screen.getAllByRole('row');
    expect(rows[1].textContent).toContain('Gaston.T23.cbz');
    expect(rows[2].textContent).toContain('Young.Black.Jack.T01-T05');
  });

  it('supports Manual Import from an arbitrary local folder via FolderBrowserModal', async () => {
    const inspectPayloads: unknown[] = [];
    const manualPayloads: unknown[] = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url === '/api/v1/queue') {
        return jsonResponse({ items: [] });
      }
      if (url === '/api/v1/jobs') {
        return jsonResponse({ jobs: [] });
      }
      if (url.startsWith('/api/v1/filesystem/browse')) {
        if (url.includes('Staging')) {
          return jsonResponse({
            path: '/datas/medias/Staging',
            parent: '/datas/medias',
            free_space_bytes: 50_000_000_000,
            directories: [],
          });
        }
        return jsonResponse({
          path: '/datas/medias',
          parent: '',
          free_space_bytes: 50_000_000_000,
          directories: [{ name: 'Staging', path: '/datas/medias/Staging' }],
        });
      }
      if (url === '/api/v1/import/inspect') {
        inspectPayloads.push(JSON.parse(String(init?.body ?? '{}')));
        return jsonResponse({
          title: 'Staging',
          local_path: '/datas/medias/Staging',
          files: [
            {
              path: '/datas/medias/Staging/Gaston.T23.cbz',
              relative_name: 'Gaston.T23.cbz',
              format: 'cbz',
              size_bytes: 120_000_000,
              series_id: 'ser-gaston',
              issue_id: 'g-23',
              already_on_disk: false,
              alt_format_skipped: false,
              default_selected: true,
              note: 'Ready to import',
            },
          ],
        });
      }
      if (url === '/api/v1/series') {
        return jsonResponse({ series: [{ id: 'ser-gaston', title: 'Gaston (2018)' }] });
      }
      if (url === '/api/v1/series/ser-gaston') {
        return jsonResponse({
          id: 'ser-gaston',
          title: 'Gaston (2018)',
          issues: [{ id: 'g-23', number: '23', title: 'Des boum et des paf' }],
        });
      }
      if (url === '/api/v1/import/manual') {
        manualPayloads.push(JSON.parse(String(init?.body ?? '{}')));
        return jsonResponse({ imported: 1, skipped: 0 });
      }
      return jsonResponse({});
    });

    render(<ActivityQueueView isAdmin />);

    fireEvent.click(await screen.findByRole('button', { name: /Manual Import from Folder/i }));
    expect(await screen.findByText('Select Folder to Import')).toBeInTheDocument();

    // Navigate into Staging directory and click Inspect Folder.
    fireEvent.click(await screen.findByText('Staging'));
    await waitFor(() => {
      expect(screen.getByDisplayValue('/datas/medias/Staging')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Inspect Folder' }));

    // ManualImportModal opens directly against /datas/medias/Staging with Change Folder button.
    expect(await screen.findByText('Gaston.T23.cbz')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Change Folder/i })).toBeInTheDocument();
    expect(inspectPayloads).toEqual([
      {
        title: 'Staging',
        save_path: '/datas/medias/Staging',
      },
    ]);

    fireEvent.click(screen.getByRole('button', { name: /Import 1 selected file\(s\)/i }));
    await waitFor(() => {
      expect(manualPayloads).toHaveLength(1);
    });
    expect(manualPayloads[0]).toEqual({
      release_title: 'Staging',
      items: [
        {
          path: '/datas/medias/Staging/Gaston.T23.cbz',
          series_id: 'ser-gaston',
          issue_id: 'g-23',
          replace_existing: false,
        },
      ],
    });
  });

  it('shows live Importing… badge via SSE, disables Manual Import on active row, and guards importing rows in ManualImportModal', async () => {
    let t07StillImporting = true;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url === '/api/v1/queue') {
        return jsonResponse({
          items: [
            {
              id: 'q-pdf',
              client_id: 'c1',
              client_name: 'qBittorrent',
              client_type: 'qbittorrent',
              title: 'Monstress.T07.TPB.PDF',
              status: 'completed',
              progress_pct: 100,
              size_bytes: 248_000_000,
              speed_bytes: 0,
              save_path: '/downloads/Monstress.T07.TPB.PDF',
              local_path: '/downloads/Monstress.T07.TPB.PDF',
              category: 'guttarr',
              import_state: 'pending_import',
              import_detail: 'Ready: 1 file(s) awaiting auto-import',
              file_count: 1,
            },
            {
              id: 'q-pack',
              client_id: 'c1',
              client_name: 'SABnzbd',
              client_type: 'sabnzbd',
              title: 'Monstress.Pack.PDF',
              status: 'completed',
              progress_pct: 100,
              size_bytes: 500_000_000,
              speed_bytes: 0,
              save_path: '/downloads/Monstress.Pack.PDF',
              local_path: '/downloads/Monstress.Pack.PDF',
              category: 'guttarr',
              import_state: 'partial',
              import_detail: '1 new to import',
              file_count: 2,
            },
          ],
          watcher: {
            state: 'idle',
            poll_interval_ms: 0,
            active_count: 0,
            stalled_count: 0,
          },
        });
      }
      if (url === '/api/v1/jobs') {
        return jsonResponse({ jobs: [] });
      }
      if (url === '/api/v1/download-clients') {
        return jsonResponse({
          clients: [
            {
              id: 'c1',
              name: 'SABnzbd',
              client_type: 'sabnzbd',
              remove_completed: true,
              enabled: true,
            },
          ],
        });
      }
      if (url === '/api/v1/import/inspect') {
        return jsonResponse({
          title: 'Monstress.Pack.PDF',
          local_path: '/downloads/Monstress.Pack.PDF',
          files: [
            {
              path: '/downloads/Monstress.Pack.PDF/Monstress.T07.pdf',
              relative_name: 'Monstress.T07.pdf',
              format: 'pdf',
              size_bytes: 248_000_000,
              series_id: 'ser-mon',
              issue_id: 'iss-7',
              already_on_disk: false,
              importing: t07StillImporting,
              alt_format_skipped: false,
              default_selected: !t07StillImporting,
              note: t07StillImporting ? 'Currently importing' : 'Ready to import',
            },
            {
              path: '/downloads/Monstress.Pack.PDF/Monstress.T08.pdf',
              relative_name: 'Monstress.T08.pdf',
              format: 'pdf',
              size_bytes: 252_000_000,
              series_id: 'ser-mon',
              issue_id: 'iss-8',
              already_on_disk: false,
              importing: false,
              alt_format_skipped: false,
              default_selected: true,
              note: 'Ready to import',
            },
          ],
        });
      }
      if (url === '/api/v1/series') {
        return jsonResponse({ series: [{ id: 'ser-mon', title: 'Monstress' }] });
      }
      if (url === '/api/v1/series/ser-mon') {
        return jsonResponse({
          id: 'ser-mon',
          title: 'Monstress',
          issues: [
            { id: 'iss-7', number: '7', title: 'Devourer' },
            { id: 'iss-8', number: '8', title: 'Inferno' },
          ],
        });
      }
      if (url === '/api/v1/import/manual') {
        return jsonResponse(
          { detail: 'import already in progress: file "Monstress.T08.pdf" is already being imported' },
          409,
        );
      }
      return jsonResponse({});
    });

    render(<ActivityQueueView isAdmin />);

    expect(await screen.findByText('Monstress.T07.TPB.PDF')).toBeInTheDocument();
    expect(screen.getByText('⏳ Pending Import')).toBeInTheDocument();

    // SSE pushes live "importing" state for Monstress.T07.TPB.PDF.
    act(() => {
      window.dispatchEvent(
        new CustomEvent('guttarr:queue-update', {
          detail: {
            items: [
              {
                id: 'q-pdf',
                client_id: 'c1',
                client_name: 'qBittorrent',
                client_type: 'qbittorrent',
                title: 'Monstress.T07.TPB.PDF',
                status: 'completed',
                progress_pct: 100,
                size_bytes: 248_000_000,
                speed_bytes: 0,
                save_path: '/downloads/Monstress.T07.TPB.PDF',
                local_path: '/downloads/Monstress.T07.TPB.PDF',
                category: 'guttarr',
                import_state: 'importing',
                import_detail: 'Auto-importing Monstress.T07.pdf…',
                file_count: 1,
              },
              {
                id: 'q-pack',
                client_id: 'c1',
                client_name: 'qBittorrent',
                client_type: 'qbittorrent',
                title: 'Monstress.Pack.PDF',
                status: 'completed',
                progress_pct: 100,
                size_bytes: 500_000_000,
                speed_bytes: 0,
                save_path: '/downloads/Monstress.Pack.PDF',
                local_path: '/downloads/Monstress.Pack.PDF',
                category: 'guttarr',
                import_state: 'partial',
                import_detail: '1 new to import',
                file_count: 2,
              },
            ],
            watcher: {
              state: 'idle',
              poll_interval_ms: 0,
              active_count: 0,
              stalled_count: 0,
            },
          },
        }),
      );
    });

    // Importing row sorts first, displays live badge + detail, and disables its action button.
    const rows = screen.getAllByRole('row');
    expect(rows[1].textContent).toContain('Monstress.T07.TPB.PDF');
    expect(screen.getByText('Importing…')).toBeInTheDocument();
    expect(screen.getByText('Auto-importing Monstress.T07.pdf…')).toBeInTheDocument();
    const importingBtn = screen.getByRole('button', { name: '⏳ Importing…' });
    expect(importingBtn).toBeDisabled();

    // Open Manual Import on the partial pack where T07 is actively importing.
    const manualBtn = screen.getByRole('button', { name: '📥 Manual Import' });
    fireEvent.click(manualBtn);

    expect(await screen.findByText('Monstress.T07.pdf')).toBeInTheDocument();
    expect(screen.getByText(/currently being imported/i)).toBeInTheDocument();
    const busyCheckbox = screen.getByLabelText('Select Monstress.T07.pdf') as HTMLInputElement;
    expect(busyCheckbox.disabled).toBe(true);
    expect(busyCheckbox.checked).toBe(false);

    // Importing sibling counts as an unfinished remaining file -> post-import NZB cleanup MUST default unchecked!
    const cleanupCheckbox = await screen.findByLabelText(/Remove NZB from SABnzbd history/i) as HTMLInputElement;
    expect(cleanupCheckbox.checked).toBe(false);
    expect(screen.getByText(/1 unselected file\(s\) remain/i)).toBeInTheDocument();

    // Submitting T08 when backend returns 409 Conflict shows the error clearly.
    fireEvent.click(screen.getByRole('button', { name: /Import 1 selected file\(s\)/i }));
    expect(await screen.findByText(/import already in progress/i)).toBeInTheDocument();

    // When the background import of T07 finishes/fails and SSE fires, T07 refreshes and becomes selectable again!
    t07StillImporting = false;
    act(() => {
      window.dispatchEvent(new CustomEvent('guttarr:queue-update', { detail: { items: [] } }));
    });
    await waitFor(() => {
      expect((screen.getByLabelText('Select Monstress.T07.pdf') as HTMLInputElement).disabled).toBe(false);
    });
    expect((screen.getByLabelText('Select Monstress.T07.pdf') as HTMLInputElement).checked).toBe(true);
  });
});
