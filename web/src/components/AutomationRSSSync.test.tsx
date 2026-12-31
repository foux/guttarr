import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AutomationSettingsView } from './AutomationSettingsView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('AutomationSettingsView RSS Sync rules and Dry-Run Preview', () => {
  it('enforces >=5m RSS interval option, saves RSS rules, and renders Dry-Run Preview decisions', async () => {
    const savedPayloads: unknown[] = [];
    const previewPayloads: unknown[] = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url === '/api/v1/automation/tasks') {
        return jsonResponse({
          items: [
            {
              id: 'rss_sync',
              name: 'RSS Sync',
              description: 'Polls recent RSS feeds',
              enabled: true,
              interval_minutes: 15,
              last_status: 'idle',
              last_message: '',
            },
            {
              id: 'search_wanted',
              name: 'Search Wanted Issues',
              description: 'Queries indexers individually per missing issue',
              enabled: false,
              interval_minutes: 360,
              last_status: 'idle',
              last_message: '',
            },
          ],
        });
      }
      if (url === '/api/v1/automation/mappings') {
        return jsonResponse({ items: [] });
      }
      if (url === '/api/v1/download-clients') {
        return jsonResponse({ clients: [] });
      }
      if (url === '/api/v1/automation/rss/settings' && (!init?.method || init.method === 'GET')) {
        return jsonResponse({ pack_policy: 'skip', min_seeders: 0 });
      }
      if (url === '/api/v1/automation/rss/settings' && init?.method === 'PUT') {
        const body = JSON.parse(String(init.body ?? '{}'));
        savedPayloads.push(body);
        return jsonResponse(body);
      }
      if (url === '/api/v1/automation/rss/preview') {
        const body = JSON.parse(String(init?.body ?? '{}'));
        previewPayloads.push(body);
        return jsonResponse({
          dry_run: true,
          settings: body,
          scanned_count: 3,
          grab_count: 1,
          skipped_count: 1,
          unmatched_count: 1,
          items: [
            {
              guid: 'g1',
              title: 'Gaston.T23.FR.CBZ',
              indexer: 'C411',
              protocol: 'torrent',
              download_url: 'magnet:?xt=urn:btih:1',
              size_bytes: 128_000_000,
              seeders: 0,
              publish_date: '',
              parsed: { issue_number: '23', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2026, score: 55 },
              series_id: 's1',
              series_title: 'Gaston (2018)',
              series_language: 'FR',
              issue_id: 'i23',
              target_label: '#23',
              decision: 'grab',
              reason: 'Best quality match',
            },
            {
              guid: 'g2',
              title: 'One.Piece.T114.DE.CBZ',
              indexer: 'V3X',
              protocol: 'torrent',
              download_url: 'magnet:?xt=urn:btih:2',
              size_bytes: 150_000_000,
              seeders: 20,
              publish_date: '',
              parsed: { issue_number: '114', issue_type: 'volume', format: 'cbz', language: 'DE', year: 2026, score: 55 },
              series_id: 's2',
              series_title: 'One Piece',
              series_language: 'FR',
              issue_id: 'i114',
              target_label: '#114',
              decision: 'skip',
              reason: 'Language mismatch (DE ≠ series FR)',
            },
            {
              guid: 'g3',
              title: 'Random.Magazine.PDF',
              indexer: 'C411',
              protocol: 'torrent',
              download_url: 'magnet:?xt=urn:btih:3',
              size_bytes: 30_000_000,
              seeders: 5,
              publish_date: '',
              parsed: { issue_number: '', issue_type: 'volume', format: 'pdf', language: '', year: 2026, score: 20 },
              decision: 'unmatched',
              reason: 'No library series match',
            },
          ],
        });
      }
      return jsonResponse({});
    });

    render(<AutomationSettingsView isAdmin />);

    expect(await screen.findByText('RSS Sync')).toBeInTheDocument();
    expect(screen.getByText('Manual fallback')).toBeInTheDocument();

    // RSS Sync interval dropdown must NOT allow 2 minutes (minimum is 5 minutes).
    const rssInterval = screen.getByLabelText('Interval for RSS Sync') as HTMLSelectElement;
    const optionValues = Array.from(rssInterval.options).map((o) => o.value);
    expect(optionValues).not.toContain('2');
    expect(optionValues).toContain('5');
    expect(rssInterval.value).toBe('15');

    // Change pack policy to any_wanted and save rules.
    fireEvent.click(screen.getByLabelText(/Grab if at least 1 wanted issue is covered/i));
    fireEvent.click(screen.getByRole('button', { name: /Save RSS Rules/i }));

    await waitFor(() => {
      expect(savedPayloads).toEqual([{ pack_policy: 'any_wanted', min_seeders: 0 }]);
    });

    // Open Dry-Run Preview modal -> shows matched & skipped items (including language mismatch) by default.
    fireEvent.click(screen.getByRole('button', { name: /Preview RSS Feed/i }));
    expect(await screen.findByText('Gaston.T23.FR.CBZ')).toBeInTheDocument();
    expect(screen.getByText('✓ Would Grab')).toBeInTheDocument();
    expect(screen.getByText('Language mismatch (DE ≠ series FR)')).toBeInTheDocument();
    expect(screen.queryByText('Random.Magazine.PDF')).not.toBeInTheDocument();
    expect(previewPayloads).toEqual([{ pack_policy: 'any_wanted', min_seeders: 0 }]);

    // Switching to "All RSS Items" tab reveals unmatched items too.
    fireEvent.click(screen.getByRole('button', { name: /All RSS Items \(3\)/i }));
    expect(screen.getByText('Random.Magazine.PDF')).toBeInTheDocument();
  });

  it('badges GetComics direct download items as DIRECT in RSS Dry-Run Preview instead of 0 seeders', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url === '/api/v1/automation/tasks') {
        return jsonResponse({
          items: [
            {
              id: 'rss_sync',
              name: 'RSS Sync',
              description: 'Polls recent RSS feeds',
              enabled: true,
              interval_minutes: 15,
              last_status: 'idle',
              last_message: '',
            },
          ],
        });
      }
      if (url === '/api/v1/automation/mappings') return jsonResponse({ items: [] });
      if (url === '/api/v1/download-clients') return jsonResponse({ clients: [] });
      if (url === '/api/v1/automation/rss/settings') {
        return jsonResponse({ pack_policy: 'skip', min_seeders: 0 });
      }
      if (url === '/api/v1/automation/rss/preview') {
        return jsonResponse({
          dry_run: true,
          settings: { pack_policy: 'skip', min_seeders: 0 },
          scanned_count: 1,
          grab_count: 1,
          skipped_count: 0,
          unmatched_count: 0,
          items: [
            {
              guid: 'getcomics:414825',
              title: 'Absolute Batman #25 (2026)',
              indexer: 'GetComics',
              protocol: 'ddl',
              download_url: 'https://getcomics.org/dc/absolute-batman-25-2026/',
              size_bytes: 54 * 1024 * 1024,
              seeders: 0,
              publish_date: '2026-12-30T22:11:29Z',
              parsed: {
                issue_number: '25',
                issue_type: 'volume',
                format: 'unknown',
                language: 'EN',
                year: 2026,
                score: 0,
              },
              series_id: 'ser-ab',
              series_title: 'Absolute Batman',
              series_language: 'EN',
              issue_id: 'iss-25',
              target_label: '#25',
              decision: 'grab',
              reason: 'Best quality match',
            },
          ],
        });
      }
      return jsonResponse({});
    });

    render(<AutomationSettingsView isAdmin />);

    fireEvent.click(await screen.findByRole('button', { name: /Preview RSS Feed/i }));
    expect(await screen.findByText('Absolute Batman #25 (2026)')).toBeInTheDocument();
    expect(screen.getByText('DIRECT')).toBeInTheDocument();
    expect(screen.queryByText('0 seeders')).not.toBeInTheDocument();
  });
});
