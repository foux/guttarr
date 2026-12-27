import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';

describe('App', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders backend health status when API responds', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({ status: 'ok', database: 'ok', version: '0.1.0-test' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(<App />);

    expect(screen.getByRole('heading', { name: 'Guttarr' })).toBeInTheDocument();

    await waitFor(() => {
      expect(screen.getByText('0.1.0-test')).toBeInTheDocument();
    });
    expect(screen.getAllByText('ok')).toHaveLength(2);
  });

  it('displays an error alert when health check fails', async () => {
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('network error'));

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('API unreachable: network error');
    });
  });
});
