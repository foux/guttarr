import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FileManagementSettingsView } from './FileManagementSettingsView';
import { ReleaseSearchModal } from './ReleaseSearchModal';
import { SeriesDetailView } from './SeriesDetailView';

describe('One-Shot UI support', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('edits and saves oneshot_naming_template with live preview in FileManagementSettingsView', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (_input, init) => {
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        return new Response(
          JSON.stringify({ ...body, updated_at: '2026-12-31T00:00:00Z' }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          series_folder_template: '{Series Title} ({Year})',
          file_naming_template: '{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}',
          oneshot_naming_template: '{Series Title} ({Year}).{Ext}',
          use_hardlinks: true,
          auto_convert_mode: 'cbr_to_cbz',
          embed_comicinfo: true,
          auto_sync_comicinfo: true,
          embed_comicinfo_pages: false,
          updated_at: '2026-12-31T00:00:00Z',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });

    render(<FileManagementSettingsView isAdmin={true} />);

    const input = (await screen.findByLabelText(
      'One-Shot file naming template',
    )) as HTMLInputElement;
    expect(input.value).toBe('{Series Title} ({Year}).{Ext}');
    expect(screen.getByText(/Carbone & Silicium \(2020\)\.cbz/)).toBeInTheDocument();

    fireEvent.change(input, { target: { value: '{Series Title} - {Publisher} ({Year}).{Ext}' } });
    expect(
      screen.getByText(/Carbone & Silicium - Ankama Éditions \(2020\)\.cbz/),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Save File Management Settings' }));

    await waitFor(() => {
      const putCall = fetchMock.mock.calls.find(([, init]) => init?.method === 'PUT');
      expect(putCall).toBeTruthy();
      const sent = JSON.parse(String(putCall?.[1]?.body));
      expect(sent.oneshot_naming_template).toBe('{Series Title} - {Publisher} ({Year}).{Ext}');
    });
  });

  it('displays One-Shot badge and allows admin to toggle issue_type in SeriesDetailView', async () => {
    let currentType: 'volume' | 'oneshot' = 'oneshot';
    const makeSeries = () => ({
      id: 'ser-os',
      root_folder_id: 'rf-1',
      root_folder_name: 'BDs',
      root_folder_path: '/datas/medias/BDs',
      folder_name: 'Carbone & Silicium (2020)',
      title: 'Carbone & Silicium',
      provider_title: 'Carbone & Silicium',
      custom_title: '',
      sort_title: 'carbone & silicium',
      media_type: 'bd',
      primary_metadata_provider: 'bedetheque',
      status: 'ended',
      publisher: 'Ankama Éditions',
      imprint: '',
      start_year: 2020,
      synopsis: 'Standalone sci-fi BD.',
      cover_url: '',
      language_iso: 'fr',
      effective_language_iso: 'fr',
      provider_default_language_iso: 'fr',
      genres: 'Science-fiction',
      tags: '',
      age_rating: '',
      series_group: '',
      community_rating: 0,
      monitored: true,
      monitor_policy: 'all',
      monitor_specials: false,
      monitor_omnibuses: false,
      monitor_policy_inherited: true,
      root_folder_monitor_policy: 'all',
      root_folder_monitor_specials: false,
      root_folder_monitor_omnibuses: false,
      have_count: 1,
      total_count: 1,
      is_one_shot: currentType === 'oneshot',
      tracked_file_count: 1,
      search_aliases: [],
      external_ids: [],
      created_at: '2026-12-31T00:00:00Z',
      updated_at: '2026-12-31T00:00:00Z',
      issues: [
        {
          id: 'iss-os',
          series_id: 'ser-os',
          number: '1',
          sort_order: 1,
          issue_type: currentType,
          title: 'Carbone & Silicium',
          summary: '',
          release_date: '2020-08-28',
          isbn: '',
          writers: 'Mathieu Bablet',
          artists: 'Mathieu Bablet',
          cover_url: '',
          monitored: true,
          status: 'downloaded',
          file: {
            id: 'bf-1',
            series_id: 'ser-os',
            issue_id: 'iss-os',
            relative_path: 'Carbone & Silicium (2020).cbz',
            format: 'cbz',
            size_bytes: 123456,
            page_count: 272,
            is_hardlinked: false,
            created_at: '2026-12-31T00:00:00Z',
          },
        },
      ],
      unmatched_files: [],
    });

    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.includes('/api/v1/issues/iss-os') && init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body));
        if (body.issue_type) currentType = body.issue_type;
        return new Response(JSON.stringify(makeSeries().issues[0]), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.includes('/api/v1/series/ser-os')) {
        return new Response(JSON.stringify(makeSeries()), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    render(<SeriesDetailView seriesId="ser-os" isAdmin={true} onBack={() => {}} />);

    // Both header badge and table cell badge should display "One-Shot".
    const badges = await screen.findAllByText('One-Shot');
    expect(badges.length).toBeGreaterThanOrEqual(2);

    const typeSelect = screen.getByLabelText('Issue type for Carbone & Silicium') as HTMLSelectElement;
    expect(typeSelect.value).toBe('oneshot');

    fireEvent.change(typeSelect, { target: { value: 'volume' } });

    await waitFor(() => {
      const patchCall = fetchMock.mock.calls.find(
        ([u, init]) => String(u).includes('/api/v1/issues/iss-os') && init?.method === 'PATCH',
      );
      expect(patchCall).toBeTruthy();
      expect(JSON.parse(String(patchCall?.[1]?.body))).toEqual({ issue_type: 'volume' });
    });
  });

  it('keeps target match filtering and One-Shot badges enabled in ReleaseSearchModal', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          queries: [{ query: 'Carbone Silicium', reason: 'normalized series' }],
          releases: [
            {
              guid: 'g1',
              title: 'Carbone & Silicium (2020) FR CBZ',
              indexer: 'Tracker',
              protocol: 'torrent',
              download_url: 'http://example.test/1.torrent',
              size_bytes: 50_000_000,
              seeders: 12,
              leechers: 1,
              publish_date: '2026-12-30T00:00:00Z',
              matches_target: true,
              match_kind: 'exact',
              matched_query: 'Carbone Silicium',
              parsed: { issue_number: '', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2020, score: 160 },
            },
            {
              guid: 'g2',
              title: 'Unrelated Comic (2020) FR CBZ',
              indexer: 'Tracker',
              protocol: 'torrent',
              download_url: 'http://example.test/2.torrent',
              size_bytes: 10_000_000,
              seeders: 5,
              leechers: 0,
              publish_date: '2026-12-30T00:00:00Z',
              matches_target: false,
              match_kind: '',
              matched_query: 'Carbone Silicium',
              parsed: { issue_number: '', issue_type: 'volume', format: 'cbz', language: 'FR', year: 2020, score: 40 },
            },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(
      <ReleaseSearchModal
        initialQuery="Carbone & Silicium"
        seriesId="ser-os"
        issueId="iss-os"
        issueNumber="1"
        issueType="oneshot"
        onClose={() => {}}
      />,
    );

    expect(await screen.findByText('Target: One-Shot')).toBeInTheDocument();
    expect(screen.getByText('Match One-Shot only')).toBeInTheDocument();
    expect(await screen.findByText('✓ Exact One-Shot')).toBeInTheDocument();
    expect(screen.queryByText('Unrelated Comic (2020) FR CBZ')).not.toBeInTheDocument();
  });
});
