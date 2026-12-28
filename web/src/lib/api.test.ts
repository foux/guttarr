import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from './api';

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
});
