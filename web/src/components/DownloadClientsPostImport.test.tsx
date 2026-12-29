import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DownloadClientsSettingsView } from './DownloadClientsSettingsView';
import { ManualImportModal } from './ManualImportModal';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function jsonResp(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('DownloadClientsSettingsView Edit & Post-Import Handling (#81)', () => {
  it('renders post-import badges and edits an existing qBittorrent client in place via PUT', async () => {
    let putBody: Record<string, unknown> | null = null;
    const clients = [
      {
        id: 'dl-qbit',
        name: 'qBittorrent',
        client_type: 'qbittorrent',
        url: 'http://qbittorrent:8080',
        username: 'admin',
        has_secret: true,
        category: 'guttarr',
        post_import_category: '',
        remove_completed: false,
        priority: 1,
        enabled: true,
        created_at: '2026-12-29T00:00:00Z',
      },
      {
        id: 'dl-sab',
        name: 'SABnzbd',
        client_type: 'sabnzbd',
        url: 'http://sabnzbd:8080',
        username: '',
        has_secret: true,
        category: 'guttarr',
        post_import_category: '',
        remove_completed: true,
        priority: 2,
        enabled: true,
        created_at: '2026-12-29T00:00:00Z',
      },
    ];

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method || 'GET';
        if (url === '/api/v1/download-clients' && method === 'GET') {
          return jsonResp({ clients });
        }
        if (url === '/api/v1/download-clients/dl-qbit' && method === 'PUT') {
          putBody = JSON.parse(String(init?.body || '{}'));
          clients[0] = {
            ...clients[0],
            post_import_category: String(putBody?.post_import_category || ''),
          };
          return jsonResp(clients[0]);
        }
        return jsonResp({});
      }),
    );

    render(<DownloadClientsSettingsView isAdmin={true} />);

    expect(await screen.findByText('Post-import category: none')).toBeInTheDocument();
    expect(screen.getByText(/Remove completed NZB & folder/)).toBeInTheDocument();

    const editBtns = screen.getAllByRole('button', { name: 'Edit' });
    fireEvent.click(editBtns[0]);

    expect(screen.getByText('Edit qBittorrent')).toBeInTheDocument();
    const postInput = screen.getByLabelText(/Post-Import Category/i);
    fireEvent.change(postInput, { target: { value: 'guttarr-imported' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

    await waitFor(() => {
      expect(putBody).not.toBeNull();
    });
    expect(putBody).toMatchObject({
      name: 'qBittorrent',
      category: 'guttarr',
      post_import_category: 'guttarr-imported',
      remove_completed: false,
    });
    expect(await screen.findByText('guttarr-imported')).toBeInTheDocument();
  });

  it('shows pre-checked post-import checkbox in ManualImportModal for queue items and sends apply_post_import', async () => {
    let manualBody: Record<string, unknown> | null = null;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method || 'GET';
        if (url === '/api/v1/download-clients') {
          return jsonResp({
            clients: [
              {
                id: 'dl-qbit',
                name: 'qBittorrent',
                client_type: 'qbittorrent',
                url: 'http://qbittorrent:8080',
                username: 'admin',
                has_secret: true,
                category: 'guttarr',
                post_import_category: 'guttarr-imported',
                remove_completed: false,
                priority: 1,
                enabled: true,
                created_at: '2026-12-29T00:00:00Z',
              },
            ],
          });
        }
        if (url === '/api/v1/import/inspect') {
          return jsonResp({
            title: 'Marques.T02.cbz',
            local_path: '/downloads/Marques.T02.cbz',
            files: [
              {
                path: '/downloads/Marques.T02.cbz',
                relative_name: 'Marques.T02.cbz',
                format: 'cbz',
                size_bytes: 12000,
                series_id: 'ser-1',
                issue_id: 'iss-2',
                already_on_disk: false,
                alt_format_skipped: false,
                default_selected: true,
                note: 'Ready to import',
              },
            ],
          });
        }
        if (url === '/api/v1/series') {
          return jsonResp({
            series: [{ id: 'ser-1', title: 'Marqués' }],
          });
        }
        if (url === '/api/v1/series/ser-1') {
          return jsonResp({
            id: 'ser-1',
            title: 'Marqués',
            issues: [{ id: 'iss-2', number: '2', title: 'Tome 2' }],
          });
        }
        if (url === '/api/v1/import/manual' && method === 'POST') {
          manualBody = JSON.parse(String(init?.body || '{}'));
          return jsonResp({
            imported: 1,
            skipped: 0,
            post_import_action: 'moved torrent to category "guttarr-imported"',
          });
        }
        return jsonResp({});
      }),
    );

    const onImported = vi.fn();
    render(
      <ManualImportModal
        item={{
          id: 'hash-m2',
          client_id: 'dl-qbit',
          title: 'Marques.T02.cbz',
          save_path: '/downloads/Marques.T02.cbz',
        }}
        onClose={vi.fn()}
        onImported={onImported}
      />,
    );

    const checkbox = (await screen.findByLabelText(
      /Move torrent to category "guttarr-imported" after import/i,
    )) as HTMLInputElement;
    expect(checkbox.checked).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: /Import 1 selected file/i }));

    await waitFor(() => {
      expect(manualBody).not.toBeNull();
    });
    expect(manualBody).toMatchObject({
      client_id: 'dl-qbit',
      download_id: 'hash-m2',
      apply_post_import: true,
    });
    expect(onImported).toHaveBeenCalledWith(expect.stringContaining('moved torrent to category "guttarr-imported"'));
  });
});
