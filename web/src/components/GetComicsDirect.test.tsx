import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, type QueueItem, type ReleaseItem } from '../lib/api';
import { ActivityQueueView } from './ActivityQueueView';
import { IndexersSettingsView } from './IndexersSettingsView';
import { ReleaseSearchModal } from './ReleaseSearchModal';

afterEach(() => {
  vi.restoreAllMocks();
});

describe('GetComics Direct Download UI', () => {
  it('renders GetComics settings card in Indexers tab and saves toggle, folder, and cleanup', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2026-12-31T00:00:00Z',
    });
    vi.spyOn(api, 'listIndexers').mockResolvedValue({ indexers: [] });
    vi.spyOn(api, 'getGetComicsConfig').mockResolvedValue({
      enabled: false,
      base_url: 'https://getcomics.org',
      download_dir: '',
      remove_completed: true,
      max_concurrent: 1,
      updated_at: '2026-12-31T00:00:00Z',
    });
    const updateSpy = vi.spyOn(api, 'updateGetComicsConfig').mockResolvedValue({
      enabled: true,
      base_url: 'https://getcomics.org',
      download_dir: '/datas/medias/Downloads/direct',
      remove_completed: true,
      max_concurrent: 2,
      updated_at: '2026-12-31T00:01:00Z',
    });

    render(<IndexersSettingsView isAdmin={true} />);

    const enableCheckbox = await screen.findByLabelText('Enable GetComics');
    expect(enableCheckbox).not.toBeChecked();
    expect(
      screen.getByLabelText('Remove completed direct downloads after import'),
    ).toBeChecked();

    fireEvent.click(enableCheckbox);
    fireEvent.change(screen.getByLabelText('GetComics Download Directory'), {
      target: { value: '/datas/medias/Downloads/direct' },
    });
    fireEvent.change(screen.getByLabelText('Max Concurrent Direct Downloads'), {
      target: { value: '2' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save GetComics' }));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith({
        enabled: true,
        base_url: 'https://getcomics.org',
        download_dir: '/datas/medias/Downloads/direct',
        remove_completed: true,
        max_concurrent: 2,
      });
    });
    expect(await screen.findByText('GetComics settings saved.')).toBeInTheDocument();
  });

  it('badges GetComics releases as DIRECT in ReleaseSearchModal and keeps them when hiding dead torrents', async () => {
    const releases: ReleaseItem[] = [
      {
        guid: 'getcomics:414655',
        title: 'Absolute Batman #1 (2024)',
        indexer: 'GetComics',
        protocol: 'ddl',
        download_url: 'https://getcomics.org/dc/absolute-batman-1-2024/',
        info_url: 'https://getcomics.org/dc/absolute-batman-1-2024/',
        size_bytes: 54 * 1024 * 1024,
        seeders: 0,
        peers: 0,
        publish_date: '2026-12-29T00:00:00Z',
        matches_target: true,
        match_kind: 'exact',
        parsed: {
          issue_number: '1',
          issue_type: 'volume',
          format: 'unknown',
          language: 'EN',
          year: 2024,
          score: 120,
        },
      },
      {
        guid: 'tor-dead',
        title: 'Absolute Batman #1 (2024) Dead.cbz',
        indexer: 'TrackerX',
        protocol: 'torrent',
        download_url: 'https://tracker.example/dl/1',
        size_bytes: 50 * 1024 * 1024,
        seeders: 0,
        peers: 1,
        publish_date: '2026-12-20T00:00:00Z',
        matches_target: true,
        match_kind: 'exact',
        parsed: {
          issue_number: '1',
          issue_type: 'volume',
          format: 'cbz',
          language: 'EN',
          year: 2024,
          score: 160,
        },
      },
    ];
    vi.spyOn(api, 'searchReleases').mockResolvedValue({ releases, queries: [] });
    const grabSpy = vi
      .spyOn(api, 'grabRelease')
      .mockResolvedValue({ ok: true, message: 'Sent to Direct Download' });

    render(
      <ReleaseSearchModal
        initialQuery="Absolute Batman 1"
        seriesId="ser-1"
        issueId="iss-1"
        issueNumber="1"
        onClose={vi.fn()}
      />,
    );

    expect(await screen.findByTestId('peers-badge-getcomics:414655')).toHaveTextContent('DIRECT');
    expect(screen.getByText('Absolute Batman #1 (2024) Dead.cbz')).toBeInTheDocument();

    // Hiding dead torrents must hide the 0-seeder torrent while keeping the Direct Download release.
    fireEvent.click(screen.getByRole('button', { name: /Hide 0 seeders/i }));
    expect(screen.queryByText('Absolute Batman #1 (2024) Dead.cbz')).not.toBeInTheDocument();
    expect(screen.getByText('Absolute Batman #1 (2024)')).toBeInTheDocument();

    // Grabbing sends protocol: 'ddl'.
    fireEvent.click(screen.getByRole('button', { name: /Grab/i }));
    await waitFor(() => {
      expect(grabSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          protocol: 'ddl',
          indexer: 'GetComics',
          download_url: 'https://getcomics.org/dc/absolute-batman-1-2024/',
        }),
      );
    });
  });

  it('shows Cancel, Retry, and Remove controls for direct downloads in ActivityQueueView', async () => {
    const queueItems: QueueItem[] = [
      {
        id: 'dl-active',
        client_id: 'builtin-direct',
        client_name: 'Direct Download',
        client_type: 'direct',
        title: 'Absolute Batman #1 (2024)',
        status: 'downloading',
        progress_pct: 55,
        size_bytes: 54 * 1024 * 1024,
        speed_bytes: 4 * 1024 * 1024,
        eta_seconds: 6,
        category: 'direct',
        import_state: 'downloading',
        import_detail: 'Downloading',
      },
      {
        id: 'dl-err',
        client_id: 'builtin-direct',
        client_name: 'Direct Download',
        client_type: 'direct',
        title: 'Spawn #350',
        status: 'error',
        progress_pct: 0,
        size_bytes: 0,
        speed_bytes: 0,
        category: 'direct',
        error_message: 'no direct GetComics download link found',
        import_state: 'stalled',
        import_detail: 'no direct GetComics download link found',
      },
    ];

    vi.spyOn(api, 'listQueue').mockResolvedValue({
      items: queueItems,
      watcher: { state: 'active', poll_interval_ms: 4000, active_count: 1, stalled_count: 1 },
    });
    vi.spyOn(api, 'listJobs').mockResolvedValue({ jobs: [] });
    const cancelSpy = vi
      .spyOn(api, 'cancelDirectDownload')
      .mockResolvedValue({ ok: true, message: 'Direct download cancelled' });
    const retrySpy = vi
      .spyOn(api, 'retryDirectDownload')
      .mockResolvedValue({ ok: true, message: 'Direct download re-queued' });

    render(<ActivityQueueView isAdmin={true} />);

    expect(await screen.findByText('Absolute Batman #1 (2024)')).toBeInTheDocument();
    expect(screen.getByText('✕ Error')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(cancelSpy).toHaveBeenCalledWith('dl-active'));

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(retrySpy).toHaveBeenCalledWith('dl-err'));
  });
});
