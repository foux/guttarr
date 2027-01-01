import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '../App';
import { parseRoute, routeTitle, routeToPath } from '../lib/router';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function mockAuthenticatedSettingsAPI() {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = typeof input === 'string' ? input : input.toString();
    if (url.endsWith('/api/v1/auth/status')) {
      return jsonResponse({
        needs_setup: false,
        authenticated: true,
        user: {
          id: 'u1',
          username: 'foux',
          display_name: 'Foux',
          email: 'foux@example.com',
          role: 'admin',
          has_password: true,
          created_at: '2026-12-27T00:00:00Z',
        },
        oidc_enabled: false,
        oidc_display_name: 'SSO',
        oidc_redirect_uri: 'http://localhost:8787/api/v1/auth/oidc/callback',
      });
    }
    if (url.includes('/api/v1/wanted')) return jsonResponse({ items: [], counts: { released: 0 } });
    if (url.includes('/api/v1/series')) return jsonResponse({ series: [] });
    if (url.endsWith('/api/v1/root-folders')) return jsonResponse({ root_folders: [] });
    if (url.endsWith('/api/v1/settings/file-management')) {
      return jsonResponse({
        series_folder_template: '{Series Title} ({Year})',
        file_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
        oneshot_naming_template: '{Series Title} ({Year}).{Ext}',
        use_hardlinks: true,
        auto_convert_mode: 'cbr_pdf_to_cbz',
        embed_comicinfo: true,
        auto_sync_comicinfo: true,
        embed_comicinfo_pages: false,
        recycle_bin_path: '',
        recycle_bin_cleanup_days: 7,
        updated_at: '2027-01-01T00:00:00Z',
      });
    }
    if (url.endsWith('/api/v1/providers')) return jsonResponse({ providers: [] });
    if (url.endsWith('/api/v1/settings/prowlarr')) {
      return jsonResponse({
        enabled: false,
        url: 'http://prowlarr:9696',
        has_api_key: false,
        categories: '7030,7020',
        updated_at: '2027-01-01T00:00:00Z',
      });
    }
    if (url.endsWith('/api/v1/indexers')) return jsonResponse({ indexers: [] });
    if (url.endsWith('/api/v1/settings/getcomics')) {
      return jsonResponse({
        enabled: false,
        base_url: 'https://getcomics.org',
        download_dir: '',
        remove_completed: true,
        pixeldrain_enabled: true,
        speed_limit_kbps: 0,
        max_concurrent: 1,
        max_retries: 3,
        updated_at: '2027-01-01T00:00:00Z',
      });
    }
    if (url.endsWith('/api/v1/download-clients')) return jsonResponse({ clients: [] });
    if (url.endsWith('/api/v1/automation/mappings')) return jsonResponse({ items: [] });
    if (url.endsWith('/api/v1/automation/tasks')) {
      return jsonResponse({
        items: [
          {
            id: 'rss_sync',
            name: 'RSS Sync',
            description: 'Polls recent RSS feeds',
            enabled: true,
            interval_minutes: 30,
            last_status: 'ok',
            last_message: '0 grabbed',
          },
        ],
      });
    }
    if (url.endsWith('/api/v1/automation/rss/settings')) {
      return jsonResponse({ pack_policy: 'skip', min_seeders: 0 });
    }
    if (url.endsWith('/api/v1/notifications')) return jsonResponse({ items: [] });
    if (url.endsWith('/api/v1/auth/sessions')) {
      return jsonResponse({ current_session_id: 's1', sessions: [] });
    }
    if (url.endsWith('/api/v1/auth/api-keys')) return jsonResponse({ keys: [] });
    if (url.endsWith('/api/v1/auth/oidc/config')) {
      return jsonResponse({
        config: {
          enabled: false,
          display_name: 'SSO',
          issuer_url: '',
          client_id: '',
          has_secret: false,
          scopes: 'openid profile email',
          admin_group: '',
          auto_register: false,
        },
        redirect_uri: 'http://localhost:8787/api/v1/auth/oidc/callback',
      });
    }
    return jsonResponse({});
  });
}

describe('Unified Settings page and router', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    window.history.replaceState(null, '', '/');
  });

  it('maps canonical and legacy settings routes to the 5 consolidated tabs', () => {
    expect(parseRoute('/settings')).toEqual({ section: 'settings', settingsTab: 'libraries' });
    expect(parseRoute('/settings/root-folders')).toEqual({
      section: 'settings',
      settingsTab: 'libraries',
    });
    expect(parseRoute('/settings/file-management')).toEqual({
      section: 'settings',
      settingsTab: 'libraries',
    });
    expect(parseRoute('/settings/providers')).toEqual({
      section: 'settings',
      settingsTab: 'metadata',
    });
    expect(parseRoute('/settings/indexers')).toEqual({
      section: 'settings',
      settingsTab: 'downloads',
    });
    expect(parseRoute('/settings/download-clients')).toEqual({
      section: 'settings',
      settingsTab: 'downloads',
    });
    expect(parseRoute('/settings/notifications')).toEqual({
      section: 'settings',
      settingsTab: 'automation',
    });
    expect(parseRoute('/settings/auth')).toEqual({
      section: 'settings',
      settingsTab: 'security',
    });

    expect(routeToPath({ section: 'settings', settingsTab: 'downloads' })).toBe(
      '/settings/downloads',
    );
    expect(routeTitle({ section: 'settings', settingsTab: 'security' })).toBe(
      'Security — Settings — Guttarr',
    );
  });

  it('collapses sidebar settings into a single link and switches between the 5 horizontal tabs', async () => {
    mockAuthenticatedSettingsAPI();
    window.history.replaceState(null, '', '/series');

    render(<App />);

    // Sidebar has a single Settings link and no legacy individual settings items.
    const settingsLink = await screen.findByRole('link', { name: 'Settings' });
    expect(settingsLink).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Root Folders' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Metadata Providers' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Auth & OIDC' })).not.toBeInTheDocument();

    fireEvent.click(settingsLink);

    await waitFor(() => {
      expect(window.location.pathname).toBe('/settings/libraries');
    });
    expect(await screen.findByRole('heading', { name: 'Libraries (Root Folders)' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'File & Folder Naming' })).toBeInTheDocument();

    // Switch to Downloads tab: contains Search Sources, Download Clients, and collapsible Remote Path Mappings.
    const downloadsLink = screen.getByRole('link', { name: 'Downloads' });
    fireEvent.click(downloadsLink);
    await waitFor(() => {
      expect(window.location.pathname).toBe('/settings/downloads');
    });
    expect(downloadsLink).toHaveAttribute('aria-current', 'page');
    expect(await screen.findByRole('heading', { name: 'Search Sources & Indexers' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Download Clients' })).toBeInTheDocument();
    const rpmToggle = screen.getByRole('button', { name: /Remote Path Mappings/i });
    expect(rpmToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(rpmToggle);
    expect(rpmToggle).toHaveAttribute('aria-expanded', 'true');

    // Switch to Automation tab: contains Scheduled Tasks (with single contextual Preview button on RSS Sync row) and Notifications.
    fireEvent.click(screen.getByRole('link', { name: 'Automation' }));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/settings/automation');
    });
    expect(await screen.findByRole('heading', { name: 'Scheduled Tasks' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Notifications' })).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /Preview/i })).toHaveLength(1);

    // Switch to Security tab.
    fireEvent.click(screen.getByRole('link', { name: 'Security' }));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/settings/security');
    });
    expect(await screen.findByRole('heading', { name: 'OpenID Connect (SSO)' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Active Sessions' })).toBeInTheDocument();
  });
});
