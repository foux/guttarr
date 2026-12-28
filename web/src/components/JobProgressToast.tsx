import { useEffect, useState } from 'react';
import { api, type BackgroundJob, type QueueSnapshot } from '../lib/api';

export function JobProgressToast() {
  const [jobs, setJobs] = useState<Record<string, BackgroundJob>>({});
  const [cancellingId, setCancellingId] = useState<string | null>(null);

  useEffect(() => {
    if (typeof EventSource === 'undefined') return;

    const MIN_RETRY_MS = 2000;
    const MAX_RETRY_MS = 15000;
    let disposed = false;
    let es: EventSource | null = null;
    let retryTimer: ReturnType<typeof setTimeout> | null = null;
    let retryDelayMs = MIN_RETRY_MS;
    const dismissTimers = new Map<string, ReturnType<typeof setTimeout>>();

    const clearRetryTimer = () => {
      if (retryTimer !== null) {
        clearTimeout(retryTimer);
        retryTimer = null;
      }
    };

    const scheduleReconnect = () => {
      if (disposed || retryTimer !== null) return;
      const delay = retryDelayMs;
      retryDelayMs = Math.min(MAX_RETRY_MS, retryDelayMs * 2);
      retryTimer = setTimeout(() => {
        retryTimer = null;
        connect();
      }, delay);
    };

    const connect = () => {
      if (disposed) return;
      if (es) {
        es.close();
        es = null;
      }

      const next = new EventSource('/api/v1/jobs/stream');
      es = next;

      next.onopen = () => {
        retryDelayMs = MIN_RETRY_MS;
      };

      next.onmessage = (ev) => {
        retryDelayMs = MIN_RETRY_MS;
        try {
          const job = JSON.parse(ev.data) as BackgroundJob;
          setJobs((prev) => ({ ...prev, [job.id]: job }));
          window.dispatchEvent(new CustomEvent<BackgroundJob>('guttarr:job-update', { detail: job }));

          const prevTimer = dismissTimers.get(job.id);
          if (prevTimer) {
            clearTimeout(prevTimer);
            dismissTimers.delete(job.id);
          }

          if (job.status !== 'running') {
            setCancellingId((cur) => (cur === job.id ? null : cur));
            const t = setTimeout(() => {
              dismissTimers.delete(job.id);
              setJobs((prev) => {
                const updated = { ...prev };
                delete updated[job.id];
                return updated;
              });
            }, 6000);
            dismissTimers.set(job.id, t);
          }
        } catch {
          // Ignore malformed SSE frames.
        }
      };

      next.addEventListener?.('queue', (ev) => {
        retryDelayMs = MIN_RETRY_MS;
        try {
          const snap = JSON.parse((ev as MessageEvent).data) as QueueSnapshot;
          window.dispatchEvent(
            new CustomEvent<QueueSnapshot>('guttarr:queue-update', { detail: snap }),
          );
        } catch {
          // Ignore malformed SSE frames.
        }
      });

      next.onerror = () => {
        // Browsers permanently close EventSource on 502/503 proxy errors during restarts;
        // always close and schedule a clean reconnect with exponential backoff.
        next.close();
        if (es === next) {
          es = null;
        }
        scheduleReconnect();
      };
    };

    const reconnectIfDisconnected = () => {
      if (disposed) return;
      if (document.visibilityState === 'hidden') return;
      if (!es || es.readyState === EventSource.CLOSED) {
        clearRetryTimer();
        retryDelayMs = MIN_RETRY_MS;
        connect();
      }
    };

    connect();
    document.addEventListener('visibilitychange', reconnectIfDisconnected);
    window.addEventListener('online', reconnectIfDisconnected);

    return () => {
      disposed = true;
      clearRetryTimer();
      for (const t of dismissTimers.values()) {
        clearTimeout(t);
      }
      dismissTimers.clear();
      document.removeEventListener('visibilitychange', reconnectIfDisconnected);
      window.removeEventListener('online', reconnectIfDisconnected);
      if (es) {
        es.close();
        es = null;
      }
    };
  }, []);

  async function handleCancel(jobId: string) {
    setCancellingId(jobId);
    try {
      await api.cancelJob(jobId);
    } catch {
      setCancellingId(null);
    }
  }

  const visible = Object.values(jobs);
  if (visible.length === 0) return null;

  return (
    <div
      aria-live="polite"
      className="fixed right-4 bottom-20 z-[60] flex w-[calc(100vw-2rem)] max-w-sm flex-col gap-2.5"
    >
      {visible.map((job) => {
        const pct = job.total > 0 ? Math.min(100, Math.round((job.current / job.total) * 100)) : 0;
        const hasCounters = job.processed > 0 || job.skipped > 0 || job.error_count > 0;
        return (
          <div
            key={job.id}
            className="space-y-2 rounded-2xl border border-zinc-700 bg-zinc-900/95 p-4 text-xs shadow-2xl backdrop-blur"
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2">
                {job.status === 'running' ? (
                  <span className="inline-block h-2.5 w-2.5 shrink-0 animate-pulse rounded-full bg-amber-400" />
                ) : job.status === 'completed' ? (
                  <span className="text-emerald-400">✓</span>
                ) : job.status === 'cancelled' ? (
                  <span className="text-zinc-400">■</span>
                ) : (
                  <span className="text-red-400">✕</span>
                )}
                <span className="truncate font-semibold text-white">{job.label}</span>
              </div>
              <span className="shrink-0 font-mono tabular-nums text-zinc-400">
                {job.current}/{job.total} ({pct}%)
              </span>
            </div>

            <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
              <div
                className={`h-full transition-all duration-200 ${
                  job.status === 'completed'
                    ? 'bg-emerald-400'
                    : job.status === 'failed'
                      ? 'bg-red-400'
                      : job.status === 'cancelled'
                        ? 'bg-zinc-500'
                        : 'bg-amber-500'
                }`}
                style={{ width: `${pct}%` }}
              />
            </div>

            {job.message && (
              <div className="truncate font-mono text-[11px] text-zinc-300">{job.message}</div>
            )}

            {(hasCounters || (job.status === 'running' && job.cancellable)) && (
              <div className="flex items-center justify-between gap-2 pt-0.5 text-[11px]">
                <span className="font-mono text-zinc-400">
                  {hasCounters
                    ? `${job.processed} done · ${job.skipped} skipped · ${job.error_count} err`
                    : ''}
                </span>
                {job.status === 'running' && job.cancellable && (
                  <button
                    type="button"
                    disabled={cancellingId === job.id}
                    onClick={() => void handleCancel(job.id)}
                    className="cursor-pointer rounded-md border border-red-500/40 bg-red-500/10 px-2 py-0.5 font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50"
                  >
                    {cancellingId === job.id ? 'Stopping…' : 'Cancel'}
                  </button>
                )}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
