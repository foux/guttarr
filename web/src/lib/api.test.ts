import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, resolveCoverURL } from './api';

describe('api client security headers', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('sends X-Guttarr-Request: 1 on API requests', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    await api.logout();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [, init] = fetchMock.mock.calls[0];
    expect(init?.credentials).toBe('same-origin');
    expect(init?.headers).toMatchObject({
      'Content-Type': 'application/json',
      'X-Guttarr-Request': '1',
    });
  });

  it('routes MangaDex cover URLs through the backend proxy', () => {
    expect(
      resolveCoverURL(
        'https://uploads.mangadex.org/covers/b70113a5-32a3-44e8-a28f-0e88392808ba/22f544f1-32fc-4750-a1c4-2c851c876eb1.jpg',
      ),
    ).toBe(
      '/api/v1/metadata/cover/mangadex/b70113a5-32a3-44e8-a28f-0e88392808ba/22f544f1-32fc-4750-a1c4-2c851c876eb1.jpg',
    );
    expect(resolveCoverURL('https://www.bedetheque.com/media/Couvertures/1.jpg')).toBe(
      'https://www.bedetheque.com/media/Couvertures/1.jpg',
    );
    expect(resolveCoverURL('')).toBe('');
  });
});
