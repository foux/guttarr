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
});
