import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ReleaseSearchModal } from './ReleaseSearchModal';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('ReleaseSearchModal smart search', () => {
  it('runs smart multi-query search on open, shows query chips, and filters packs cleanly', async () => {
    const requestedURLs: string[] = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      requestedURLs.push(url);
      return jsonResponse({
        queries: [
          { query: 'Gaston 23', reason: 'normalized + #' },
          { query: 'Gaston Le Retour de Lagaffe', reason: 'series + album title' },
          { query: 'Gaston', reason: 'series-wide (packs & variants)' },
        ],
        releases: [
          {
            guid: 'r1',
            title: 'Gaston.T23.FR.CBZ',
            indexer: 'YGG',
            protocol: 'torrent',
            download_url: 'http://dl/1',
            size_bytes: 50_000_000,
            seeders: 20,
            peers: 2,
            publish_date: '',
            matches_target: true,
            match_kind: 'exact',
            matched_query: 'Gaston 23',
            parsed: { issue_number: '23', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2023, score: 185 },
          },
          {
            guid: 'r2',
            title: 'Gaston - Le Retour de Lagaffe.CBZ',
            indexer: 'Sharewood',
            protocol: 'torrent',
            download_url: 'http://dl/2',
            size_bytes: 52_000_000,
            seeders: 8,
            peers: 1,
            publish_date: '',
            matches_target: true,
            match_kind: 'title',
            matched_query: 'Gaston Le Retour de Lagaffe',
            parsed: { issue_number: '', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2023, score: 155 },
          },
          {
            guid: 'r3',
            title: 'Gaston.Pack.T01-T23.CBZ',
            indexer: 'YGG',
            protocol: 'torrent',
            download_url: 'http://dl/3',
            size_bytes: 1_500_000_000,
            seeders: 35,
            peers: 4,
            publish_date: '',
            matches_target: true,
            match_kind: 'pack',
            matched_query: 'Gaston',
            parsed: {
              issue_number: 'T01–T23',
              issue_type: 'omnibus',
              format: 'cbz',
              language: 'FR',
              year: 2023,
              score: 130,
              is_pack: true,
              pack_start: 1,
              pack_end: 23,
              pack_label: 'T01–T23',
            },
          },
        ],
      });
    });

    render(
      <ReleaseSearchModal
        initialQuery="Gaston (2018) 23"
        seriesId="ser-gaston"
        issueId="iss-23"
        issueNumber="23"
        onClose={vi.fn()}
      />,
    );

    // Initial request passes smart=true, series_id, and issue_id.
    await waitFor(() => {
      expect(requestedURLs[0]).toContain('smart=true');
      expect(requestedURLs[0]).toContain('series_id=ser-gaston');
      expect(requestedURLs[0]).toContain('issue_id=iss-23');
    });

    // All three matches render with distinct badges.
    expect(await screen.findByText('Gaston.T23.FR.CBZ')).toBeInTheDocument();
    expect(screen.getByText('Gaston - Le Retour de Lagaffe.CBZ')).toBeInTheDocument();
    expect(screen.getByText('Gaston.Pack.T01-T23.CBZ')).toBeInTheDocument();
    expect(screen.getByText('✓ Exact #23')).toBeInTheDocument();
    expect(screen.getByText('✓ Title match')).toBeInTheDocument();
    expect(screen.getByText('📦 PACK T01–T23')).toBeInTheDocument();

    // Unchecking "Include packs" hides the pack release cleanly.
    fireEvent.click(screen.getByLabelText(/Include packs/i));
    expect(screen.queryByText('Gaston.Pack.T01-T23.CBZ')).not.toBeInTheDocument();
    expect(screen.getByText('Gaston.T23.FR.CBZ')).toBeInTheDocument();

    // Clicking a query chip filters to that query's results.
    fireEvent.click(screen.getByRole('button', { name: /Gaston Le Retour de Lagaffe/i }));
    expect(screen.queryByText('Gaston.T23.FR.CBZ')).not.toBeInTheDocument();
    expect(screen.getByText('Gaston - Le Retour de Lagaffe.CBZ')).toBeInTheDocument();

    // Manual form submit sends smart=false (verbatim query).
    const input = screen.getByLabelText('Release search query');
    fireEvent.change(input, { target: { value: 'Custom Gaston Query' } });
    fireEvent.click(screen.getByRole('button', { name: /^Search$/i }));
    await waitFor(() => {
      expect(requestedURLs.length).toBeGreaterThanOrEqual(2);
    });
    expect(requestedURLs[1]).toContain('query=Custom+Gaston+Query');
    expect(requestedURLs[1]).not.toContain('smart=true');
  });

  it('colors peers by seeder health, shows age/flags/info links, filters by indexer & attributes, sorts, and tracks grabbed state', async () => {
    const now = Date.now();
    const hour = 60 * 60 * 1000;
    const day = 24 * hour;

    const sampleReleases = [
      {
        guid: 'r-healthy',
        title: 'Gaston.T23.FR.CBZ-TeamBD',
        indexer: 'YGG',
        protocol: 'torrent',
        download_url: 'http://dl/1',
        info_url: 'https://ygg.local/torrent/101',
        size_bytes: 100_000_000,
        seeders: 25,
        peers: 4,
        grabs: 618,
        indexer_flags: ['freeleech'],
        publish_date: new Date(now - 10 * day).toISOString(),
        matches_target: true,
        match_kind: 'exact',
        matched_query: 'Gaston 23',
        parsed: { issue_number: '23', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2023, score: 185 },
      },
      {
        guid: 'r-low',
        title: 'Gaston.T23.EN.CBR-ScanGrp',
        indexer: 'Sharewood',
        protocol: 'torrent',
        download_url: 'http://dl/2',
        info_url: 'javascript:alert(1)',
        size_bytes: 250_000_000,
        seeders: 2,
        peers: 1,
        grabs: 42,
        indexer_flags: ['halfleech'],
        publish_date: new Date(now - 5 * hour).toISOString(),
        matches_target: true,
        match_kind: 'exact',
        matched_query: 'Gaston 23',
        parsed: { issue_number: '23', issue_type: 'volume', format: 'cbr', language: 'EN', year: 2023, score: 170 },
      },
      {
        guid: 'r-dead',
        title: 'Gaston.T23.FR.PDF-OldScan',
        indexer: 'YGG',
        protocol: 'torrent',
        download_url: 'http://dl/3',
        size_bytes: 50_000_000,
        seeders: 0,
        peers: 3,
        publish_date: new Date(now - 800 * day).toISOString(),
        matches_target: true,
        match_kind: 'exact',
        matched_query: 'Gaston 23',
        parsed: { issue_number: '23', issue_type: 'volume', format: 'pdf', language: 'FR', year: 2023, score: 150 },
      },
      {
        guid: 'r-nzb',
        title: 'Gaston.T23.FR.CBZ-Usenet',
        indexer: 'NZBgeek',
        protocol: 'usenet',
        download_url: 'http://dl/4',
        info_url: 'https://nzbgeek.local/details/4',
        size_bytes: 150_000_000,
        seeders: 0,
        peers: 0,
        grabs: 95,
        publish_date: '',
        matches_target: true,
        match_kind: 'exact',
        matched_query: 'Gaston 23',
        parsed: { issue_number: '23', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2023, score: 178 },
      },
    ];

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.includes('/api/v1/releases/grab')) {
        return jsonResponse({ ok: true, message: 'Sent to qBittorrent' });
      }
      return jsonResponse({
        queries: [{ query: 'Gaston 23', reason: 'normalized + #' }],
        releases: sampleReleases,
      });
    });

    render(
      <ReleaseSearchModal
        initialQuery="Gaston 23"
        seriesId="ser-gaston"
        issueId="iss-23"
        issueNumber="23"
        onClose={vi.fn()}
      />,
    );

    expect(await screen.findByText('Gaston.T23.FR.CBZ-TeamBD')).toBeInTheDocument();

    // Color-coded peers badges: green (5+), amber (1-4), red (0), sky NZB for usenet.
    const healthyPeers = screen.getByTestId('peers-badge-r-healthy');
    expect(healthyPeers.className).toContain('emerald');
    expect(healthyPeers).toHaveTextContent('25/4');

    const lowPeers = screen.getByTestId('peers-badge-r-low');
    expect(lowPeers.className).toContain('amber');
    expect(lowPeers).toHaveTextContent('2/1');

    const deadPeers = screen.getByTestId('peers-badge-r-dead');
    expect(deadPeers.className).toContain('red');
    expect(deadPeers).toHaveTextContent('0/3');

    const nzbPeers = screen.getByTestId('peers-badge-r-nzb');
    expect(nzbPeers.className).toContain('sky');
    expect(nzbPeers).toHaveTextContent('NZB');

    // Relative age cells rendered cleanly.
    expect(screen.getByText('10d')).toBeInTheDocument();
    expect(screen.getByText('5h')).toBeInTheDocument();
    expect(screen.getByText('2y')).toBeInTheDocument();

    // Freeleech / Halfleech flags, grabs, and safe info links (unsafe javascript: omitted).
    expect(screen.getByText('FL')).toBeInTheDocument();
    expect(screen.getByText('½L')).toBeInTheDocument();
    expect(screen.getByText(/618 grabs/i)).toBeInTheDocument();
    const infoLinks = screen.getAllByRole('link', { name: /View release details/i });
    expect(infoLinks).toHaveLength(2);
    expect(infoLinks[0]).toHaveAttribute('href', 'https://ygg.local/torrent/101');
    expect(infoLinks[0]).toHaveAttribute('rel', 'noopener noreferrer');
    expect(infoLinks[0].querySelector('svg')).not.toBeNull();

    // Long dotted release titles wrap inside their cell without overflowing flex boundaries.
    const titleEl = screen.getByText('Gaston.T23.FR.CBZ-TeamBD');
    expect(titleEl.className).toContain('min-w-0');
    expect(titleEl.className).toContain('[overflow-wrap:anywhere]');

    // Hide 0 seeders hides dead torrent but keeps seeded torrents AND Usenet releases.
    fireEvent.click(screen.getByRole('button', { name: /Hide 0 seeders/i }));
    expect(screen.queryByText('Gaston.T23.FR.PDF-OldScan')).not.toBeInTheDocument();
    expect(screen.getByText('Gaston.T23.FR.CBZ-Usenet')).toBeInTheDocument();
    expect(screen.getByText('Gaston.T23.FR.CBZ-TeamBD')).toBeInTheDocument();

    // Reset filters restores all 4 releases.
    fireEvent.click(screen.getByRole('button', { name: /Reset filters/i }));
    expect(screen.getByText('Gaston.T23.FR.PDF-OldScan')).toBeInTheDocument();

    // Filter by indexer (with counts).
    const indexerSelect = screen.getByLabelText('Filter by indexer');
    expect(indexerSelect).toHaveTextContent('YGG (2)');
    fireEvent.change(indexerSelect, { target: { value: 'YGG' } });
    expect(screen.getByText('Gaston.T23.FR.CBZ-TeamBD')).toBeInTheDocument();
    expect(screen.getByText('Gaston.T23.FR.PDF-OldScan')).toBeInTheDocument();
    expect(screen.queryByText('Gaston.T23.EN.CBR-ScanGrp')).not.toBeInTheDocument();

    // Filter by quick text without triggering a new API request.
    const callsBeforeFilter = fetchSpy.mock.calls.length;
    fireEvent.change(screen.getByLabelText('Filter results'), { target: { value: 'TeamBD' } });
    expect(screen.getByText('Gaston.T23.FR.CBZ-TeamBD')).toBeInTheDocument();
    expect(screen.queryByText('Gaston.T23.FR.PDF-OldScan')).not.toBeInTheDocument();
    expect(fetchSpy.mock.calls.length).toBe(callsBeforeFilter);

    // Reset filters, then filter by protocol, format, and language.
    fireEvent.click(screen.getByRole('button', { name: /Reset filters/i }));
    fireEvent.change(screen.getByLabelText('Filter by protocol'), { target: { value: 'usenet' } });
    expect(screen.getByText('Gaston.T23.FR.CBZ-Usenet')).toBeInTheDocument();
    expect(screen.queryByText('Gaston.T23.FR.CBZ-TeamBD')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Reset filters/i }));
    fireEvent.change(screen.getByLabelText('Filter by format'), { target: { value: 'cbr' } });
    expect(screen.getByText('Gaston.T23.EN.CBR-ScanGrp')).toBeInTheDocument();
    expect(screen.queryByText('Gaston.T23.FR.CBZ-TeamBD')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Reset filters/i }));
    fireEvent.change(screen.getByLabelText('Filter by language'), { target: { value: 'EN' } });
    expect(screen.getByText('Gaston.T23.EN.CBR-ScanGrp')).toBeInTheDocument();
    expect(screen.queryByText('Gaston.T23.FR.CBZ-TeamBD')).not.toBeInTheDocument();

    // Reset filters and test sorting by Size (desc), Age (asc = newest first, unknown at bottom), and Peers.
    fireEvent.click(screen.getByRole('button', { name: /Reset filters/i }));
    const getRowTitles = () =>
      Array.from(document.querySelectorAll('tbody tr')).map((row) => row.textContent || '');

    fireEvent.click(screen.getByRole('button', { name: /^Sort by Size/i }));
    expect(getRowTitles()[0]).toContain('Gaston.T23.EN.CBR-ScanGrp'); // 250 MB
    expect(getRowTitles()[3]).toContain('Gaston.T23.FR.PDF-OldScan'); // 50 MB

    fireEvent.click(screen.getByRole('button', { name: /^Sort by Age/i }));
    expect(getRowTitles()[0]).toContain('Gaston.T23.EN.CBR-ScanGrp'); // 5h (newest)
    expect(getRowTitles()[3]).toContain('Gaston.T23.FR.CBZ-Usenet'); // unknown pushed last

    // Toggle sort direction via toolbar button -> oldest valid first, unknown still last.
    fireEvent.click(screen.getByRole('button', { name: /Toggle sort direction/i }));
    expect(getRowTitles()[0]).toContain('Gaston.T23.FR.PDF-OldScan'); // 2y (oldest)
    expect(getRowTitles()[3]).toContain('Gaston.T23.FR.CBZ-Usenet'); // unknown still last

    // Grab marks the row button as Grabbed during the session.
    const grabButtons = screen.getAllByRole('button', { name: /Grab ↓/i });
    fireEvent.click(grabButtons[0]);
    expect(await screen.findByRole('button', { name: /✓ Grabbed/i })).toBeInTheDocument();
  });

  it('renders responsive mobile cards on small viewports', async () => {
    const originalMatchMedia = window.matchMedia;
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: query.includes('max-width: 767px'),
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        addListener: vi.fn(),
        removeListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    });

    try {
      vi.spyOn(globalThis, 'fetch').mockResolvedValue(
        jsonResponse({
          queries: [{ query: 'Gaston 23', reason: 'manual' }],
          releases: [
            {
              guid: 'r-mob',
              title: 'Gaston.T23.FR.CBZ',
              indexer: 'YGG',
              protocol: 'torrent',
              download_url: 'http://dl/1',
              size_bytes: 90_000_000,
              seeders: 12,
              peers: 2,
              publish_date: new Date(Date.now() - 2 * 24 * 60 * 60 * 1000).toISOString(),
              matches_target: true,
              match_kind: 'exact',
              parsed: { issue_number: '23', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2023, score: 180 },
            },
          ],
        }),
      );

      render(<ReleaseSearchModal initialQuery="Gaston 23" issueNumber="23" onClose={vi.fn()} />);

      expect(await screen.findByText('Gaston.T23.FR.CBZ')).toBeInTheDocument();
      expect(document.querySelector('table')).toBeNull();
      expect(screen.getByTestId('peers-badge-r-mob')).toHaveTextContent('12/2');

      // Mobile filters start collapsed to maximize vertical list space and expand on click.
      expect(screen.queryByLabelText('Filter by indexer')).not.toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: /Filters/i }));
      expect(screen.getByLabelText('Filter by indexer')).toBeInTheDocument();
    } finally {
      Object.defineProperty(window, 'matchMedia', {
        writable: true,
        value: originalMatchMedia,
      });
    }
  });
});
