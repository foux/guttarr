import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, type DownloadClientInfo, type ReleaseItem } from '../lib/api';
import { DownloadClientsSettingsView } from './DownloadClientsSettingsView';
import { IndexersSettingsView } from './IndexersSettingsView';
import { ManualImportModal } from './ManualImportModal';
import { ReleaseSearchModal } from './ReleaseSearchModal';

afterEach(() => {
  vi.restoreAllMocks();
});

const amuleClient: DownloadClientInfo = {
  id: 'amule-1',
  name: 'aMule',
  client_type: 'amule',
  url: 'http://amule:4711',
  username: '',
  has_secret: true,
  category: 'guttarr',
  post_import_category: '',
  remove_completed: false,
  post_import_action: 'clear_completed',
  priority: 3,
  enabled: true,
  created_at: '2027-01-02T00:00:00Z',
};

describe('eMule / aMule UI', () => {
  it('supports adding, editing post-import mode, and testing an aMule client', async () => {
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [amuleClient] });
    vi.spyOn(api, 'testDownloadClient').mockResolvedValue({
      ok: true,
      message: 'aMule 3.2.0 · eD2k: connected (HighID) · Kad: connected',
    });
    const updateSpy = vi.spyOn(api, 'updateDownloadClient').mockResolvedValue({
      ...amuleClient,
      post_import_action: 'delete',
    });

    render(<DownloadClientsSettingsView isAdmin={true} />);

    expect(await screen.findByText('aMule')).toBeInTheDocument();
    expect(screen.getByText('✓ Clear completed (keep sharing)')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Test' }));
    expect(
      await screen.findByText('aMule 3.2.0 · eD2k: connected (HighID) · Kad: connected'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
    fireEvent.click(screen.getByLabelText(/Remove & delete file from Incoming/i));
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

    await waitFor(() =>
      expect(updateSpy).toHaveBeenCalledWith(
        'amule-1',
        expect.objectContaining({
          post_import_action: 'delete',
          remove_completed: false,
          post_import_category: '',
        }),
      ),
    );
  });

  it('shows subtle hint when no aMule client exists and disables eMule configure', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue({
      enabled: false,
      client_id: '',
      search_type: 'all',
      file_type: 'archive',
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [] });

    render(<IndexersSettingsView isAdmin={true} />);

    expect(
      await screen.findByText(
        /Optional eD2k \/ Kad search — add an aMule client in Download Clients to enable\./i,
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/No enabled aMule download client configured/i)).not.toBeInTheDocument();
    expect(screen.queryByText('Needs Client')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Configure eMule' })).toBeDisabled();
    expect(screen.getByLabelText('Enable eMule Search')).toBeDisabled();
  });

  it('refreshes eMule availability live when clientsVersion increments', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue({
      enabled: false,
      client_id: '',
      search_type: 'all',
      file_type: 'archive',
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    });
    const listSpy = vi
      .spyOn(api, 'listDownloadClients')
      .mockResolvedValueOnce({ clients: [] })
      .mockResolvedValueOnce({ clients: [amuleClient] });

    const { rerender } = render(<IndexersSettingsView isAdmin={true} clientsVersion={0} />);

    expect(await screen.findByRole('button', { name: 'Configure eMule' })).toBeDisabled();
    expect(screen.getByLabelText('Enable eMule Search')).toBeDisabled();

    rerender(<IndexersSettingsView isAdmin={true} clientsVersion={1} />);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Configure eMule' })).toBeEnabled();
      expect(screen.getByLabelText('Enable eMule Search')).toBeEnabled();
    });
    expect(listSpy).toHaveBeenCalledTimes(2);
  });

  it('configures and tests eMule search source when linked to an aMule client', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue({
      enabled: false,
      client_id: '',
      search_type: 'all',
      file_type: 'archive',
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr,pdf',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [amuleClient] });
    const updateSpy = vi.spyOn(api, 'updateEMuleConfig').mockResolvedValue({
      enabled: true,
      client_id: 'amule-1',
      search_type: 'global',
      file_type: '',
      search_timeout_seconds: 15,
      min_complete_sources: 2,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: true,
      updated_at: '2027-01-02T00:01:00Z',
    });
    vi.spyOn(api, 'testEMule').mockResolvedValue({
      ok: true,
      message: 'aMule 3.2.0 · eD2k: connected (HighID) · Kad: connected',
    });

    render(<IndexersSettingsView isAdmin={true} />);

    expect(await screen.findByRole('button', { name: 'Configure eMule' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Configure eMule' }));

    const dialog = screen.getByRole('dialog', { name: 'Configure eMule Search' });
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Enable eMule Search' }));
    fireEvent.change(within(dialog).getByLabelText('Linked aMule Client'), {
      target: { value: 'amule-1' },
    });
    fireEvent.change(within(dialog).getByLabelText('Search Network'), {
      target: { value: 'global' },
    });
    fireEvent.change(within(dialog).getByLabelText('File Type Filter'), {
      target: { value: '' },
    });
    fireEvent.change(within(dialog).getByLabelText('Search Timeout (sec)'), {
      target: { value: '15' },
    });
    fireEvent.change(within(dialog).getByLabelText('Min Sources'), {
      target: { value: '2' },
    });
    fireEvent.change(within(dialog).getByLabelText('Allowed File Extensions'), {
      target: { value: 'cbz,cbr' },
    });
    fireEvent.click(within(dialog).getByLabelText(/Include in Auto-Search/i));

    fireEvent.click(within(dialog).getByRole('button', { name: 'Test Search & Status' }));
    expect(await within(dialog).findByText(/Connected: aMule 3.2.0/i)).toBeInTheDocument();

    updateSpy.mockClear();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(updateSpy).toHaveBeenCalledTimes(1),
    );
    expect(updateSpy).toHaveBeenCalledWith({
      enabled: true,
      client_id: 'amule-1',
      search_type: 'global',
      file_type: '',
      search_timeout_seconds: 15,
      min_complete_sources: 2,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: true,
    });
  });

  it('shows load error with Retry when getEMuleConfig fails and warns on unresolved explicit client_id', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [amuleClient] });
    vi.spyOn(api, 'getEMuleConfig')
      .mockRejectedValueOnce(new Error('backend unavailable'))
      .mockResolvedValueOnce({
        enabled: true,
        client_id: 'deleted-client-id',
        search_type: 'all',
        file_type: 'archive',
        search_timeout_seconds: 12,
        min_complete_sources: 1,
        allowed_extensions: 'cbz,cbr',
        include_in_auto_search: false,
        updated_at: '2027-01-02T00:00:00Z',
      });

    render(<IndexersSettingsView isAdmin={true} />);

    expect(await screen.findByText('Failed to load eMule settings')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    expect(
      await screen.findByText(/Linked client unavailable — click Configure to select a replacement\./i),
    ).toBeInTheDocument();
    expect(screen.getByLabelText('Enable eMule Search')).toBeDisabled();
  });

  it('shows aMule clear_completed post-import option in ManualImportModal', async () => {
    vi.spyOn(api, 'listSeries').mockResolvedValue({ series: [] });
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [amuleClient] });
    vi.spyOn(api, 'inspectDownload').mockResolvedValue({
      title: 'Asterix.T01.cbz',
      local_path: '/incoming/Asterix.T01.cbz',
      files: [
        {
          path: '/incoming/Asterix.T01.cbz',
          relative_name: 'Asterix.T01.cbz',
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
    vi.spyOn(api, 'getSeries').mockResolvedValue({
      id: 'ser-1',
      title: 'Asterix',
      root_folder_id: 'rf-1',
      folder_name: 'Asterix',
      media_type: 'bd',
      primary_metadata_provider: 'bedetheque',
      status: 'continuing',
      monitored: true,
      monitor_policy: 'all',
      issues: [
        {
          id: 'iss-1',
          series_id: 'ser-1',
          number: '1',
          sort_order: 1,
          issue_type: 'volume',
          title: 'Tome 1',
          monitored: true,
          status: 'wanted',
        },
      ],
    } as never);
    const execSpy = vi.spyOn(api, 'executeManualImport').mockResolvedValue({
      imported: 1,
      skipped: 0,
      post_import_action: 'cleared completed transfer from aMule queue',
    });

    render(
      <ManualImportModal
        item={{
          id: '0123456789abcdef0123456789abcdef',
          client_id: 'amule-1',
          title: 'Asterix.T01.cbz',
          local_path: '/incoming/Asterix.T01.cbz',
        }}
        onClose={vi.fn()}
        onImported={vi.fn()}
      />,
    );

    expect(
      await screen.findByText(/Clear completed transfer from aMule queue after import/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/Keeps file shared in Incoming/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /Import 1/i }));

    await waitFor(() =>
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          client_id: 'amule-1',
          download_id: '0123456789abcdef0123456789abcdef',
          apply_post_import: true,
        }),
      ),
    );
  });

  it('renders ED2K badge, protocol filter, and grabs ed2k releases in ReleaseSearchModal', async () => {
    const ed2kRel: ReleaseItem = {
      guid: 'ed2k:0123456789abcdef0123456789abcdef',
      title: 'Asterix.T01.Asterix.le.Gaulois.FR.cbz',
      indexer: 'eMule (aMule)',
      protocol: 'ed2k',
      download_url: 'ed2k://|file|Asterix.T01.cbz|55000000|0123456789abcdef0123456789abcdef|/',
      size_bytes: 55000000,
      seeders: 14,
      peers: 38,
      publish_date: '',
      matches_target: true,
      match_kind: 'exact',
      parsed: {
        issue_number: '1',
        issue_type: 'volume',
        format: 'cbz',
        language: 'FR',
        year: 1961,
        score: 250,
      },
    };
    const kadRel: ReleaseItem = {
      ...ed2kRel,
      guid: 'ed2k:cccccccccccccccccccccccccccccccc',
      title: 'Asterix.T02.KadOnly.cbz',
      seeders: 0,
      peers: 3,
      parsed: {
        ...ed2kRel.parsed,
        issue_number: '2',
        score: 210,
      },
    };
    vi.spyOn(api, 'searchReleases').mockResolvedValue({
      releases: [ed2kRel, kadRel],
      queries: [{ query: 'Asterix 01', reason: 'series + issue' }],
    });
    const grabSpy = vi.spyOn(api, 'grabRelease').mockResolvedValue({
      ok: true,
      message: 'Sent to aMule',
    });

    render(
      <ReleaseSearchModal
        initialQuery="Asterix 01"
        issueNumber="1"
        onClose={vi.fn()}
      />,
    );

    expect(
      await screen.findByText('Asterix.T01.Asterix.le.Gaulois.FR.cbz'),
    ).toBeInTheDocument();
    expect(screen.getByTestId(`peers-badge-${ed2kRel.guid}`)).toHaveTextContent('ED2K');
    expect(screen.getByTestId(`peers-badge-${ed2kRel.guid}`)).toHaveTextContent('14 / 38');
    expect(screen.getByTestId(`peers-badge-${kadRel.guid}`)).toHaveTextContent('3 src');
    expect(screen.getByRole('option', { name: 'eD2k (eMule) (2)' })).toBeInTheDocument();

    // Hide 0 seeders must keep Kad-only ed2k hits whose peers > 0.
    fireEvent.click(screen.getByRole('button', { name: /Hide 0 seeders/i }));
    expect(screen.getByText('Asterix.T02.KadOnly.cbz')).toBeInTheDocument();

    const grabButtons = screen.getAllByRole('button', { name: /Grab/i });
    fireEvent.click(grabButtons[0]);
    await waitFor(() =>
      expect(grabSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          protocol: 'ed2k',
          download_url: ed2kRel.download_url,
          guid: ed2kRel.guid,
        }),
      ),
    );
  });

  it('shows client-list load error with Retry when listDownloadClients fails after getEMuleConfig succeeds', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue({
      enabled: false,
      client_id: '',
      search_type: 'all',
      file_type: 'archive',
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'listDownloadClients')
      .mockRejectedValueOnce(new Error('clients endpoint down'))
      .mockResolvedValueOnce({ clients: [amuleClient] });

    render(<IndexersSettingsView isAdmin={true} />);

    expect(
      await screen.findByText(/Failed to load aMule download clients: clients endpoint down/i),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Configure eMule' })).toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Configure eMule' })).toBeEnabled(),
    );
  });

  it('ignores superseded availability loads when a newer clientsVersion refresh completes first', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue({
      enabled: false,
      client_id: '',
      search_type: 'all',
      file_type: 'archive',
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    });

    let resolveFirst!: (v: { clients: DownloadClientInfo[] }) => void;
    const firstPromise = new Promise<{ clients: DownloadClientInfo[] }>((res) => {
      resolveFirst = res;
    });
    vi.spyOn(api, 'listDownloadClients')
      .mockReturnValueOnce(firstPromise)
      .mockResolvedValueOnce({ clients: [amuleClient] });

    const { rerender } = render(<IndexersSettingsView isAdmin={true} clientsVersion={0} />);

    await waitFor(() => expect(api.listDownloadClients).toHaveBeenCalledTimes(1));

    // Newer refresh runs and finishes with the added aMule client.
    rerender(<IndexersSettingsView isAdmin={true} clientsVersion={1} />);
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Configure eMule' })).toBeEnabled(),
    );

    // Older initial request resolves late with empty list — must be discarded.
    await act(async () => {
      resolveFirst({ clients: [] });
    });

    expect(screen.getByRole('button', { name: 'Configure eMule' })).toBeEnabled();
  });

  it('invalidates stale eMule config reads on save while keeping client-list refreshes', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    const baseCfg = {
      enabled: false,
      client_id: 'amule-1',
      search_type: 'all' as const,
      file_type: 'archive' as const,
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    };
    const secondClient: DownloadClientInfo = { ...amuleClient, id: 'amule-2', name: 'aMule Backup' };
    let resolveDelayedClients!: (v: { clients: DownloadClientInfo[] }) => void;
    const delayedClientsPromise = new Promise<{ clients: DownloadClientInfo[] }>((res) => {
      resolveDelayedClients = res;
    });

    vi.spyOn(api, 'getEMuleConfig')
      .mockResolvedValueOnce(baseCfg)
      .mockResolvedValueOnce({ ...baseCfg, search_timeout_seconds: 12 });
    vi.spyOn(api, 'listDownloadClients')
      .mockResolvedValueOnce({ clients: [amuleClient] })
      .mockReturnValueOnce(delayedClientsPromise);
    vi.spyOn(api, 'updateEMuleConfig').mockResolvedValueOnce({
      ...baseCfg,
      search_timeout_seconds: 30,
    });

    const { rerender } = render(<IndexersSettingsView isAdmin={true} clientsVersion={0} />);
    expect(await screen.findByRole('button', { name: 'Configure eMule' })).toBeEnabled();

    // Trigger a refresh whose config resolves to 12 while client list is still pending.
    rerender(<IndexersSettingsView isAdmin={true} clientsVersion={1} />);
    await waitFor(() => expect(api.getEMuleConfig).toHaveBeenCalledTimes(2));

    // User opens modal and saves timeout 30 before the refresh's client list finishes.
    fireEvent.click(screen.getByRole('button', { name: 'Configure eMule' }));
    const dialog = screen.getByRole('dialog', { name: 'Configure eMule Search' });
    fireEvent.change(within(dialog).getByLabelText('Search Timeout (sec)'), {
      target: { value: '30' },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Configure eMule Search' })).not.toBeInTheDocument(),
    );

    // Delayed client list arrives -> new client is applied, stale config (12) is discarded.
    await act(async () => {
      resolveDelayedClients({ clients: [amuleClient, secondClient] });
    });

    fireEvent.click(screen.getByRole('button', { name: 'Configure eMule' }));
    const reopened = screen.getByRole('dialog', { name: 'Configure eMule Search' });
    expect(within(reopened).getByLabelText('Search Timeout (sec)')).toHaveValue(30);
    expect(within(reopened).getByRole('option', { name: /aMule Backup/i })).toBeInTheDocument();
  });

  it('serializes overlapping eMule writes so reopening shows the latest submitted settings', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    const baseCfg = {
      enabled: false,
      client_id: 'amule-1',
      search_type: 'all' as const,
      file_type: 'archive' as const,
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    };
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue(baseCfg);
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [amuleClient] });

    let resolveFirstSave!: (v: typeof baseCfg) => void;
    const firstSavePromise = new Promise<typeof baseCfg>((res) => {
      resolveFirstSave = res;
    });
    const updateSpy = vi
      .spyOn(api, 'updateEMuleConfig')
      .mockReturnValueOnce(firstSavePromise)
      .mockResolvedValueOnce({ ...baseCfg, search_timeout_seconds: 30 });

    render(<IndexersSettingsView isAdmin={true} />);
    expect(await screen.findByRole('button', { name: 'Configure eMule' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Configure eMule' }));

    const dialog = screen.getByRole('dialog', { name: 'Configure eMule Search' });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(1));

    // Edit to 30 and submit again while the first write is still in flight.
    fireEvent.change(within(dialog).getByLabelText('Search Timeout (sec)'), {
      target: { value: '30' },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

    // Second write must wait for the first write to settle (serialized).
    expect(updateSpy).toHaveBeenCalledTimes(1);

    await act(async () => {
      resolveFirstSave({ ...baseCfg, search_timeout_seconds: 12 });
    });

    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Configure eMule Search' })).not.toBeInTheDocument(),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Configure eMule' }));
    const reopened = screen.getByRole('dialog', { name: 'Configure eMule Search' });
    expect(within(reopened).getByLabelText('Search Timeout (sec)')).toHaveValue(30);
  });

  it('keeps eMule modal open and preserves newer draft edits made while Save is pending', async () => {
    vi.spyOn(api, 'getProwlarrConfig').mockResolvedValue({
      enabled: false,
      url: 'http://prowlarr:9696',
      has_api_key: false,
      categories: '7030,7020',
      updated_at: '2027-01-02T00:00:00Z',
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
      updated_at: '2027-01-02T00:00:00Z',
    });
    const baseCfg = {
      enabled: false,
      client_id: 'amule-1',
      search_type: 'all' as const,
      file_type: 'archive' as const,
      search_timeout_seconds: 12,
      min_complete_sources: 1,
      allowed_extensions: 'cbz,cbr',
      include_in_auto_search: false,
      updated_at: '2027-01-02T00:00:00Z',
    };
    vi.spyOn(api, 'getEMuleConfig').mockResolvedValue(baseCfg);
    vi.spyOn(api, 'listDownloadClients').mockResolvedValue({ clients: [amuleClient] });

    let resolveSave!: (v: typeof baseCfg) => void;
    const savePromise = new Promise<typeof baseCfg>((res) => {
      resolveSave = res;
    });
    vi.spyOn(api, 'updateEMuleConfig').mockReturnValueOnce(savePromise);

    render(<IndexersSettingsView isAdmin={true} />);
    expect(await screen.findByRole('button', { name: 'Configure eMule' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Configure eMule' }));

    const dialog = screen.getByRole('dialog', { name: 'Configure eMule Search' });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

    // User edits timeout while Save is still in flight.
    const timeoutInput = within(dialog).getByLabelText('Search Timeout (sec)');
    fireEvent.change(timeoutInput, { target: { value: '30' } });

    resolveSave({ ...baseCfg, search_timeout_seconds: 12 });

    await waitFor(() =>
      expect(within(dialog).getByText('eMule search settings saved.')).toBeInTheDocument(),
    );
    expect(screen.getByRole('dialog', { name: 'Configure eMule Search' })).toBeInTheDocument();
    expect(timeoutInput).toHaveValue(30);
  });
});
