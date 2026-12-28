import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NotificationsSettingsView } from './NotificationsSettingsView';

describe('NotificationsSettingsView', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('displays Discord appearance badges and edits an existing channel via PUT', async () => {
    const putBodies: Array<Record<string, unknown>> = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = init?.method ?? 'GET';

      if (url === '/api/v1/notifications' && method === 'GET') {
        return new Response(
          JSON.stringify({
            items: [
              {
                id: 'ch-1',
                name: 'Discord #comics',
                provider: 'discord',
                url: 'https://discord.com/api/webhooks/123/abc',
                has_token: false,
                username: 'Guttarr BD',
                avatar_url: '',
                cover_style: 'thumbnail',
                on_grab: true,
                on_import: true,
                on_new_issue: true,
                on_error: false,
                enabled: true,
                created_at: '2026-12-28T00:00:00Z',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (url === '/api/v1/notifications/ch-1' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        putBodies.push(body);
        return new Response(
          JSON.stringify({
            id: 'ch-1',
            ...body,
            has_token: false,
            created_at: '2026-12-28T00:00:00Z',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      return new Response('{}', { status: 404 });
    });

    render(<NotificationsSettingsView isAdmin={true} />);

    expect(await screen.findByText('Discord #comics')).toBeTruthy();
    expect(screen.getByText('Cover: Thumbnail')).toBeTruthy();
    expect(screen.getByText('User: Guttarr BD')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));

    const coverSelect = screen.getByLabelText('Cover Display') as HTMLSelectElement;
    expect(coverSelect.value).toBe('thumbnail');
    fireEvent.change(coverSelect, { target: { value: 'large' } });

    const avatarInput = screen.getByLabelText('Custom Avatar URL (Optional)') as HTMLInputElement;
    fireEvent.change(avatarInput, { target: { value: 'https://example.com/avatar.png' } });

    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

    await waitFor(() => {
      expect(putBodies.length).toBe(1);
    });
    expect(putBodies[0].cover_style).toBe('large');
    expect(putBodies[0].username).toBe('Guttarr BD');
    expect(putBodies[0].avatar_url).toBe('https://example.com/avatar.png');
  });

  it('creates a Discord notification channel with custom options', async () => {
    const postBodies: Array<Record<string, unknown>> = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = init?.method ?? 'GET';

      if (url === '/api/v1/notifications' && method === 'GET') {
        return new Response(JSON.stringify({ items: [] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      if (url === '/api/v1/notifications' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        postBodies.push(body);
        return new Response(
          JSON.stringify({
            id: 'ch-new',
            ...body,
            has_token: false,
            created_at: '2026-12-28T00:00:00Z',
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        );
      }

      return new Response('{}', { status: 404 });
    });

    render(<NotificationsSettingsView isAdmin={true} />);

    await screen.findByText('No notification channels configured yet.');
    fireEvent.click(screen.getByRole('button', { name: '+ Add Notification' }));

    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Comics Alerts' } });
    fireEvent.change(screen.getByLabelText('Webhook / Server URL'), {
      target: { value: 'https://discord.com/api/webhooks/999/xyz' },
    });
    fireEvent.change(screen.getByLabelText('Webhook Username'), { target: { value: 'Guttarr Bot' } });
    fireEvent.change(screen.getByLabelText('Cover Display'), { target: { value: 'none' } });

    fireEvent.click(screen.getByRole('button', { name: 'Save Channel' }));

    await waitFor(() => {
      expect(postBodies.length).toBe(1);
    });
    expect(postBodies[0].name).toBe('Comics Alerts');
    expect(postBodies[0].username).toBe('Guttarr Bot');
    expect(postBodies[0].cover_style).toBe('none');
  });

  it('ignores hidden Discord avatar validation after switching to Gotify', async () => {
    const postBodies: Array<Record<string, unknown>> = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = init?.method ?? 'GET';

      if (url === '/api/v1/notifications' && method === 'GET') {
        return new Response(JSON.stringify({ items: [] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      if (url === '/api/v1/notifications' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        postBodies.push(body);
        return new Response(
          JSON.stringify({
            id: 'ch-gotify',
            ...body,
            has_token: true,
            created_at: '2026-12-28T00:00:00Z',
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        );
      }

      return new Response('{}', { status: 404 });
    });

    render(<NotificationsSettingsView isAdmin={true} />);

    await screen.findByText('No notification channels configured yet.');
    fireEvent.click(screen.getByRole('button', { name: '+ Add Notification' }));

    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Gotify Alerts' } });
    fireEvent.change(screen.getByLabelText('Webhook / Server URL'), {
      target: { value: 'https://gotify.example.com' },
    });
    // Type an invalid avatar URL while Discord is selected, then switch to Gotify.
    fireEvent.change(screen.getByLabelText('Custom Avatar URL (Optional)'), {
      target: { value: 'not-a-valid-url' },
    });
    fireEvent.change(screen.getByLabelText('Provider'), { target: { value: 'gotify' } });

    fireEvent.click(screen.getByRole('button', { name: 'Save Channel' }));

    await waitFor(() => {
      expect(postBodies.length).toBe(1);
    });
    expect(postBodies[0].provider).toBe('gotify');
    expect(postBodies[0].avatar_url).toBe('');
  });
});
