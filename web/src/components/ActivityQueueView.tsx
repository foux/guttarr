import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, formatBytes, type BackgroundJob, type QueueItem } from '../lib/api';
import { ReleaseSearchModal } from './ReleaseSearchModal';

export function ActivityQueueView() {
  const [items, setItems] = useState<QueueItem[]>([]);
  const [jobs, setJobs] = useState<BackgroundJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [adhocQuery, setAdhocQuery] = useState('');
  const [modalQuery, setModalQuery] = useState<string | null>(null);
  const [cancellingId, setCancellingId] = useState<string | null>(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [qRes, jRes] = await Promise.all([api.listQueue(), api.listJobs()]);
      setItems(qRes.items);
      setJobs(jRes.jobs);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  useEffect(() => {
    const onJobUpdate = (ev: Event) => {
      const job = (ev as CustomEvent<BackgroundJob>).detail;
      if (!job) return;
      setJobs((prev) => {
        const idx = prev.findIndex((j) => j.id === job.id);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = job;
          return next;
        }
        return [job, ...prev].slice(0, 25);
      });
    };
    window.addEventListener('guttarr:job-update', onJobUpdate);
    return () => window.removeEventListener('guttarr:job-update', onJobUpdate);
  }, []);

  async function handleCancelJob(jobId: string) {
    setCancellingId(jobId);
    try {
      await api.cancelJob(jobId);
    } finally {
      setCancellingId(null);
    }
  }

  function handleAdhocSearch(e: FormEvent) {
    e.preventDefault();
    if (adhocQuery.trim()) {
      setModalQuery(adhocQuery.trim());
    }
  }

  return (
    <div className="max-w-5xl space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Activity &amp; Queue</h1>
          <p className="mt-1 text-xs text-zinc-400">
            Manual release search, download queue across qBittorrent/SABnzbd/NZBGet, and bulk job
            history.
          </p>
        </div>
        <button
          type="button"
          onClick={() => void loadData()}
          className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
        >
          Refresh
        </button>
      </div>

      {/* Ad-hoc release search */}
      <form onSubmit={handleAdhocSearch} className="flex gap-2">
        <input
          type="search"
          value={adhocQuery}
          onChange={(e) => setAdhocQuery(e.target.value)}
          placeholder="Search releases manually across Prowlarr & indexers (e.g. Alix 45)..."
          className="flex-1 rounded-xl border border-zinc-700 bg-zinc-900 px-3.5 py-2 text-xs text-white focus:border-amber-500 focus:outline-none"
        />
        <button
          type="submit"
          className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
        >
          🔍 Search Releases
        </button>
      </form>

      {/* Download Queue */}
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
        <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 text-xs">
          <h2 className="font-semibold text-white">Download Queue</h2>
          <span className="font-mono text-zinc-500">{items.length}</span>
        </div>
        {loading ? (
          <p className="p-6 text-center text-xs text-zinc-500">Querying download clients…</p>
        ) : items.length === 0 ? (
          <p className="p-8 text-center text-xs text-zinc-500">
            Download queue is empty (no active downloads in category guttarr).
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 text-zinc-400">
                <tr>
                  <th className="px-4 py-2.5">Title</th>
                  <th className="px-3 py-2.5">Client</th>
                  <th className="px-3 py-2.5">Size</th>
                  <th className="px-3 py-2.5">Progress</th>
                  <th className="px-3 py-2.5">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {items.map((it) => (
                  <tr key={`${it.client_id}-${it.id}`}>
                    <td className="px-4 py-2.5 font-mono text-zinc-200">{it.title}</td>
                    <td className="px-3 py-2.5 font-mono text-zinc-400">{it.client_name}</td>
                    <td className="px-3 py-2.5 font-mono text-zinc-400">
                      {formatBytes(it.size_bytes)}
                    </td>
                    <td className="w-40 px-3 py-2.5">
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                        <div
                          className={`h-full ${it.progress_pct >= 100 ? 'bg-emerald-400' : 'bg-amber-500'}`}
                          style={{ width: `${Math.min(100, Math.round(it.progress_pct))}%` }}
                        />
                      </div>
                      <div className="mt-0.5 font-mono text-[10px] text-zinc-400">
                        {Math.round(it.progress_pct)}%
                        {it.speed_bytes > 0 ? ` · ${formatBytes(it.speed_bytes)}/s` : ''}
                      </div>
                    </td>
                    <td className="px-3 py-2.5 capitalize text-zinc-300">{it.status}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Bulk & Background Jobs */}
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
        <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 text-xs">
          <h2 className="font-semibold text-white">Bulk &amp; Background Jobs</h2>
          <span className="font-mono text-zinc-500">{jobs.length}</span>
        </div>
        {jobs.length === 0 ? (
          <p className="p-6 text-center text-xs text-zinc-500">
            No background or bulk jobs recorded in this session yet.
          </p>
        ) : (
          <div className="divide-y divide-zinc-800">
            {jobs.map((job) => {
              const pct =
                job.total > 0 ? Math.min(100, Math.round((job.current / job.total) * 100)) : 0;
              return (
                <div key={job.id} className="space-y-2 p-4 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <span
                        className={`rounded-full px-2 py-0.5 font-mono text-[10px] uppercase ${
                          job.status === 'completed'
                            ? 'bg-emerald-500/15 text-emerald-300'
                            : job.status === 'running'
                              ? 'bg-amber-500/15 text-amber-300'
                              : job.status === 'failed'
                                ? 'bg-red-500/15 text-red-300'
                                : 'bg-zinc-800 text-zinc-400'
                        }`}
                      >
                        {job.status}
                      </span>
                      <span className="font-semibold text-white">{job.label}</span>
                    </div>
                    <div className="flex items-center gap-2 font-mono text-[11px] text-zinc-400">
                      <span>
                        {job.current}/{job.total} ({pct}%)
                      </span>
                      {job.status === 'running' && job.cancellable && (
                        <button
                          type="button"
                          disabled={cancellingId === job.id}
                          onClick={() => void handleCancelJob(job.id)}
                          className="cursor-pointer rounded-md border border-red-500/40 bg-red-500/10 px-2 py-0.5 text-[11px] font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50"
                        >
                          Cancel
                        </button>
                      )}
                    </div>
                  </div>
                  {job.status === 'running' && (
                    <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                      <div className="h-full bg-amber-500 transition-all" style={{ width: `${pct}%` }} />
                    </div>
                  )}
                  <div className="flex flex-wrap items-center justify-between gap-2 text-zinc-400">
                    <span className="font-mono text-[11px]">{job.message}</span>
                    <span className="font-mono text-[11px]">
                      {job.processed} processed · {job.skipped} skipped · {job.error_count} errors
                    </span>
                  </div>
                  {job.errors && job.errors.length > 0 && (
                    <ul className="space-y-0.5 rounded-lg border border-red-500/25 bg-red-500/5 p-2.5 font-mono text-[11px] text-red-300">
                      {job.errors.map((err, i) => (
                        <li key={i}>{err}</li>
                      ))}
                    </ul>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>

      {modalQuery && (
        <ReleaseSearchModal
          initialQuery={modalQuery}
          onClose={() => setModalQuery(null)}
          onGrabbed={() => void loadData()}
        />
      )}
    </div>
  );
}
