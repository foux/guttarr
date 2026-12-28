import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FolderBrowserModal } from './FolderBrowserModal';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('FolderBrowserModal', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('browses directories, supports breadcrumbs, parent navigation, filtering, hidden toggle, and selection', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      const path = url.searchParams.get('path') ?? '';
      const includeHidden = url.searchParams.get('include_hidden') === 'true';

      if (path === '/datas/medias' || path === '') {
        const directories = [
          { name: 'BDs', path: '/datas/medias/BDs' },
          { name: 'Mangas', path: '/datas/medias/Mangas' },
        ];
        if (includeHidden) {
          directories.unshift({ name: '.Recycle.Bin', path: '/datas/medias/.Recycle.Bin' });
        }
        return jsonResponse({
          path: '/datas/medias',
          parent: '/datas',
          free_space_bytes: 1024 * 1024 * 1024 * 50,
          directories,
        });
      }

      if (path === '/datas/medias/BDs') {
        return jsonResponse({
          path: '/datas/medias/BDs',
          parent: '/datas/medias',
          free_space_bytes: 1024 * 1024 * 1024 * 50,
          directories: [{ name: 'Tous-publics', path: '/datas/medias/BDs/Tous-publics' }],
        });
      }

      if (path === '/datas') {
        return jsonResponse({
          path: '/datas',
          parent: '/',
          free_space_bytes: 1024 * 1024 * 1024 * 50,
          directories: [{ name: 'medias', path: '/datas/medias' }],
        });
      }

      return jsonResponse({ detail: 'directory not found' }, 404);
    });

    const onSelect = vi.fn();
    const onClose = vi.fn();

    render(
      <FolderBrowserModal
        initialPath="/datas/medias"
        onSelect={onSelect}
        onClose={onClose}
      />,
    );

    // Initial listing loaded
    expect(await screen.findByRole('button', { name: /BDs/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Mangas/i })).toBeInTheDocument();
    expect(screen.getByText('50.0 GB free')).toBeInTheDocument();

    // Filter subfolders
    fireEvent.change(screen.getByPlaceholderText('Filter subfolders…'), {
      target: { value: 'man' },
    });
    expect(screen.queryByRole('button', { name: /BDs/i })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Mangas/i })).toBeInTheDocument();

    // Clear filter and toggle hidden folders
    fireEvent.change(screen.getByPlaceholderText('Filter subfolders…'), {
      target: { value: '' },
    });
    fireEvent.click(screen.getByLabelText('Show hidden folders'));
    expect(await screen.findByRole('button', { name: /\.Recycle\.Bin/i })).toBeInTheDocument();

    // Drill down into BDs
    fireEvent.click(screen.getByRole('button', { name: /BDs/i }));
    expect(await screen.findByRole('button', { name: /Tous-publics/i })).toBeInTheDocument();

    // Navigate back to parent via ".."
    fireEvent.click(screen.getByRole('button', { name: /\.\. \(Parent directory\)/i }));
    expect(await screen.findByRole('button', { name: /Mangas/i })).toBeInTheDocument();

    // Navigate via breadcrumb to /datas
    fireEvent.click(screen.getByRole('button', { name: 'datas' }));
    const listbox = screen.getByRole('listbox', { name: 'Subdirectories' });
    expect(await within(listbox).findByRole('button', { name: /medias/i })).toBeInTheDocument();

    // Select current folder (/datas)
    fireEvent.click(screen.getByRole('button', { name: 'Select Folder' }));
    expect(onSelect).toHaveBeenCalledWith('/datas');
    expect(fetchSpy).toHaveBeenCalled();
  });

  it('displays server error on invalid path and allows resetting to default root', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      const path = url.searchParams.get('path') ?? '';
      if (path.includes('..')) {
        return jsonResponse({ detail: 'invalid path: directory traversal segments are not allowed' }, 400);
      }
      return jsonResponse({
        path: '/datas/medias',
        parent: '/datas',
        free_space_bytes: 0,
        directories: [{ name: 'BDs', path: '/datas/medias/BDs' }],
      });
    });

    render(<FolderBrowserModal initialPath="/datas/medias" onSelect={vi.fn()} onClose={vi.fn()} />);
    expect(await screen.findByRole('button', { name: /BDs/i })).toBeInTheDocument();

    const pathInput = screen.getByLabelText('Directory path');
    fireEvent.change(pathInput, { target: { value: '/datas/medias/../../etc' } });
    fireEvent.click(screen.getByRole('button', { name: 'Go' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(/traversal segments are not allowed/i);
    expect(screen.getByRole('button', { name: 'Select Folder' })).toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: 'Return to default root' }));
    expect(await screen.findByRole('button', { name: /BDs/i })).toBeInTheDocument();
  });

  it('falls back to default root if initialPath does not exist', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
      const path = url.searchParams.get('path') ?? '';
      if (path === '/missing/path') {
        return jsonResponse({ detail: 'directory not found' }, 404);
      }
      return jsonResponse({
        path: '/',
        parent: '',
        free_space_bytes: 0,
        directories: [{ name: 'datas', path: '/datas' }],
      });
    });

    render(<FolderBrowserModal initialPath="/missing/path" onSelect={vi.fn()} onClose={vi.fn()} />);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: /datas/i })).toBeInTheDocument();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
