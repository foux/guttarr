import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AuthSettingsView } from './AuthSettingsView';

describe('AuthSettingsView security hardening (#52)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('exposes OIDC auto_register toggle, explicit OIDC link/unlink, and local password change', async () => {
    const putOIDCBodies: Array<Record<string, unknown>> = [];
    const pwdBodies: Array<Record<string, unknown>> = [];
    let unlinkCalled = false;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = init?.method ?? 'GET';

      if (url === '/api/v1/auth/status' && method === 'GET') {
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
              has_password: true,
              oidc_issuer: 'https://auth.example.com',
              created_at: '2026-12-28T00:00:00Z',
            },
            oidc_enabled: true,
            oidc_display_name: 'Authentik',
            oidc_redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (url === '/api/v1/auth/sessions' && method === 'GET') {
        return new Response(JSON.stringify({ current_session_id: 's1', sessions: [] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      if (url === '/api/v1/auth/api-keys' && method === 'GET') {
        return new Response(JSON.stringify({ keys: [] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      if (url === '/api/v1/auth/oidc/config' && method === 'GET') {
        return new Response(
          JSON.stringify({
            config: {
              enabled: true,
              display_name: 'Authentik',
              issuer_url: 'https://auth.example.com',
              client_id: 'guttarr',
              has_secret: true,
              scopes: 'openid profile email groups',
              admin_group: 'guttarr-admins',
              auto_register: false,
            },
            redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (url === '/api/v1/auth/oidc/config' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        putOIDCBodies.push(body);
        return new Response(
          JSON.stringify({
            config: { ...body, has_secret: true },
            redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (url === '/api/v1/auth/oidc/unlink' && method === 'POST') {
        unlinkCalled = true;
        return new Response(JSON.stringify({ ok: true }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      if (url === '/api/v1/auth/password' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        pwdBodies.push(body);
        return new Response(JSON.stringify({ ok: true }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      return new Response('{}', { status: 404 });
    });

    render(<AuthSettingsView />);

    // 1. OIDC Auto-Register checkbox starts false inside the Configure OIDC modal and can be toggled & saved.
    fireEvent.click(await screen.findByRole('button', { name: 'Configure OIDC' }));
    const autoRegToggle = (await screen.findByLabelText(/Auto-register new OIDC users/i)) as HTMLInputElement;
    expect(autoRegToggle.checked).toBe(false);
    fireEvent.click(autoRegToggle);
    fireEvent.click(screen.getByRole('button', { name: 'Save OIDC Settings' }));

    await waitFor(() => {
      expect(putOIDCBodies.length).toBe(1);
    });
    expect(putOIDCBodies[0].auto_register).toBe(true);

    // 2. Linked OIDC identity shows Unlink button when user also has a local password.
    const unlinkBtn = await screen.findByRole('button', { name: /Unlink OIDC/i });
    fireEvent.click(unlinkBtn);
    await waitFor(() => {
      expect(unlinkCalled).toBe(true);
    });

    // 3. Local password rotation form submits current_password + new_password.
    fireEvent.change(screen.getByLabelText(/Current Password/i), {
      target: { value: 'old-password-123' },
    });
    fireEvent.change(screen.getByLabelText(/^New Password/i), {
      target: { value: 'new-strong-password-456' },
    });
    fireEvent.change(screen.getByLabelText(/Confirm New Password/i), {
      target: { value: 'new-strong-password-456' },
    });
    fireEvent.click(screen.getByRole('button', { name: /Update Password/i }));

    await waitFor(() => {
      expect(pwdBodies.length).toBe(1);
    });
    expect(pwdBodies[0].current_password).toBe('old-password-123');
    expect(pwdBodies[0].new_password).toBe('new-strong-password-456');
  });

  it('preserves unsaved OIDC draft edits during password update and shows an explicit error when auth status fails', async () => {
    let failStatus = true;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = init?.method ?? 'GET';

      if (url === '/api/v1/auth/status' && method === 'GET') {
        if (failStatus) {
          return new Response(JSON.stringify({ detail: 'status unavailable' }), { status: 503 });
        }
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
              has_password: true,
              created_at: '2026-12-28T00:00:00Z',
            },
            oidc_enabled: true,
            oidc_display_name: 'Authentik',
            oidc_redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url === '/api/v1/auth/sessions') {
        return new Response(JSON.stringify({ current_session_id: 's1', sessions: [] }), { status: 200 });
      }
      if (url === '/api/v1/auth/api-keys') {
        return new Response(JSON.stringify({ keys: [] }), { status: 200 });
      }
      if (url === '/api/v1/auth/oidc/config') {
        return new Response(
          JSON.stringify({
            config: {
              enabled: true,
              display_name: 'Authentik',
              issuer_url: 'https://auth.example.com',
              client_id: 'guttarr',
              has_secret: true,
              scopes: 'openid profile email groups',
              admin_group: 'guttarr-admins',
              auto_register: false,
            },
            redirect_uri: 'https://guttarr.example.com/api/v1/auth/oidc/callback',
          }),
          { status: 200 },
        );
      }
      if (url === '/api/v1/auth/password' && method === 'POST') {
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    });

    render(<AuthSettingsView />);

    // Failed /auth/status shows explicit alert with Retry and does not guess password status.
    const retryBtn = await screen.findByRole('button', { name: /Retry/i });
    expect(screen.queryByRole('button', { name: /Update Password/i })).not.toBeInTheDocument();

    failStatus = false;
    fireEvent.click(retryBtn);

    await screen.findByRole('button', { name: /Update Password/i });
    fireEvent.click(await screen.findByRole('button', { name: 'Configure OIDC' }));
    const autoRegToggle = (await screen.findByLabelText(/Auto-register new OIDC users/i)) as HTMLInputElement;

    // Edit OIDC draft without saving, close modal, then rotate password: OIDC draft must stay dirty!
    fireEvent.click(autoRegToggle);
    expect(autoRegToggle.checked).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

    fireEvent.change(screen.getByLabelText(/Current Password/i), { target: { value: 'old-pass-123' } });
    fireEvent.change(screen.getByLabelText(/^New Password/i), { target: { value: 'new-pass-456' } });
    fireEvent.change(screen.getByLabelText(/Confirm New Password/i), { target: { value: 'new-pass-456' } });
    fireEvent.click(screen.getByRole('button', { name: /Update Password/i }));

    await screen.findByText(/Password updated/i);
    // Summary still reflects the saved enabled OIDC status even if draft was edited and canceled.
    expect(screen.getByText('Enabled')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Configure OIDC' }));
    expect((screen.getByLabelText(/Auto-register new OIDC users/i) as HTMLInputElement).checked).toBe(true);
  });
});
