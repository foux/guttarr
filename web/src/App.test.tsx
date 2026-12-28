import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';

describe('App Phase 1 & 2', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    window.history.replaceState(null, '', '/');
  });

  it('renders first-run admin setup when needs_setup is true', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          needs_setup: true,
          authenticated: false,
          oidc_enabled: false,
          oidc_display_name: 'SSO',
          oidc_redirect_uri: 'http://localhost:8787/api/v1/auth/oidc/callback',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Create Admin Account' })).toBeInTheDocument();
    });
  });

  it('keeps first-run admin setup reachable when OIDC is enabled with auto_register=false', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          needs_setup: true,
          authenticated: false,
          oidc_enabled: true,
          oidc_auto_register: false,
          oidc_display_name: 'Authentik',
          oidc_redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Create Admin Account' })).toBeInTheDocument();
    });
  });

  it('renders login screen with OIDC button when OIDC is enabled', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          needs_setup: false,
          authenticated: false,
          oidc_enabled: true,
          oidc_display_name: 'Authentik',
          oidc_redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Sign in to Guttarr' })).toBeInTheDocument();
    });
    expect(screen.getByRole('link', { name: /Continue with Authentik/i })).toHaveAttribute(
      'href',
      '/api/v1/auth/oidc/login',
    );
  });

  it('renders Library shell with series and supports mobile navigation drawer', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.endsWith('/api/v1/auth/status')) {
        return new Response(
          JSON.stringify({
            needs_setup: false,
            authenticated: true,
            user: {
              id: 'u1',
              username: 'foux',
              display_name: 'Foux',
              email: 'foux@example.com',
              role: 'admin',
              created_at: '2026-12-27T00:00:00Z',
            },
            oidc_enabled: true,
            oidc_display_name: 'Authentik',
            oidc_redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/series')) {
        return new Response(
          JSON.stringify({
            series: [
              {
                id: 's1',
                root_folder_id: 'rf1',
                root_folder_name: 'BDs tous publics',
                root_folder_path: '/datas/medias/BDs/Tous-publics',
                folder_name: 'Blacksad',
                title: 'Blacksad',
                sort_title: 'blacksad',
                media_type: 'bd',
                primary_metadata_provider: 'bedetheque',
                status: 'continuing',
                publisher: 'Dargaud',
                start_year: 2000,
                synopsis: '',
                cover_url: '',
                monitored: true,
                have_count: 6,
                total_count: 7,
                external_ids: [{ provider: 'bedetheque', external_id: '2753', external_url: '' }],
                created_at: '2026-12-27T00:00:00Z',
                updated_at: '2026-12-27T00:00:00Z',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/root-folders')) {
        return new Response(JSON.stringify({ root_folders: [] }), { status: 200 });
      }
      return new Response('{}', { status: 200 });
    });

    render(<App />);

    await waitFor(() => {
      expect(screen.getByText('Blacksad')).toBeInTheDocument();
    });
    expect(screen.getByText('6/7')).toBeInTheDocument();

    const menuBtn = screen.getByRole('button', { name: 'Open navigation menu' });
    fireEvent.click(menuBtn);
    expect(screen.getByRole('dialog', { name: 'Navigation menu' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Close navigation menu' }));
    expect(screen.queryByRole('dialog', { name: 'Navigation menu' })).not.toBeInTheDocument();
  });

  it('syncs URL on navigation, preserves view on reload, and handles browser Back (popstate)', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.endsWith('/api/v1/auth/status')) {
        return new Response(
          JSON.stringify({
            needs_setup: false,
            authenticated: true,
            user: {
              id: 'u1',
              username: 'foux',
              display_name: 'Foux',
              email: 'foux@example.com',
              role: 'admin',
              created_at: '2026-12-27T00:00:00Z',
            },
            oidc_enabled: true,
            oidc_display_name: 'Authentik',
            oidc_redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/series/s1')) {
        return new Response(
          JSON.stringify({
            id: 's1',
            root_folder_id: 'rf1',
            root_folder_name: 'BDs',
            root_folder_path: '/datas/medias/BDs',
            folder_name: 'Blacksad',
            title: 'Blacksad',
            sort_title: 'blacksad',
            media_type: 'bd',
            primary_metadata_provider: 'bedetheque',
            status: 'continuing',
            publisher: 'Dargaud',
            start_year: 2000,
            synopsis: 'Detective John Blacksad',
            cover_url: '',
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
            external_ids: [],
            issues: [],
            created_at: '2026-12-27T00:00:00Z',
            updated_at: '2026-12-27T00:00:00Z',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/series')) {
        return new Response(
          JSON.stringify({
            series: [
              {
                id: 's1',
                root_folder_id: 'rf1',
                root_folder_name: 'BDs',
                root_folder_path: '/datas/medias/BDs',
                folder_name: 'Blacksad',
                title: 'Blacksad',
                sort_title: 'blacksad',
                media_type: 'bd',
                primary_metadata_provider: 'bedetheque',
                status: 'continuing',
                publisher: 'Dargaud',
                start_year: 2000,
                synopsis: '',
                cover_url: '',
                monitored: true,
                have_count: 1,
                total_count: 1,
                external_ids: [],
                created_at: '2026-12-27T00:00:00Z',
                updated_at: '2026-12-27T00:00:00Z',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/queue')) {
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      if (url.endsWith('/api/v1/jobs')) {
        return new Response(JSON.stringify({ jobs: [] }), { status: 200 });
      }
      if (url.endsWith('/api/v1/bulk/library-status')) {
        return new Response(JSON.stringify({ statuses: [] }), { status: 200 });
      }
      if (url.endsWith('/api/v1/root-folders')) {
        return new Response(JSON.stringify({ root_folders: [] }), { status: 200 });
      }
      return new Response('{}', { status: 200 });
    });

    // 1. Direct reload on /activity renders Activity & Queue instead of resetting to Library.
    window.history.replaceState(null, '', '/activity');
    const { unmount } = render(<App />);
    expect(await screen.findByRole('heading', { name: /Activity & Queue/i })).toBeInTheDocument();
    expect(window.location.pathname).toBe('/activity');
    unmount();

    // 2. Navigate Library -> Series Detail -> Browser Back returns to Library.
    window.history.replaceState(null, '', '/series');
    render(<App />);
    const card = await screen.findByText('Blacksad');
    fireEvent.click(card);

    await waitFor(() => {
      expect(window.location.pathname).toBe('/series/s1');
    });
    expect(await screen.findByText('Detective John Blacksad')).toBeInTheDocument();

    // Simulate browser Back button to /series.
    act(() => {
      window.history.replaceState(null, '', '/series');
      window.dispatchEvent(new PopStateEvent('popstate'));
    });

    expect(await screen.findByRole('heading', { name: 'Library' })).toBeInTheDocument();
    expect(window.location.pathname).toBe('/series');
  });
});
