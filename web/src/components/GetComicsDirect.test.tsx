import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, type QueueItem, type ReleaseItem } from '../lib/api';
import { ActivityQueueView } from './ActivityQueueView';
import { IndexersSettingsView } from './IndexersSettingsView';
import { ManualImportModal } from './ManualImportModal';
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
      pixeldrain_enabled: true,
      speed_limit_kbps: 0,
      max_concurrent: 1,
      max_retries: 3,
      updated_at: '2026-12-31T00:00:00Z',
    });
    const updateSpy = vi.spyOn(api, 'updateGetComicsConfig').mockResolvedValue({
      enabled: true,
      base_url: 'https://getcomics.org',
      download_dir: '/datas/medias/Downloads/direct',
      remove_completed: true,
      pixeldrain_enabled: false,
      speed_limit_kbps: 5120,
      max_concurrent: 2,
      max_retries: 5,
      updated_at: '2026-12-31T00:01:00Z',
    });

    render(<IndexersSettingsView isAdmin={true} />);

    expect(await screen.findByLabelText('Enable GetComics')).not.toBeChecked();
    fireEvent.click(screen.getByRole('button', { name: 'Configure GetComics' }));

    const enableCheckbox = screen.getByLabelText('Enable GetComics Direct Download');
    expect(enableCheckbox).not.toBeChecked();
    expect(
      screen.getByLabelText('Remove completed direct downloads after import'),
    ).toBeChecked();
    const pdCheckbox = screen.getByLabelText('Use Pixeldrain fallback');
    expect(pdCheckbox).toBeChecked();

    fireEvent.click(enableCheckbox);
    fireEvent.click(pdCheckbox);
    fireEvent.change(screen.getByLabelText('GetComics Download Directory'), {
      target: { value: '/datas/medias/Downloads/direct' },
    });
    fireEvent.change(screen.getByLabelText('Max Concurrent Direct Downloads'), {
      target: { value: '2' },
    });
    fireEvent.click(screen.getByRole('button', { name: '5 MB/s' }));
    fireEvent.click(screen.getByRole('button', { name: '5' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save GetComics' }));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith({
        enabled: true,
        base_url: 'https://getcomics.org',
        download_dir: '/datas/medias/Downloads/direct',
        remove_completed: true,
        pixeldrain_enabled: false,
        speed_limit_kbps: 5120,
        max_concurrent: 2,
        max_retries: 5,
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
        size_bytes: 0,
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
    expect(screen.queryByText('0 B')).not.toBeInTheDocument();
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

  it('shows load error with Retry in IndexersSettingsView when GetComics config request fails', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2026-12-31T00:00:00Z',
    });
    vi.spyOn(api, 'listIndexers').mockResolvedValue({ indexers: [] });
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [] });
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue({
      enabled: false,
      client_id: '',
      search_type: 'all',
      file_type: 'archive',
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2026-12-31T00:00:00Z',
    });
    const getGCSpy = vi
      .spyOn(api, 'getGetComicsConfig')
      .mockRejectedValueOnce(new Error('HTTP 503 temporary outage'))
      .mockResolvedValueOnce({
        enabled: false,
        base_url: 'https://getcomics.org',
        download_dir: '',
        remove_completed: true,
        pixeldrain_enabled: true,
        speed_limit_kbps: 0,
        max_concurrent: 1,
        updated_at: '2026-12-31T00:00:00Z',
      });

    render(<IndexersSettingsView isAdmin={true} />);

    expect(await screen.findByText('Failed to load GetComics settings')).toBeInTheDocument();
    expect(screen.getByText('HTTP 503 temporary outage')).toBeInTheDocument();
    // Prowlarr row remains available.
    expect(screen.getByText('Prowlarr')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByLabelText('Enable GetComics')).toBeInTheDocument();
    expect(getGCSpy).toHaveBeenCalledTimes(2);
  });

  it('preserves direct download client_id and download_id in ManualImportModal when cleanup is disabled', async () => {
    vi.spyOn(api, 'getGetComicsConfig').mockResolvedValue({
      enabled: true,
      base_url: 'https://getcomics.org',
      download_dir: '',
      remove_completed: false,
      pixeldrain_enabled: true,
      speed_limit_kbps: 0,
      max_concurrent: 1,
      updated_at: '2026-12-31T00:00:00Z',
    });
    vi.spyOn(api, 'inspectDownload').mockResolvedValue({
      title: 'Absolute Batman #1 (2024)',
      local_path: '/data/downloads/direct/dl-1',
      files: [
        {
          path: '/data/downloads/direct/dl-1/Absolute Batman #1.cbz',
          relative_name: 'Absolute Batman #1.cbz',
          format: 'cbz',
          size_bytes: 1024,
          series_id: 'ser-1',
          issue_id: 'iss-1',
          already_on_disk: false,
          alt_format_skipped: false,
          default_selected: true,
        },
      ],
    });
    const mockSeries = {
      id: 'ser-1',
      root_folder_id: 'rf-1',
      root_folder_name: 'US Comics',
      root_folder_path: '/datas/medias/Comics',
      folder_name: 'Absolute Batman',
      title: 'Absolute Batman',
      sort_title: 'absolute batman',
      media_type: 'comic' as const,
      primary_metadata_provider: 'comicvine',
      publisher: 'DC',
      start_year: 2024,
      synopsis: '',
      status: 'continuing' as const,
      monitored: true,
      monitor_policy: 'all' as const,
      monitor_specials: false,
      monitor_omnibuses: false,
      monitor_policy_inherited: true,
      cover_url: '',
      have_count: 0,
      total_count: 1,
      external_ids: [],
      created_at: '2026-12-31T00:00:00Z',
      updated_at: '2026-12-31T00:00:00Z',
    };
    vi.spyOn(api, 'listSeries').mockResolvedValue({ series: [mockSeries] });
    vi.spyOn(api, 'getSeries').mockResolvedValue({
      ...mockSeries,
      root_folder_monitor_policy: 'all',
      root_folder_monitor_specials: false,
      root_folder_monitor_omnibuses: false,
      issues: [
        {
          id: 'iss-1',
          series_id: 'ser-1',
          number: '1',
          sort_order: 1,
          title: 'The Zoo',
          issue_type: 'issue',
          release_date: '2024-10-09',
          isbn: '',
          writers: '',
          artists: '',
          cover_url: '',
          monitored: true,
          status: 'wanted',
        },
      ],
    });
    const execSpy = vi
      .spyOn(api, 'executeManualImport')
      .mockResolvedValue({ imported: 1, skipped: 0 });

    render(
      <ManualImportModal
        item={{
          id: 'dl-1',
          client_id: 'builtin-direct',
          title: 'Absolute Batman #1 (2024)',
          save_path: '/data/downloads/direct/dl-1',
        }}
        onClose={vi.fn()}
        onImported={vi.fn()}
      />,
    );

    const importBtn = await screen.findByRole('button', { name: /Import 1 Selected/i });
    fireEvent.click(importBtn);

    await waitFor(() => {
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          client_id: 'builtin-direct',
          download_id: 'dl-1',
        }),
      );
    });
    const callArg = execSpy.mock.calls[0][0];
    expect(callArg.apply_post_import).toBeUndefined();
  });

  it('requires confirmation before removing a completed direct download with files', async () => {
    const queueItems: QueueItem[] = [
      {
        id: 'dl-done',
        client_id: 'builtin-direct',
        client_name: 'Direct Download',
        client_type: 'direct',
        title: 'Batman Special (2025)',
        status: 'completed',
        progress_pct: 100,
        size_bytes: 50 * 1024 * 1024,
        speed_bytes: 0,
        category: 'direct',
        import_state: 'needs_manual_import',
        import_detail: 'Needs manual import',
      },
    ];
    vi.spyOn(api, 'listQueue').mockResolvedValue({
      items: queueItems,
      watcher: { state: 'idle', poll_interval_ms: 0, active_count: 0, stalled_count: 0 },
    });
    vi.spyOn(api, 'listJobs').mockResolvedValue({ jobs: [] });
    const removeSpy = vi.spyOn(api, 'removeDirectDownload').mockResolvedValue(undefined);
    const confirmSpy = vi
      .spyOn(window, 'confirm')
      .mockReturnValueOnce(false)
      .mockReturnValueOnce(true);

    render(<ActivityQueueView isAdmin={true} />);

    const removeBtn = await screen.findByRole('button', { name: 'Remove' });
    fireEvent.click(removeBtn);
    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(removeSpy).not.toHaveBeenCalled();

    fireEvent.click(removeBtn);
    await waitFor(() => expect(removeSpy).toHaveBeenCalledWith('dl-done', true));
  });

  it('renders Retrying badge and Retry Now / Cancel actions for backoff direct downloads', async () => {
    const queueItems: QueueItem[] = [
      {
        id: 'dl-retry',
        client_id: 'builtin-direct',
        client_name: 'Direct Download',
        client_type: 'direct',
        title: 'Hellblazer Special - Bad Blood #1-4 (2000)',
        status: 'retrying',
        progress_pct: 0,
        size_bytes: 0,
        speed_bytes: 0,
        category: 'direct',
        error_message: 'download server returned HTTP 502',
        retry_count: 1,
        max_retries: 3,
        next_retry_at: '2026-12-31T15:30:00Z',
        import_state: 'downloading',
        import_detail: 'Retrying (1/3)',
      },
    ];
    vi.spyOn(api, 'listQueue').mockResolvedValue({
      items: queueItems,
      watcher: { state: 'active', poll_interval_ms: 4000, active_count: 1, stalled_count: 0 },
    });
    vi.spyOn(api, 'listJobs').mockResolvedValue({ jobs: [] });
    const retrySpy = vi.spyOn(api, 'retryDirectDownload').mockResolvedValue({ ok: true, message: 'requeued' });

    render(<ActivityQueueView isAdmin={true} />);

    expect(await screen.findByText('↻ Retrying 1/3')).toBeInTheDocument();
    expect(screen.getByText(/download server returned HTTP 502/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry Now' }));
    await waitFor(() => expect(retrySpy).toHaveBeenCalledWith('dl-retry'));
  });
});
