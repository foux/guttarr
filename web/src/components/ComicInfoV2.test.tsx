import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FileManagementSettingsView } from './FileManagementSettingsView';
import { ProvidersSettingsView } from './ProvidersSettingsView';
import { SeriesDetailView } from './SeriesDetailView';

describe('ComicInfo v2.0/v2.1 UI', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('saves embed_comicinfo_pages toggle in FileManagementSettingsView', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (_input, init) => {
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        return new Response(JSON.stringify({ ...body, updated_at: '2026-12-28T00:00:00Z' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(
        JSON.stringify({
          series_folder_template: '{Series Title} ({Year})',
          file_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
          use_hardlinks: true,
          auto_convert_mode: 'cbr_to_cbz',
          embed_comicinfo: true,
          auto_sync_comicinfo: true,
          embed_comicinfo_pages: false,
          updated_at: '2026-12-28T00:00:00Z',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });

    render(<FileManagementSettingsView isAdmin={true} />);
    const checkbox = (await screen.findByLabelText(
      'Include Pages index in ComicInfo.xml',
    )) as HTMLInputElement;
    expect(checkbox.checked).toBe(false);

    fireEvent.click(checkbox);
    fireEvent.click(screen.getByRole('button', { name: 'Save File Management Settings' }));

    await waitFor(() => {
      const putCall = fetchMock.mock.calls.find((c) => c[1]?.method === 'PUT');
      expect(putCall).toBeDefined();
      const sent = JSON.parse(String(putCall?.[1]?.body));
      expect(sent.embed_comicinfo_pages).toBe(true);
    });
  });

  it('updates provider default_language_iso in ProvidersSettingsView', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (_input, init) => {
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        return new Response(
          JSON.stringify({
            id: 'bedetheque',
            display_name: 'Bedetheque',
            has_api_key: false,
            updated_at: '2026-12-28T00:00:00Z',
            ...body,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          providers: [
            {
              id: 'bedetheque',
              display_name: 'Bedetheque',
              enabled: true,
              base_url: 'https://www.bedetheque.com',
              has_api_key: false,
              rate_limit_rpm: 20,
              default_language_iso: 'fr',
              updated_at: '2026-12-28T00:00:00Z',
            },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });

    render(<ProvidersSettingsView isAdmin={true} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Configure Bedetheque' }));
    const langInput = (await screen.findByLabelText(
      'Bedetheque default language',
    )) as HTMLInputElement;
    expect(langInput.value).toBe('fr');

    fireEvent.change(langInput, { target: { value: 'en' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => {
      const putCall = fetchMock.mock.calls.find((c) => c[1]?.method === 'PUT');
      expect(putCall).toBeDefined();
      const sent = JSON.parse(String(putCall?.[1]?.body));
      expect(sent.default_language_iso).toBe('en');
    });
  });

  it('displays enriched v2.1 series metadata, updates LanguageISO, and previews ComicInfo.xml modal', async () => {
    const baseSeries = {
      id: 'ser-1',
      root_folder_id: 'rf-1',
      root_folder_name: 'BDs',
      root_folder_path: '/datas/BDs',
      folder_name: 'Aldebaran',
      title: 'Aldébaran',
      sort_title: 'aldebaran',
      media_type: 'bd',
      primary_metadata_provider: 'bedetheque',
      status: 'ended',
      publisher: 'Dargaud',
      imprint: "Les Mondes d'Aldébaran",
      start_year: 1994,
      synopsis: 'Series synopsis',
      cover_url: '',
      language_iso: '',
      effective_language_iso: 'fr',
      provider_default_language_iso: 'fr',
      genres: 'Science-Fiction, Aventure',
      tags: 'Europe',
      age_rating: 'Everyone',
      series_group: "Les Mondes d'Aldébaran",
      community_rating: 4.3,
      monitored: true,
      monitor_policy: 'main_only',
      monitor_specials: false,
      monitor_omnibuses: false,
      monitor_policy_inherited: true,
      root_folder_monitor_policy: 'main_only',
      root_folder_monitor_specials: false,
      root_folder_monitor_omnibuses: false,
      have_count: 1,
      total_count: 1,
      external_ids: [
        {
          provider: 'bedetheque',
          external_id: '1805',
          external_url: 'https://www.bedetheque.com/serie-1805-BD-Aldebaran.html',
        },
      ],
      created_at: '2026-12-28T00:00:00Z',
      updated_at: '2026-12-28T00:00:00Z',
      issues: [
        {
          id: 'iss-1',
          series_id: 'ser-1',
          number: '1',
          sort_order: 1,
          issue_type: 'volume',
          title: 'La catastrophe',
          summary: 'Issue 1 summary',
          release_date: '1994-11-07',
          isbn: '2205042718',
          writers: 'Leo',
          artists: 'Leo',
          colorists: 'Leo, Scarlett',
          cover_url: '',
          monitored: true,
          status: 'downloaded',
          file: {
            id: 'bf-1',
            series_id: 'ser-1',
            issue_id: 'iss-1',
            relative_path: 'Aldebaran T01.cbz',
            format: 'cbz',
            size_bytes: 1024 * 1024,
            page_count: 48,
            is_hardlinked: false,
            created_at: '2026-12-28T00:00:00Z',
          },
        },
      ],
    };

    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/api/v1/series/ser-1') && init?.method === 'PATCH') {
        const patch = JSON.parse(String(init.body));
        return new Response(
          JSON.stringify({
            ...baseSeries,
            language_iso: patch.language_iso ?? '',
            effective_language_iso: patch.language_iso || 'fr',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/issues/iss-1/comicinfo')) {
        return new Response(
          JSON.stringify({
            comicinfo: {
              title: 'La catastrophe',
              series: 'Aldébaran',
              number: '1',
              count: 1,
              volume: 1994,
              summary: 'Issue 1 summary',
              writer: 'Leo',
              colorist: 'Leo, Scarlett',
              language_iso: 'en',
              manga: 'No',
              page_count: 48,
            },
            xml: '<?xml version="1.0" encoding="UTF-8"?>\n<ComicInfo>\n  <Title>La catastrophe</Title>\n  <Colorist>Leo, Scarlett</Colorist>\n</ComicInfo>',
            using_series_synopsis: false,
            include_pages: url.includes('include_pages=true'),
            has_cbz_file: true,
            synced: true,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify(baseSeries), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    render(<SeriesDetailView seriesId="ser-1" isAdmin={true} onBack={() => {}} />);

    expect(await screen.findByText('Science-Fiction')).toBeInTheDocument();
    expect(screen.getByText('Everyone')).toBeInTheDocument();
    expect(screen.getByText('★ 4.3 / 5')).toBeInTheDocument();
    expect(screen.getByText(/48p/)).toBeInTheDocument();

    // Change LanguageISO override to "en".
    const langSelect = screen.getByLabelText('Series language override') as HTMLSelectElement;
    fireEvent.change(langSelect, { target: { value: 'en' } });
    await waitFor(() => {
      const patchCall = fetchMock.mock.calls.find((c) => c[1]?.method === 'PATCH');
      expect(patchCall).toBeDefined();
      expect(JSON.parse(String(patchCall?.[1]?.body))).toEqual({ language_iso: 'en' });
    });

    // Open Issue Info / XML modal and switch to XML Preview tab.
    fireEvent.click(screen.getByLabelText('Inspect ComicInfo for 1'));
    expect(await screen.findByText('Leo, Scarlett')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'ComicInfo.xml Preview' }));
    expect(await screen.findByText(/<Colorist>Leo, Scarlett<\/Colorist>/)).toBeInTheDocument();
  });
});
