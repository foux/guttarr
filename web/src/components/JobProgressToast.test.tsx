import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { JobProgressToast } from './JobProgressToast';

class MockEventSource {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  static instances: MockEventSource[] = [];

  readonly url: string;
  readyState = MockEventSource.OPEN;
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  listeners: Record<string, Array<(ev: Event) => void>> = {};
  closed = false;

  constructor(url: string) {
    this.url = url;
    MockEventSource.instances.push(this);
  }

  addEventListener(type: string, cb: (ev: Event) => void) {
    this.listeners[type] = this.listeners[type] || [];
    this.listeners[type].push(cb);
  }

  close() {
    this.closed = true;
    this.readyState = MockEventSource.CLOSED;
  }

  emitOpen() {
    this.readyState = MockEventSource.OPEN;
    this.onopen?.(new Event('open'));
  }

  emitMessage(data: unknown) {
    this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(data) }));
  }

  emitNamedEvent(type: string, data: unknown) {
    const ev = new MessageEvent(type, { data: JSON.stringify(data) });
    for (const cb of this.listeners[type] || []) {
      cb(ev);
    }
  }

  emitError() {
    this.readyState = MockEventSource.CLOSED;
    this.onerror?.(new Event('error'));
  }
}

const originalEventSource = globalThis.EventSource;

beforeEach(() => {
  vi.useFakeTimers();
  MockEventSource.instances = [];
  Object.defineProperty(globalThis, 'EventSource', {
    configurable: true,
    writable: true,
    value: MockEventSource,
  });
});

afterEach(() => {
  vi.useRealTimers();
  Object.defineProperty(globalThis, 'EventSource', {
    configurable: true,
    writable: true,
    value: originalEventSource,
  });
});

describe('JobProgressToast SSE reconnection', () => {
  it('reconnects automatically with backoff after proxy/restart error and resumes streaming jobs', () => {
    render(<JobProgressToast />);

    expect(MockEventSource.instances).toHaveLength(1);
    const first = MockEventSource.instances[0];
    expect(first.url).toBe('/api/v1/jobs/stream');

    // Simulate Traefik 502 error closing the stream permanently.
    act(() => {
      first.emitError();
    });
    expect(first.closed).toBe(true);
    expect(MockEventSource.instances).toHaveLength(1);

    // After 2s initial backoff, a new EventSource is opened automatically.
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(MockEventSource.instances).toHaveLength(2);
    const second = MockEventSource.instances[1];

    // If second also fails, backoff doubles to 4s.
    act(() => {
      second.emitError();
      vi.advanceTimersByTime(2000);
    });
    expect(MockEventSource.instances).toHaveLength(2);

    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(MockEventSource.instances).toHaveLength(3);
    const third = MockEventSource.instances[2];

    // Receiving a running job on the reconnected stream renders the progress toast.
    act(() => {
      third.emitOpen();
      third.emitMessage({
        id: 'job-1',
        kind: 'bulk_refresh_books',
        label: 'Bulk Refresh Books',
        status: 'running',
        current: 5,
        total: 20,
        processed: 5,
        skipped: 0,
        error_count: 0,
        cancellable: true,
        message: 'Processing #5',
        started_at: '2026-12-28T10:00:00Z',
      });
    });

    expect(screen.getByText('Bulk Refresh Books')).toBeInTheDocument();
    expect(screen.getByText('5/20 (25%)')).toBeInTheDocument();
  });

  it('reconnects immediately on window online event when disconnected', () => {
    render(<JobProgressToast />);

    const first = MockEventSource.instances[0];
    act(() => {
      first.emitError();
    });
    expect(MockEventSource.instances).toHaveLength(1);

    // Online event bypasses remaining backoff timer and reconnects immediately.
    act(() => {
      window.dispatchEvent(new Event('online'));
    });
    expect(MockEventSource.instances).toHaveLength(2);
  });

  it('dispatches guttarr:queue-update when a named queue SSE frame arrives', () => {
    render(<JobProgressToast />);
    const received: unknown[] = [];
    const onQueue = (ev: Event) => {
      received.push((ev as CustomEvent).detail);
    };
    window.addEventListener('guttarr:queue-update', onQueue);

    const first = MockEventSource.instances[0];
    act(() => {
      first.emitNamedEvent('queue', {
        items: [],
        watcher: { state: 'active', poll_interval_ms: 4000, active_count: 1, stalled_count: 0 },
      });
    });

    window.removeEventListener('guttarr:queue-update', onQueue);
    expect(received).toHaveLength(1);
    expect(received[0]).toMatchObject({
      watcher: { state: 'active', poll_interval_ms: 4000, active_count: 1 },
    });
  });
});
