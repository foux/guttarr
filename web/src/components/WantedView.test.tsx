import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { WantedView } from './WantedView';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('WantedView (Sonarr-style Missing Issues)', () => {
  it('supports Released/Upcoming tabs, Group by series, single Unmonitor + Undo, bulk Unmonitor, and Smart Search', async () => {
    const patchCalls: Array<{ url: string; body: unknown }> = [];
    const bulkCalls: unknown[] = [];
    const searchURLs: string[] = [];

    const mockItems = [
      {
        issue_id: 'iss-op-114',
        series_id: 'ser-op',
        series_title: 'One Piece',
        media_type: 'manga',
        root_folder_id: 'rf-manga',
        root_folder_name: 'Shōnen',
        issue_number: '114',
        sort_order: 114,
        issue_title: 'Tome 114',
        issue_type: 'volume',
        release_date: '2026-12-02',
        status: 'wanted',
        upcoming: false,
      },
      {
        issue_id: 'iss-alix-45',
        series_id: 'ser-alix',
        series_title: 'Alix',
        media_type: 'bd',
        root_folder_id: 'rf-bd',
        root_folder_name: 'BDs',
        issue_number: '45',
        sort_order: 45,
        issue_title: 'Le secret de César',
        issue_type: 'volume',
        release_date: '2026-10-07',
        status: 'wanted',
        upcoming: false,
      },
      {
        issue_id: 'iss-op-115',
        series_id: 'ser-op',
        series_title: 'One Piece',
        media_type: 'manga',
        root_folder_id: 'rf-manga',
        root_folder_name: 'Shōnen',
        issue_number: '115',
        sort_order: 115,
        issue_title: 'Tome 115',
        issue_type: 'volume',
        release_date: '2027-03-05',
        status: 'wanted',
        upcoming: true,
      },
    ];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.startsWith('/api/v1/wanted')) {
        return jsonResponse({
          items: mockItems,
          counts: { released: 2, upcoming: 1, total: 3, series_count: 2 },
        });
      }
      if (url.startsWith('/api/v1/issues/bulk-monitor')) {
        bulkCalls.push(JSON.parse(String(init?.body ?? '{}')));
        return jsonResponse({ updated: 1 });
      }
      if (url.startsWith('/api/v1/issues/')) {
        patchCalls.push({ url, body: JSON.parse(String(init?.body ?? '{}')) });
        return jsonResponse({});
      }
      if (url.startsWith('/api/v1/releases/search')) {
        searchURLs.push(url);
        return jsonResponse({ queries: [], releases: [] });
      }
      return jsonResponse({});
    });

    const onOpenSeries = vi.fn();
    const onCountChange = vi.fn();
    render(<WantedView isAdmin onOpenSeries={onOpenSeries} onCountChange={onCountChange} />);

    // Default tab is Released: shows One Piece #114 & Alix #45, hides Upcoming #115.
    expect(await screen.findByText(/Tome 114/)).toBeInTheDocument();
    expect(screen.getByText(/Le secret de César/)).toBeInTheDocument();
    expect(screen.queryByText(/Tome 115/)).not.toBeInTheDocument();
    expect(onCountChange).toHaveBeenCalledWith(2);

    // Switch to Upcoming tab.
    fireEvent.click(screen.getByRole('tab', { name: /Upcoming/i }));
    expect(screen.getByText(/Tome 115/)).toBeInTheDocument();
    expect(screen.queryByText(/Le secret de César/)).not.toBeInTheDocument();

    // Switch to All and enable "Group by series".
    fireEvent.click(screen.getByRole('tab', { name: /All/i }));
    fireEvent.click(screen.getByLabelText(/Group by series/i));
    expect(localStorage.getItem('guttarr.wanted.groupBySeries')).toBe('true');
    expect(screen.getByText('2 missing')).toBeInTheDocument();
    expect(screen.getByText('1 missing')).toBeInTheDocument();

    // Clicking Search opens ReleaseSearchModal in smart mode for that issue.
    const searchBtns = screen.getAllByRole('button', { name: /Search/i });
    fireEvent.click(searchBtns[0]);
    await waitFor(() => {
      expect(searchURLs.length).toBeGreaterThanOrEqual(1);
    });
    expect(searchURLs[0]).toContain('smart=true');
    expect(searchURLs[0]).toContain('series_id=ser-op');
    fireEvent.click(screen.getByRole('button', { name: /Close/i }));

    // Unmonitor Alix #45 with ★ button removes it and offers Undo.
    fireEvent.click(screen.getByRole('button', { name: 'Unmonitor Alix #45' }));
    await waitFor(() => {
      expect(patchCalls).toHaveLength(1);
    });
    expect(patchCalls[0]).toEqual({
      url: '/api/v1/issues/iss-alix-45',
      body: { monitored: false },
    });
    expect(screen.queryByText(/Le secret de César/)).not.toBeInTheDocument();

    // Clicking Undo restores monitored status via bulk-monitor API.
    fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
    await waitFor(() => {
      expect(bulkCalls).toHaveLength(1);
    });
    expect(bulkCalls[0]).toEqual({ issue_ids: ['iss-alix-45'], monitored: true });
    expect(await screen.findByText(/Le secret de César/)).toBeInTheDocument();

    // Bulk selection + Unmonitor Selected.
    fireEvent.click(screen.getByLabelText('Select One Piece #114'));
    fireEvent.click(screen.getByRole('button', { name: /Unmonitor Selected/i }));
    await waitFor(() => {
      expect(bulkCalls).toHaveLength(2);
    });
    expect(bulkCalls[1]).toEqual({ issue_ids: ['iss-op-114'], monitored: false });
  });
});
