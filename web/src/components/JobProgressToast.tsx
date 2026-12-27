import { useEffect, useState } from 'react';

interface JobEvent {
  id: string;
  kind: string;
  label: string;
  status: 'running' | 'completed' | 'failed';
  current: number;
  total: number;
  message: string;
}

export function JobProgressToast() {
  const [jobs, setJobs] = useState<Record<string, JobEvent>>({});

  useEffect(() => {
    if (typeof EventSource === 'undefined') return;

    const es = new EventSource('/api/v1/jobs/stream');
    es.onmessage = (ev) => {
      try {
        const job = JSON.parse(ev.data) as JobEvent;
        setJobs((prev) => ({ ...prev, [job.id]: job }));

        if (job.status !== 'running') {
          setTimeout(() => {
            setJobs((prev) => {
              const next = { ...prev };
              delete next[job.id];
              return next;
            });
          }, 5000);
        }
      } catch {
        // Ignore malformed SSE frames.
      }
    };

    return () => {
      es.close();
    };
  }, []);

  const visible = Object.values(jobs);
  if (visible.length === 0) return null;

  return (
    <div
      aria-live="polite"
      className="fixed right-4 bottom-4 z-[60] flex w-[calc(100vw-2rem)] max-w-sm flex-col gap-2.5"
    >
      {visible.map((job) => {
        const pct = job.total > 0 ? Math.min(100, Math.round((job.current / job.total) * 100)) : 0;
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
                      : 'bg-amber-500'
                }`}
                style={{ width: `${pct}%` }}
              />
            </div>

            {job.message && (
              <div className="truncate font-mono text-[11px] text-zinc-400">{job.message}</div>
            )}
          </div>
        );
      })}
    </div>
  );
}
