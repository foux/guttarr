import { describe, expect, it } from 'vitest';
import {
  COVER_SPECS,
  DEMO_CALENDAR_ITEMS,
  DEMO_DOWNLOAD_CLIENTS,
  DEMO_EMULE_CONFIG,
  DEMO_GETCOMICS_CONFIG,
  DEMO_INDEXERS,
  DEMO_PROVIDERS,
  DEMO_PROWLARR_CONFIG,
  DEMO_QUEUE_ITEMS,
  DEMO_RELEASES,
  DEMO_ROOT_FOLDERS,
  DEMO_SERIES,
  DEMO_SERIES_DETAIL,
  getDemoCoverSVG,
} from './fixtures.ts';

describe('screenshot demo fixtures', () => {
  it('renders valid SVG artwork for every series and issue cover', () => {
    const coverURLs = new Set<string>();
    for (const s of DEMO_SERIES) {
      coverURLs.add(s.cover_url);
    }
    for (const iss of DEMO_SERIES_DETAIL.issues) {
      coverURLs.add(iss.cover_url);
    }

    expect(coverURLs.size).toBe(Object.keys(COVER_SPECS).length);
    for (const url of coverURLs) {
      expect(url).toMatch(/^\/demo-covers\/[a-z0-9-]+\.svg$/);
      const id = url.replace('/demo-covers/', '').replace('.svg', '');
      const svg = getDemoCoverSVG(id);
      expect(svg).not.toBeNull();
      expect(svg).toContain('<svg ');
      expect(svg).toContain('</svg>');
    }
  });

  it('keeps root folders, series, calendar, queue, releases, and providers consistent', () => {
    const rfIds = new Set(DEMO_ROOT_FOLDERS.map((rf) => rf.id));
    const providerIds = new Set(DEMO_PROVIDERS.map((p) => p.id));
    const seriesIds = new Set(DEMO_SERIES.map((s) => s.id));

    expect(providerIds).toEqual(new Set(['bedetheque', 'comicvine', 'metron', 'mangadex']));
    for (const s of DEMO_SERIES) {
      expect(rfIds.has(s.root_folder_id)).toBe(true);
      expect(providerIds.has(s.primary_metadata_provider)).toBe(true);
    }
    for (const item of DEMO_CALENDAR_ITEMS) {
      expect(seriesIds.has(item.series_id)).toBe(true);
      expect(item.release_date).toMatch(/^2026-04-\d{2}$/);
    }
    expect(DEMO_SERIES_DETAIL.issues.some((i) => i.issue_type === 'special')).toBe(true);
    expect(DEMO_SERIES_DETAIL.issues.some((i) => i.issue_type === 'omnibus')).toBe(true);
    expect(DEMO_RELEASES.length).toBeGreaterThanOrEqual(5);
    expect(DEMO_RELEASES.some((r) => r.protocol === 'ed2k')).toBe(true);
    expect(DEMO_QUEUE_ITEMS.some((q) => q.import_state === 'importing')).toBe(true);
    expect(DEMO_QUEUE_ITEMS.some((q) => q.client_type === 'amule')).toBe(true);
    expect(DEMO_QUEUE_ITEMS.some((q) => q.client_type === 'direct')).toBe(true);
    expect(DEMO_PROWLARR_CONFIG.enabled).toBe(true);
    expect(DEMO_GETCOMICS_CONFIG.enabled).toBe(true);
    expect(DEMO_INDEXERS.length).toBeGreaterThanOrEqual(2);
    expect(DEMO_DOWNLOAD_CLIENTS.length).toBe(4);
    expect(
      DEMO_DOWNLOAD_CLIENTS.some(
        (c) => c.id === DEMO_EMULE_CONFIG.client_id && c.client_type === 'amule' && c.enabled,
      ),
    ).toBe(true);
  });
});
