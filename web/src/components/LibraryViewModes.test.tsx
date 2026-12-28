import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LibraryView } from './LibraryView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const SAMPLE_SERIES = [
  {
    id: 's-alix',
    root_folder_id: 'rf-bd',
    root_folder_name: 'BDs',
    root_folder_path: '/datas/BDs',
    folder_name: 'Alix',
    title: 'Alix',
    sort_title: 'alix',
    media_type: 'bd',
    primary_metadata_provider: 'bedetheque',
    status: 'continuing',
    publisher: 'Lombard',
    start_year: 1956,
    synopsis: '',
    cover_url: '',
    monitored: true,
    monitor_policy: 'main_only',
    monitor_specials: false,
    monitor_omnibuses: false,
    monitor_policy_inherited: true,
    have_count: 44,
    total_count: 45,
    external_ids: [],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 's-boys',
    root_folder_id: 'rf-comics',
    root_folder_name: 'Comics',
    root_folder_path: '/datas/Comics',
    folder_name: 'The Boys',
    title: 'The Boys',
    sort_title: 'boys',
    media_type: 'comic',
    primary_metadata_provider: 'comicvine',
    status: 'ended',
    publisher: 'Panini',
    start_year: 2008,
    synopsis: '',
    cover_url: '',
    monitored: false,
    monitor_policy: 'main_only',
    monitor_specials: false,
    monitor_omnibuses: false,
    monitor_policy_inherited: true,
    have_count: 10,
    total_count: 19,
    external_ids: [],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('LibraryView view modes, sorting, and unified Filters popover', () => {
  it('switches between Posters, Table, and Compact modes with persistence, unified filters, and bulk select', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.startsWith('/api/v1/series')) {
        return jsonResponse({ series: SAMPLE_SERIES });
      }
      if (url === '/api/v1/root-folders') {
        return jsonResponse({
          root_folders: [
            { id: 'rf-bd', name: 'BDs' },
            { id: 'rf-comics', name: 'Comics' },
          ],
        });
      }
      if (url === '/api/v1/bulk/library-status') {
        return jsonResponse({ statuses: [] });
      }
      return jsonResponse({});
    });

    const onSelectSeries = vi.fn();
    render(
      <LibraryView
        isAdmin
        onSelectSeries={onSelectSeries}
        onAddSeries={vi.fn()}
        onImportExisting={vi.fn()}
      />,
    );

    expect(await screen.findByText('Alix')).toBeInTheDocument();
    expect(screen.getByText('The Boys')).toBeInTheDocument();

    // Switch to Table view and persist in localStorage.
    fireEvent.click(screen.getByRole('button', { name: /Table/i }));
    expect(localStorage.getItem('guttarr.library.viewMode')).toBe('table');
    expect(screen.getByRole('table')).toBeInTheDocument();

    // Sort by Most Missing via dropdown -> The Boys (9 missing) comes before Alix (1 missing).
    fireEvent.change(screen.getByLabelText('Sort library'), { target: { value: 'missing:desc' } });
    const rows = screen.getAllByRole('row');
    expect(rows[1].textContent).toContain('The Boys');
    expect(rows[2].textContent).toContain('Alix');

    // Open unified Filters popover, filter by Provider = comicvine -> only The Boys visible + active chip.
    fireEvent.click(screen.getByRole('button', { name: /Filters/i }));
    fireEvent.change(screen.getByLabelText('Filter by Provider'), {
      target: { value: 'comicvine' },
    });
    expect(screen.getByText('The Boys')).toBeInTheDocument();
    expect(screen.queryByText('Alix')).not.toBeInTheDocument();
    expect(screen.getByText('Provider: comicvine')).toBeInTheDocument();

    // Removing chip restores both series.
    fireEvent.click(screen.getByRole('button', { name: 'Remove Provider: comicvine' }));
    expect(screen.getByText('Alix')).toBeInTheDocument();

    // Switch to Compact view and verify Bulk Select toggles selection without navigating.
    fireEvent.click(screen.getByRole('button', { name: /Compact/i }));
    expect(localStorage.getItem('guttarr.library.viewMode')).toBe('compact');
    fireEvent.click(screen.getByRole('button', { name: /Bulk Select/i }));
    fireEvent.click(screen.getByText('Alix'));
    expect(onSelectSeries).not.toHaveBeenCalled();
    expect(screen.getByText('1 series selected')).toBeInTheDocument();
  });

  it('persists active filters across remount (F5) and clears them via Clear all', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.startsWith('/api/v1/series')) {
        return jsonResponse({ series: SAMPLE_SERIES });
      }
      if (url === '/api/v1/root-folders') {
        return jsonResponse({
          root_folders: [
            { id: 'rf-bd', name: 'BDs' },
            { id: 'rf-comics', name: 'Comics' },
          ],
        });
      }
      if (url === '/api/v1/bulk/library-status') {
        return jsonResponse({ statuses: [] });
      }
      return jsonResponse({});
    });

    const firstRender = render(
      <LibraryView
        isAdmin
        onSelectSeries={vi.fn()}
        onAddSeries={vi.fn()}
        onImportExisting={vi.fn()}
      />,
    );

    expect(await screen.findByText('Alix')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Filters/i }));
    fireEvent.change(screen.getByLabelText('Filter by Provider'), {
      target: { value: 'comicvine' },
    });
    fireEvent.change(screen.getByLabelText('Filter by State'), {
      target: { value: 'ended' },
    });

    expect(screen.getByText('Provider: comicvine')).toBeInTheDocument();
    expect(screen.getByText('State: Ended')).toBeInTheDocument();
    expect(localStorage.getItem('guttarr.library.filters')).toBeTruthy();

    firstRender.unmount();

    // Simulate page reload (F5): remount LibraryView and verify saved filters are restored.
    render(
      <LibraryView
        isAdmin
        onSelectSeries={vi.fn()}
        onAddSeries={vi.fn()}
        onImportExisting={vi.fn()}
      />,
    );

    expect(await screen.findByText('The Boys')).toBeInTheDocument();
    expect(screen.queryByText('Alix')).not.toBeInTheDocument();
    expect(screen.getByText('Provider: comicvine')).toBeInTheDocument();
    expect(screen.getByText('State: Ended')).toBeInTheDocument();

    // Clear all resets both UI and persisted storage.
    fireEvent.click(screen.getByRole('button', { name: 'Clear all' }));
    expect(screen.getByText('Alix')).toBeInTheDocument();
    expect(JSON.parse(localStorage.getItem('guttarr.library.filters') || '{}')).toEqual({
      rootFilter: 'all',
      mediaType: 'all',
      providerFilter: 'all',
      stateFilter: 'all',
    });
  });
});
