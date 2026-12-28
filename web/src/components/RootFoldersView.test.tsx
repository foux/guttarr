import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { RootFoldersView } from './RootFoldersView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('RootFoldersView with Folder Browser and Edit support', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('lets an admin pick a path via the folder browser when adding a root folder', async () => {
    let createdPayload: Record<string, unknown> | null = null;
    const folders = [
      {
        id: 'rf-1',
        name: 'Existing BD',
        path: '/datas/medias/BDs',
        media_type: 'bd',
        default_metadata_provider: 'bedetheque',
        default_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
        default_monitor_policy: 'main_only',
        default_monitor_specials: false,
        default_monitor_omnibuses: false,
        accessible: true,
        free_space_bytes: 1024 * 1024 * 1024,
        created_at: '2026-12-27T00:00:00Z',
        updated_at: '2026-12-27T00:00:00Z',
      },
    ];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/root-folders' && (!init?.method || init.method === 'GET')) {
        return jsonResponse({ root_folders: folders });
      }
      if (url.pathname === '/api/v1/root-folders' && init?.method === 'POST') {
        createdPayload = JSON.parse(String(init.body));
        return jsonResponse({ id: 'rf-2', ...createdPayload, accessible: true, free_space_bytes: 0 });
      }
      if (url.pathname === '/api/v1/filesystem/browse') {
        const path = url.searchParams.get('path') ?? '';
        if (path === '' || path === '/') {
          return jsonResponse({
            path: '/datas/medias',
            parent: '/datas',
            free_space_bytes: 1024 * 1024 * 1024,
            directories: [{ name: 'Mangas', path: '/datas/medias/Mangas' }],
          });
        }
        if (path === '/datas/medias/Mangas') {
          return jsonResponse({
            path: '/datas/medias/Mangas',
            parent: '/datas/medias',
            free_space_bytes: 1024 * 1024 * 1024,
            directories: [],
          });
        }
      }
      return jsonResponse({}, 200);
    });

    render(<RootFoldersView isAdmin={true} />);
    expect(await screen.findByText('Existing BD')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '+ Add Root Folder' }));
    fireEvent.click(screen.getByRole('button', { name: /Browse/i }));

    fireEvent.click(await screen.findByRole('button', { name: /Mangas/i }));
    await waitFor(() => {
      expect(screen.getByText('No subdirectories here')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Select Folder' }));

    expect(screen.getByLabelText('Filesystem Path')).toHaveValue('/datas/medias/Mangas');
    // Auto-filled library name when empty
    expect(screen.getByLabelText('Library Name')).toHaveValue('Mangas');

    fireEvent.click(screen.getByRole('button', { name: 'Save Library' }));

    await waitFor(() => {
      expect(createdPayload).toMatchObject({
        name: 'Mangas',
        path: '/datas/medias/Mangas',
      });
    });
  });

  it('lets an admin edit an existing root folder using the folder browser', async () => {
    let updatedPayload: Record<string, unknown> | null = null;
    const folders = [
      {
        id: 'rf-1',
        name: 'BDs Tous Publics',
        path: '/datas/medias/BDs',
        media_type: 'bd',
        default_metadata_provider: 'bedetheque',
        default_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
        default_monitor_policy: 'main_only',
        default_monitor_specials: false,
        default_monitor_omnibuses: false,
        accessible: true,
        free_space_bytes: 1024 * 1024 * 1024,
        created_at: '2026-12-27T00:00:00Z',
        updated_at: '2026-12-27T00:00:00Z',
      },
    ];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/root-folders' && (!init?.method || init.method === 'GET')) {
        return jsonResponse({ root_folders: folders });
      }
      if (url.pathname === '/api/v1/root-folders/rf-1' && init?.method === 'PUT') {
        updatedPayload = JSON.parse(String(init.body));
        return jsonResponse({ id: 'rf-1', ...updatedPayload, accessible: true, free_space_bytes: 0 });
      }
      if (url.pathname === '/api/v1/filesystem/browse') {
        const path = url.searchParams.get('path') ?? '';
        if (path === '/datas/medias/BDs') {
          return jsonResponse({
            path: '/datas/medias/BDs',
            parent: '/datas/medias',
            free_space_bytes: 1024 * 1024 * 1024,
            directories: [{ name: 'Tous-publics', path: '/datas/medias/BDs/Tous-publics' }],
          });
        }
        if (path === '/datas/medias/BDs/Tous-publics') {
          return jsonResponse({
            path: '/datas/medias/BDs/Tous-publics',
            parent: '/datas/medias/BDs',
            free_space_bytes: 1024 * 1024 * 1024,
            directories: [],
          });
        }
      }
      return jsonResponse({}, 200);
    });

    render(<RootFoldersView isAdmin={true} />);
    expect(await screen.findByText('BDs Tous Publics')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
    expect(screen.getByRole('heading', { name: 'Edit Root Folder' })).toBeInTheDocument();
    expect(screen.getByLabelText('Library Name')).toHaveValue('BDs Tous Publics');
    expect(screen.getByLabelText('Filesystem Path')).toHaveValue('/datas/medias/BDs');

    fireEvent.click(screen.getByRole('button', { name: /Browse/i }));
    fireEvent.click(await screen.findByRole('button', { name: /Tous-publics/i }));
    await waitFor(() => {
      expect(screen.getByText('No subdirectories here')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Select Folder' }));

    expect(screen.getByLabelText('Filesystem Path')).toHaveValue('/datas/medias/BDs/Tous-publics');
    // Existing library name must remain unchanged during edit
    expect(screen.getByLabelText('Library Name')).toHaveValue('BDs Tous Publics');

    fireEvent.click(screen.getByRole('button', { name: 'Update Library' }));

    await waitFor(() => {
      expect(updatedPayload).toMatchObject({
        name: 'BDs Tous Publics',
        path: '/datas/medias/BDs/Tous-publics',
      });
    });
  });

  it('allows configuring default monitoring policy, specials, and omnibuses on a root folder', async () => {
    let createdPayload: Record<string, unknown> | null = null;
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      if (url.pathname === '/api/v1/root-folders' && (!init?.method || init.method === 'GET')) {
        return jsonResponse({
          root_folders: [
            {
              id: 'rf-1',
              name: 'BD Franco-Belge',
              path: '/datas/medias/BDs',
              media_type: 'bd',
              default_metadata_provider: 'bedetheque',
              default_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
              default_monitor_policy: 'main_only',
              default_monitor_specials: true,
              default_monitor_omnibuses: false,
              accessible: true,
              free_space_bytes: 1024 * 1024 * 1024,
              created_at: '2026-12-27T00:00:00Z',
              updated_at: '2026-12-27T00:00:00Z',
            },
          ],
        });
      }
      if (url.pathname === '/api/v1/root-folders' && init?.method === 'POST') {
        createdPayload = JSON.parse(String(init.body));
        return jsonResponse({ id: 'rf-2', ...createdPayload, accessible: true, free_space_bytes: 0 });
      }
      return jsonResponse({}, 200);
    });

    render(<RootFoldersView isAdmin={true} />);
    expect(await screen.findByText(/Main \+ HS/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '+ Add Root Folder' }));
    fireEvent.change(screen.getByLabelText('Library Name'), { target: { value: 'Mangas' } });
    fireEvent.change(screen.getByLabelText('Filesystem Path'), { target: { value: '/datas/medias/Mangas' } });
    fireEvent.change(screen.getByLabelText('Monitoring Preset'), { target: { value: 'future' } });
    fireEvent.click(screen.getByLabelText(/Specials \(HS\)/i));
    fireEvent.click(screen.getByRole('button', { name: 'Save Library' }));

    await waitFor(() => {
      expect(createdPayload).toMatchObject({
        name: 'Mangas',
        default_monitor_policy: 'future',
        default_monitor_specials: true,
        default_monitor_omnibuses: false,
      });
    });
  });
});
